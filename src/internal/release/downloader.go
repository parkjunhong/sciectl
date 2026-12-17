package release

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ProgressFunc receives downloaded bytes and total bytes (0 if unknown).
type ProgressFunc func(done, total int64)

// DownloadResult carries downloaded payload bytes and transfer metadata.
type DownloadResult struct {
	Data    []byte
	Elapsed time.Duration
	Streams int
}

// FormatBytesHuman formats a byte count into B / KB / MB.
func FormatBytesHuman(num float64) string {
	if num >= 1024*1024 {
		return fmt.Sprintf("%.2f MB", num/(1024*1024))
	}
	if num >= 1024 {
		return fmt.Sprintf("%.0f KB", num/1024)
	}
	return fmt.Sprintf("%d B", int64(num))
}

// FormatTransferProgress formats transfer status for CLI spinner / TUI display.
func FormatTransferProgress(done, total int64, elapsed time.Duration) string {
	sec := elapsed.Seconds()
	if sec < 0.01 {
		sec = 0.01
	}
	speedStr := FormatBytesHuman(float64(done)/sec) + "/s"
	if total > 0 {
		pct := int(done * 100 / total)
		if pct > 100 {
			pct = 100
		}
		if total >= 1024*1024 {
			return fmt.Sprintf("%.1f/%.1f MB, %d%%, %s", float64(done)/(1024*1024), float64(total)/(1024*1024), pct, speedStr)
		}
		return fmt.Sprintf("%d/%d KB, %d%%, %s", done/1024, total/1024, pct, speedStr)
	}
	return fmt.Sprintf("%s, %s", FormatBytesHuman(float64(done)), speedStr)
}

// DownloadExternal downloads an external release asset using 4x HTTP 206 Range parallel streams
// when supported and above ParallelMinBytes, with automatic fallback to single-stream download.
func (c *Client) DownloadExternal(
	ctx context.Context,
	rawURL string,
	allowParallel bool,
	progress ProgressFunc,
) (*DownloadResult, error) {
	cfg := c.src.Config()
	streams := cfg.DownloadStreams
	minParallel := cfg.ParallelMinBytes
	fallbackURL := rawURL

	if allowParallel && streams > 1 {
		finalURL, totalSize, acceptRanges, status, probeErr := c.probeExternal(ctx, rawURL)
		if probeErr == nil {
			if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound {
				return nil, fmt.Errorf("HTTP %d", status)
			}
			if status == http.StatusOK && finalURL != "" {
				fallbackURL = finalURL
				if totalSize >= minParallel && strings.Contains(strings.ToLower(acceptRanges), "bytes") {
					res, parErr := c.downloadParallel(ctx, finalURL, totalSize, streams, progress)
					if parErr == nil && res != nil {
						return res, nil
					}
				}
			}
		}
	}

	return c.downloadSingle(ctx, fallbackURL, rawURL, progress)
}

func (c *Client) probeExternal(ctx context.Context, rawURL string) (string, int64, string, int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, rawURL, nil)
	if err != nil {
		return "", 0, "", 0, err
	}
	req.Header.Set("User-Agent", c.src.UserAgent())

	resp, err := c.src.HTTPClient().Do(req)
	if err != nil {
		return "", 0, "", 0, err
	}
	finalURL := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	cl := resp.ContentLength
	acceptRanges := resp.Header.Get("Accept-Ranges")
	status := resp.StatusCode
	closeErr := drainAndClose(resp.Body)
	if closeErr != nil {
		return finalURL, cl, acceptRanges, status, closeErr
	}
	return finalURL, cl, acceptRanges, status, nil
}

func (c *Client) downloadParallel(
	ctx context.Context,
	finalURL string,
	totalSize int64,
	streams int,
	progress ProgressFunc,
) (*DownloadResult, error) {
	startTS := time.Now()
	partSize := (totalSize + int64(streams) - 1) / int64(streams)
	type byteRange struct {
		idx   int
		start int64
		end   int64
	}
	ranges := make([]byteRange, 0, streams)
	for i := 0; i < streams; i++ {
		s := int64(i) * partSize
		if s >= totalSize {
			break
		}
		e := s + partSize - 1
		if e >= totalSize {
			e = totalSize - 1
		}
		ranges = append(ranges, byteRange{idx: i, start: s, end: e})
	}
	if len(ranges) <= 1 {
		return nil, errors.New("single range")
	}

	parCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	parts := make([][]byte, len(ranges))
	var totalDone atomic.Int64
	var firstErrMu sync.Mutex
	var firstErr error
	setErr := func(err error) {
		firstErrMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		firstErrMu.Unlock()
		cancel()
	}

	var wg sync.WaitGroup
	for _, rg := range ranges {
		rg := rg
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, err := c.fetchRangePart(parCtx, finalURL, rg.start, rg.end, totalSize, &totalDone, progress)
			if err != nil {
				setErr(err)
				return
			}
			parts[rg.idx] = data
		}()
	}
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	var buf bytes.Buffer
	buf.Grow(int(totalSize))
	for _, p := range parts {
		if p == nil {
			return nil, errors.New("incomplete parallel download")
		}
		if _, err := buf.Write(p); err != nil {
			return nil, err
		}
	}
	if int64(buf.Len()) != totalSize {
		return nil, fmt.Errorf("size mismatch (%d/%d)", buf.Len(), totalSize)
	}
	return &DownloadResult{
		Data:    buf.Bytes(),
		Elapsed: time.Since(startTS),
		Streams: len(ranges),
	}, nil
}

