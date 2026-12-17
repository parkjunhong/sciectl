package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
)

func buildTestTarGz(t *testing.T, entries []struct {
	name     string
	body     string
	typeflag byte
	linkname string
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o755,
			Size:     int64(len(e.body)),
			Typeflag: tf,
			Linkname: e.linkname,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if tf == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestResolveTagRedirectAndDownloadParallelAndFallback(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789ABCDEF"), 16384) // 256 KB
	var rangeHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/parkjunhong/sciectl/releases/latest":
			w.Header().Set("Location", "/parkjunhong/sciectl/releases/tag/v1.2.3")
			w.WriteHeader(http.StatusFound)
		case "/asset-range.tar.gz":
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			rng := r.Header.Get("Range")
			if strings.HasPrefix(rng, "bytes=") {
				parts := strings.Split(strings.TrimPrefix(rng, "bytes="), "-")
				s, err1 := strconv.Atoi(parts[0])
				e, err2 := strconv.Atoi(parts[1])
				if err1 != nil || err2 != nil {
					http.Error(w, "bad range", http.StatusBadRequest)
					return
				}
				rangeHits.Add(1)
				slice := payload[s : e+1]
				w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", s, e, len(payload)))
				w.WriteHeader(http.StatusPartialContent)
				if _, err := w.Write(slice); err != nil {
					return
				}
				return
			}
			w.WriteHeader(http.StatusOK)
			if _, err := w.Write(payload); err != nil {
				return
			}
		case "/asset-noranges.tar.gz":
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusOK)
			if _, err := w.Write(payload); err != nil {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := &config.RuntimeConfig{
		SourceMode:       config.SourceRemote,
		GitHubWebBaseURL: srv.URL,
		GitHubAPIBaseURL: srv.URL,
		DownloadStreams:  4,
		ParallelMinBytes: 65536,
		Version:          "v1.0.0",
	}
	src := registry.NewSource(cfg)
	client := NewClient(src)

	spec := ParseSpec("TOOL_NAME=sciectl\nREPO=parkjunhong/sciectl\n", "sciectl", "env/sciectl", srv.URL)
	tag, err := client.ResolveTag(context.Background(), spec)
	if err != nil {
		t.Fatalf("ResolveTag failed: %v", err)
	}
	if tag != "v1.2.3" {
		t.Fatalf("expected tag v1.2.3, got %q", tag)
	}

	// Parallel 4x Range download
	resPar, err := client.DownloadExternal(context.Background(), srv.URL+"/asset-range.tar.gz", true, nil)
	if err != nil {
		t.Fatalf("parallel download failed: %v", err)
	}
	if resPar.Streams != 4 || rangeHits.Load() != 4 {
		t.Fatalf("expected 4 parallel range streams (hits=%d, streams=%d)", rangeHits.Load(), resPar.Streams)
	}
	if !bytes.Equal(resPar.Data, payload) {
		t.Fatalf("parallel payload corrupted")
	}

	// Non-Range fallback
	resSingle, err := client.DownloadExternal(context.Background(), srv.URL+"/asset-noranges.tar.gz", true, nil)
	if err != nil {
		t.Fatalf("single fallback download failed: %v", err)
	}
	if resSingle.Streams != 1 || !bytes.Equal(resSingle.Data, payload) {
		t.Fatalf("unexpected fallback result: streams=%d len=%d", resSingle.Streams, len(resSingle.Data))
	}
}

func TestChecksumAndSafeExtractBlocksZipSlipAndSymlink(t *testing.T) {
	good := buildTestTarGz(t, []struct {
		name     string
		body     string
		typeflag byte
		linkname string
	}{
		{name: "./sciectl", body: "binary-content"},
		{name: "./man/man1/sciectl.1", body: ".TH SCIECTL 1"},
	})

	sumsText := fmt.Sprintf("%s  sciectl-linux-amd64.tar.gz\n", manifest.SHA256Bytes(good))
	sums := ParseChecksumFile(sumsText)
	if err := VerifyAssetChecksum(good, "sciectl-linux-amd64.tar.gz", sums); err != nil {
		t.Fatalf("VerifyAssetChecksum failed on valid data: %v", err)
	}
	if err := VerifyAssetChecksum([]byte("tampered"), "sciectl-linux-amd64.tar.gz", sums); err == nil {
		t.Fatalf("expected checksum mismatch error")
	}

	dest := t.TempDir()
	if err := SafeExtractTarGz(good, dest); err != nil {
		t.Fatalf("SafeExtractTarGz valid archive failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "sciectl")); err != nil {
		t.Fatalf("expected extracted binary: %v", err)
	}

	zipSlip := buildTestTarGz(t, []struct {
		name     string
		body     string
		typeflag byte
		linkname string
	}{
		{name: "../../evil.sh", body: "pwn"},
	})
	if err := SafeExtractTarGz(zipSlip, t.TempDir()); err == nil {
		t.Fatalf("expected Zip-Slip extraction to be blocked")
	}

	symlinkArchive := buildTestTarGz(t, []struct {
		name     string
		body     string
		typeflag byte
		linkname string
	}{
		{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
	})
	if err := SafeExtractTarGz(symlinkArchive, t.TempDir()); err == nil {
		t.Fatalf("expected symlink extraction to be blocked")
	}
}
