package selfupdate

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
	"strings"
	"testing"

	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/release"
	"github.com/parkjunhong/sciectl/src/internal/tx"
)

func buildSelfUpdateBundle(t *testing.T, scriptBody string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	files := []struct {
		name string
		body string
		mode int64
	}{
		{"./sciectl", scriptBody, 0o755},
		{"./sciectl.completion", "# @version : v2.0.0\ncomplete -W '--version' sciectl\n", 0o644},
		{"./man/man1/sciectl.1", ".TH SCIECTL 1 \"2026-12-17\" \"sciectl v2.0.0\"\n", 0o644},
		{"./man/man5/sciectl-catalog.5", ".TH SCIECTL-CATALOG 5 \"2026-12-17\" \"sciectl v2.0.0\"\n", 0o644},
	}
	for _, f := range files {
		hdr := &tar.Header{
			Name:     f.name,
			Mode:     f.mode,
			Size:     int64(len(f.body)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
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

func TestSelfUpdateSkipsWhenEnvFlagSet(t *testing.T) {
	t.Setenv("_SCIECTL_SELF_UPDATED", "1")
	cfg := &config.RuntimeConfig{
		Version:         "v1.0.0",
		AutoUpdate:      true,
		SelfUpdatedSkip: true,
	}
	u := NewUpdater(cfg, nil, nil, nil, &bytes.Buffer{})
	skip, reason := u.ShouldSkip(context.Background())
	if !skip || reason != "_SCIECTL_SELF_UPDATED=1" {
		t.Fatalf("expected skip due to _SCIECTL_SELF_UPDATED=1, got skip=%v reason=%q", skip, reason)
	}
}

func TestSelfUpdateEndToEndAtomicReplaceAndReexec(t *testing.T) {
	bundle := buildSelfUpdateBundle(t, "#!/usr/bin/env bash\necho 'sciectl version v2.0.0'\n")
	assetName := "sciectl-linux-amd64.tar.gz"
	sums := fmt.Sprintf("%s  %s\n", manifest.SHA256Bytes(bundle), assetName)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/parkjunhong/sciectl/releases/latest":
			w.Header().Set("Location", "/parkjunhong/sciectl/releases/tag/v2.0.0")
			w.WriteHeader(http.StatusFound)
		case "/parkjunhong/sciectl/releases/download/v2.0.0/" + assetName:
			if _, err := w.Write(bundle); err != nil {
				return
			}
		case "/parkjunhong/sciectl/releases/download/v2.0.0/SHA256SUMS":
			if _, err := w.Write([]byte(sums)); err != nil {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	fakeBin := filepath.Join(tmp, "bin", "sciectl")
	if err := os.MkdirAll(filepath.Dir(fakeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeBin, []byte("#!/usr/bin/env bash\necho 'sciectl version v1.0.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := &config.RuntimeConfig{
		Version:          "v1.0.0",
		SelfRepo:         "parkjunhong/sciectl",
		GitHubWebBaseURL: srv.URL,
		GitHubAPIBaseURL: srv.URL,
		TargetOS:         "linux",
		TargetArch:       "amd64",
		HomeDir:          tmp,
		XDGStateHome:     filepath.Join(tmp, "state"),
		GlobalStateDir:   filepath.Join(tmp, "global-state"),
		XDGDataHome:      filepath.Join(tmp, "data"),
		AutoUpdate:       true,
		DownloadStreams:  2,
		ParallelMinBytes: 1048576,
	}
	src := registry.NewSource(cfg)
	rel := release.NewClient(src)
	store := manifest.NewStore(cfg)
	notices := tx.NewNoticeCollector()
	defer notices.Cleanup()

	var logBuf bytes.Buffer
	eng := tx.NewEngine(cfg, src, store, rel, notices)
	eng.Stdout = &logBuf
	eng.Stderr = &logBuf

	u := NewUpdater(cfg, rel, store, eng, &logBuf)
	u.exePath = fakeBin

	reexecCalled := false
	hasLoopGuard := false
	u.execFn = func(argv0 string, argv []string, envv []string) error {
		reexecCalled = true
		for _, e := range envv {
			if e == "_SCIECTL_SELF_UPDATED=1" {
				hasLoopGuard = true
			}
		}
		return nil
	}

	updated, err := u.CheckAndApply(context.Background(), []string{"list", "--installed"}, true)
	if err != nil {
		t.Fatalf("CheckAndApply failed: %v", err)
	}
	if !updated || !reexecCalled || !hasLoopGuard {
		t.Fatalf("expected updated=true reexec=true loopGuard=true, got %v %v %v", updated, reexecCalled, hasLoopGuard)
	}

	// Verify binary was replaced and passes smoke test
	if err := VerifySmokeBinary(context.Background(), fakeBin); err != nil {
		t.Fatalf("updated binary failed smoke test: %v", err)
	}
	body, err := os.ReadFile(fakeBin)
	if err != nil || !strings.Contains(string(body), "v2.0.0") {
		t.Fatalf("expected v2.0.0 binary content, got %q", string(body))
	}

	// Verify local manifest and companion files were updated in local scope
	localMeta := manifest.ParseMetaFile(filepath.Join(store.ToolsDir("local"), "sciectl.meta"))
	if localMeta["TARGET_SCOPE"] != "local" || localMeta["VERSION"] != "v2.0.0" {
		t.Fatalf("expected local manifest updated to v2.0.0, got %+v", localMeta)
	}
	if !strings.HasPrefix(localMeta["COMPLETION_PATH"], cfg.XDGDataHome) {
		t.Fatalf("expected local completion path under %s, got %q", cfg.XDGDataHome, localMeta["COMPLETION_PATH"])
	}
}

func TestSelfUpdateResolveScopeAndNoETXTBSY(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	localBin := filepath.Join(home, ".local", "bin", "sciectl")
	if err := os.MkdirAll(filepath.Dir(localBin), 0o755); err != nil {
		t.Fatal(err)
	}
	// Mode 0555 makes O_WRONLY fail on the file itself while parent dir remains writable for atomic rename.
	if err := os.WriteFile(localBin, []byte("#!/usr/bin/env bash\necho sciectl\n"), 0o555); err != nil {
		t.Fatal(err)
	}

	cfg := &config.RuntimeConfig{
		HomeDir:        home,
		XDGStateHome:   filepath.Join(home, ".local", "state"),
		GlobalStateDir: filepath.Join(tmp, "global-state"),
		XDGDataHome:    filepath.Join(home, ".local", "share"),
		TargetOS:       "linux",
	}
	store := manifest.NewStore(cfg)

	// Even if a stray global manifest mistakenly points to ~/.local/bin/sciectl (v1.0.1 regression),
	// ResolveScope must still classify a HomeDir binary as "local".
	globalDir := store.ToolsDir("global")
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	strayGlobalMeta := "TOOL_ID=env/sciectl\nCMD_NAME=sciectl\nTARGET_SCOPE=global\nBIN_PATH=" + localBin + "\n"
	if err := os.WriteFile(filepath.Join(globalDir, "sciectl.meta"), []byte(strayGlobalMeta), 0o644); err != nil {
		t.Fatal(err)
	}

	uLocal := &Updater{cfg: cfg, store: store, exePath: localBin}
	if got := uLocal.ResolveScope(); got != "local" {
		t.Fatalf("expected local scope for read-only home binary, got %q", got)
	}
	if uLocal.NeedsSudo() {
		t.Fatalf("expected NeedsSudo=false when ~/.local/bin is writable even if binary is 0555")
	}

	// Actual currently-executing test binary must still pass directory writability check without ETXTBSY.
	selfExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable failed: %v", err)
	}
	if !canReplaceInDir(filepath.Dir(selfExe)) {
		t.Fatalf("expected canReplaceInDir=true for currently running test binary dir %s", filepath.Dir(selfExe))
	}

	// System-wide paths resolve to global scope.
	uGlobalUsr := &Updater{cfg: cfg, store: store, exePath: "/usr/local/bin/sciectl"}
	if got := uGlobalUsr.ResolveScope(); got != "global" {
		t.Fatalf("expected global scope for /usr/local/bin/sciectl, got %q", got)
	}
	uGlobalBrew := &Updater{cfg: cfg, store: store, exePath: "/opt/homebrew/bin/sciectl"}
	if got := uGlobalBrew.ResolveScope(); got != "global" {
		t.Fatalf("expected global scope for /opt/homebrew/bin/sciectl, got %q", got)
	}
}

func TestSelfUpdateReadOnlyLocalBinaryReplacesLocallyWithoutSudo(t *testing.T) {
	bundle := buildSelfUpdateBundle(t, "#!/usr/bin/env bash\necho 'sciectl version v2.0.0'\n")
	assetName := "sciectl-linux-amd64.tar.gz"
	sums := fmt.Sprintf("%s  %s\n", manifest.SHA256Bytes(bundle), assetName)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/parkjunhong/sciectl/releases/download/v2.0.0/" + assetName:
			if _, err := w.Write(bundle); err != nil {
				return
			}
		case "/parkjunhong/sciectl/releases/download/v2.0.0/SHA256SUMS":
			if _, err := w.Write([]byte(sums)); err != nil {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	home := t.TempDir()
	localBin := filepath.Join(home, ".local", "bin", "sciectl")
	if err := os.MkdirAll(filepath.Dir(localBin), 0o755); err != nil {
		t.Fatal(err)
	}
	// Simulate unwritable binary file (ETXTBSY or read-only mode) inside writable ~/.local/bin.
	if err := os.WriteFile(localBin, []byte("#!/usr/bin/env bash\necho 'sciectl version v1.0.0'\n"), 0o555); err != nil {
		t.Fatal(err)
	}

	cfg := &config.RuntimeConfig{
		Version:          "v1.0.0",
		SelfRepo:         "parkjunhong/sciectl",
		GitHubWebBaseURL: srv.URL,
		GitHubAPIBaseURL: srv.URL,
		TargetOS:         "linux",
		TargetArch:       "amd64",
		HomeDir:          home,
		XDGStateHome:     filepath.Join(home, ".local", "state"),
		GlobalStateDir:   filepath.Join(home, "global-state"),
		XDGDataHome:      filepath.Join(home, ".local", "share"),
		AutoUpdate:       true,
		DownloadStreams:  2,
		ParallelMinBytes: 1048576,
	}
	src := registry.NewSource(cfg)
	rel := release.NewClient(src)
	store := manifest.NewStore(cfg)
	notices := tx.NewNoticeCollector()
	defer notices.Cleanup()

	var logBuf bytes.Buffer
	eng := tx.NewEngine(cfg, src, store, rel, notices)
	eng.Stdout = &logBuf
	eng.Stderr = &logBuf

	u := NewUpdater(cfg, rel, store, eng, &logBuf)
	u.exePath = localBin

	if err := u.ApplyTag(context.Background(), "v2.0.0"); err != nil {
		t.Fatalf("ApplyTag failed for 0555 local binary: %v", err)
	}

	localMeta := manifest.ParseMetaFile(filepath.Join(store.ToolsDir("local"), "sciectl.meta"))
	if localMeta["TARGET_SCOPE"] != "local" || localMeta["VERSION"] != "v2.0.0" {
		t.Fatalf("expected local manifest v2.0.0, got %+v", localMeta)
	}
	if localMeta["BIN_PATH"] != normalizePath(localBin) && localMeta["BIN_PATH"] != localBin {
		t.Fatalf("unexpected BIN_PATH: %q", localMeta["BIN_PATH"])
	}
	if !strings.HasPrefix(localMeta["COMPLETION_PATH"], cfg.XDGDataHome) {
		t.Fatalf("expected local completion under %s, got %q", cfg.XDGDataHome, localMeta["COMPLETION_PATH"])
	}
	if !strings.HasPrefix(localMeta["MAN_PATHS"], cfg.XDGDataHome) {
		t.Fatalf("expected local man paths under %s, got %q", cfg.XDGDataHome, localMeta["MAN_PATHS"])
	}
}