func (c *Client) fetchRangePart(
	ctx context.Context,
	finalURL string,
	start, end, totalSize int64,
	totalDone *atomic.Int64,
	progress ProgressFunc,
) ([]byte, error) {
	expectedLen := end - start + 1
	var lastErr error

	for attempt := 0; attempt < 3; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, finalURL, nil)
		if err != nil {
			cancel()
			return nil, err
		}
		req.Header.Set("User-Agent", c.src.UserAgent())
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))

		resp, err := c.src.HTTPClient().Do(req)
		if err != nil {
			cancel()
			lastErr = err
		} else {
			if resp.StatusCode != http.StatusPartialContent {
				closeErr := drainAndClose(resp.Body)
				cancel()
				if closeErr != nil {
					return nil, fmt.Errorf("expected HTTP 206, got HTTP %d (%v)", resp.StatusCode, closeErr)
				}
				return nil, fmt.Errorf("expected HTTP 206, got HTTP %d", resp.StatusCode)
			}

			var partBuf bytes.Buffer
			partBuf.Grow(int(expectedLen))
			chunk := make([]byte, 64*1024)
			var partGot int64
			var readErr error
			for {
				n, rErr := resp.Body.Read(chunk)
				if n > 0 {
					if _, wErr := partBuf.Write(chunk[:n]); wErr != nil {
						readErr = wErr
						break
					}
					partGot += int64(n)
					newTotal := totalDone.Add(int64(n))
					if progress != nil {
						progress(newTotal, totalSize)
					}
				}
				if rErr != nil {
					if !errors.Is(rErr, io.EOF) {
						readErr = rErr
					}
					break
				}
			}
			closeErr := resp.Body.Close()
			cancel()

			if readErr == nil && closeErr == nil && int64(partBuf.Len()) == expectedLen {
				return partBuf.Bytes(), nil
			}
			// Roll back progress counter for retry.
			if partGot > 0 {
				totalDone.Add(-partGot)
			}
			if readErr != nil {
				lastErr = readErr
			} else if closeErr != nil {
				lastErr = closeErr
			} else {
				lastErr = fmt.Errorf("short read (%d/%d)", partBuf.Len(), expectedLen)
			}
		}

		if attempt < 2 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
	if lastErr == nil {
		lastErr = errors.New("range fetch failed")
	}
	return nil, lastErr
}

func (c *Client) downloadSingle(
	ctx context.Context,
	primaryURL, fallbackURL string,
	progress ProgressFunc,
) (*DownloadResult, error) {
	var lastErr error
	for attempt := 0; attempt <= 3; attempt++ {
		target := primaryURL
		if attempt > 0 {
			target = fallbackURL
		}
		startTS := time.Now()
		reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
		if err != nil {
			cancel()
			return nil, err
		}
		req.Header.Set("User-Agent", c.src.UserAgent())

		resp, err := c.src.HTTPClient().Do(req)
		if err != nil {
			cancel()
			lastErr = err
		} else {
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				var buf bytes.Buffer
				total := resp.ContentLength
				if total < 0 {
					total = 0
				}
				chunk := make([]byte, 64*1024)
				var done int64
				var readErr error
				for {
					n, rErr := resp.Body.Read(chunk)
					if n > 0 {
						if _, wErr := buf.Write(chunk[:n]); wErr != nil {
							readErr = wErr
							break
						}
						done += int64(n)
						if progress != nil {
							progress(done, total)
						}
					}
					if rErr != nil {
						if !errors.Is(rErr, io.EOF) {
							readErr = rErr
						}
						break
					}
				}
				closeErr := resp.Body.Close()
				cancel()
				if readErr == nil && closeErr == nil && buf.Len() > 0 {
					return &DownloadResult{
						Data:    buf.Bytes(),
						Elapsed: time.Since(startTS),
						Streams: 1,
					}, nil
				}
				if readErr != nil {
					lastErr = readErr
				} else if closeErr != nil {
					lastErr = closeErr
				} else {
					lastErr = errors.New("Empty Response")
				}
			} else {
				status := resp.StatusCode
				closeErr := drainAndClose(resp.Body)
				cancel()
				if closeErr != nil {
					lastErr = fmt.Errorf("HTTP %d (%v)", status, closeErr)
				} else {
					lastErr = fmt.Errorf("HTTP %d", status)
				}
				if (status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound) && target == fallbackURL {
					break
				}
			}
		}

		if attempt < 3 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	if lastErr == nil {
		lastErr = errors.New("Fetch Error")
	}
	return nil, lastErr
}
