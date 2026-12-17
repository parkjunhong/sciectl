package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var releaseTagLocationRe = regexp.MustCompile(`/releases/tag/([^/?#]+)`)

// ResolveTag determines the release tag for spec:
//  1. Explicit non-"latest" RELEASE_TAG returned directly
//  2. HEAD (then GET) /<repo>/releases/latest redirect Location parsing (rate-limit free)
//  3. GitHub Releases REST API fallback (with GITHUB_TOKEN/GH_TOKEN if configured)
func (c *Client) ResolveTag(ctx context.Context, spec *Spec) (string, error) {
	if spec == nil || strings.TrimSpace(spec.Repo) == "" {
		return "", errors.New("REPO 미지정")
	}
	if spec.ReleaseTag != "" && strings.ToLower(spec.ReleaseTag) != "latest" {
		return spec.ReleaseTag, nil
	}

	cacheKey := fmt.Sprintf("%s|%s|%s|%t", spec.Provider, spec.Repo, spec.ReleaseTag, spec.IncludePrerelease)
	c.mu.RLock()
	if entry, ok := c.tagCache[cacheKey]; ok {
		c.mu.RUnlock()
		if entry.tag != "" {
			return entry.tag, nil
		}
		return "", errors.New(entry.err)
	}
	c.mu.RUnlock()

	tag := ""
	lastErr := ""

	noRedirectClient := &http.Client{
		Transport: c.src.HTTPClient().Transport,
		Timeout:   8 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	if !spec.IncludePrerelease {
		latestWebURL := fmt.Sprintf("%s/%s/releases/latest", c.src.Config().GitHubWebBaseURL, spec.Repo)
		for _, method := range []string{http.MethodHead, http.MethodGet} {
			for attempt := 0; attempt < 3; attempt++ {
				reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				req, err := http.NewRequestWithContext(reqCtx, method, latestWebURL, nil)
				if err != nil {
					cancel()
					lastErr = err.Error()
					break
				}
				req.Header.Set("User-Agent", c.src.UserAgent())
				resp, err := noRedirectClient.Do(req)
				if err != nil {
					cancel()
					lastErr = err.Error()
				} else {
					loc := resp.Header.Get("Location")
					status := resp.StatusCode
					drainErr := drainAndClose(resp.Body)
					cancel()
					if drainErr != nil && lastErr == "" {
						lastErr = drainErr.Error()
					}
					if (status == http.StatusMovedPermanently ||
						status == http.StatusFound ||
						status == http.StatusSeeOther ||
						status == http.StatusTemporaryRedirect ||
						status == http.StatusPermanentRedirect) && loc != "" {
						if m := releaseTagLocationRe.FindStringSubmatch(loc); len(m) >= 2 {
							decoded, decErr := url.PathUnescape(m[1])
							if decErr == nil && strings.TrimSpace(decoded) != "" {
								tag = strings.TrimSpace(decoded)
								break
							}
						}
						lastErr = fmt.Sprintf("Unexpected Redirect (%s)", loc)
					} else if status == http.StatusNotFound {
						lastErr = "HTTP 404 (No Releases)"
						break
					} else {
						lastErr = fmt.Sprintf("HTTP %d", status)
					}
				}
				if attempt < 2 {
					select {
					case <-ctx.Done():
						return "", ctx.Err()
					case <-time.After(300 * time.Millisecond):
					}
				}
			}
			if tag != "" || strings.Contains(lastErr, "404") {
				break
			}
		}
	}

	// Fallback: GitHub REST API
	if tag == "" {
		apiTag, apiErr := c.resolveTagViaAPI(ctx, spec)
		if apiTag != "" {
			tag = apiTag
			lastErr = ""
		} else if apiErr != "" && lastErr == "" {
			lastErr = apiErr
		}
	}

	c.mu.Lock()
	c.tagCache[cacheKey] = tagCacheEntry{tag: tag, err: lastErr}
	c.mu.Unlock()

	if tag == "" {
		if lastErr == "" {
			lastErr = "릴리스 태그 조회 실패"
		}
		return "", errors.New(lastErr)
	}
	return tag, nil
}

func (c *Client) resolveTagViaAPI(ctx context.Context, spec *Spec) (string, string) {
	apiURL := fmt.Sprintf("%s/repos/%s/releases/latest", c.src.Config().GitHubAPIBaseURL, spec.Repo)
	if spec.IncludePrerelease {
		apiURL = fmt.Sprintf("%s/repos/%s/releases?per_page=10", c.src.Config().GitHubAPIBaseURL, spec.Repo)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", err.Error()
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", c.src.UserAgent())
	if tok := c.src.Config().GitHubToken; tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := c.src.HTTPClient().Do(req)
	if err != nil {
		return "", err.Error()
	}
	body, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if readErr != nil {
		return "", readErr.Error()
	}
	if closeErr != nil {
		return "", closeErr.Error()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Sprintf("API HTTP %d", resp.StatusCode)
	}

	if spec.IncludePrerelease {
		var list []struct {
			TagName string `json:"tag_name"`
			Draft   bool   `json:"draft"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			return "", err.Error()
		}
		for _, item := range list {
			if !item.Draft && strings.TrimSpace(item.TagName) != "" {
				return strings.TrimSpace(item.TagName), ""
			}
		}
		return "", "No Published Releases"
	}

	var single struct {
		TagName string `json:"tag_name"`
	}
	if err := json.Unmarshal(body, &single); err != nil {
		return "", err.Error()
	}
	if strings.TrimSpace(single.TagName) == "" {
		return "", "Empty Tag Name"
	}
	return strings.TrimSpace(single.TagName), ""
}

// BuildAssetURL returns the canonical GitHub Releases download URL for an asset.
func (c *Client) BuildAssetURL(repo, tag, assetName string) string {
	return fmt.Sprintf("%s/%s/releases/download/%s/%s",
		c.src.Config().GitHubWebBaseURL,
		strings.Trim(repo, "/"),
		url.PathEscape(tag),
		url.PathEscape(assetName),
	)
}

func drainAndClose(rc io.ReadCloser) error {
	_, copyErr := io.Copy(io.Discard, rc)
	closeErr := rc.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
