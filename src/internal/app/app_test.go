package app

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/release"
	"github.com/parkjunhong/sciectl/src/internal/tx"
	"github.com/parkjunhong/sciectl/src/internal/ui"
)

func setupTestApp(t *testing.T) (*App, tcell.SimulationScreen, func()) {
	t.Helper()
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "env/catalogs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "env/catalogs/catalogs.ini"), []byte("[setup-env]\ntitle=Setup\ncatalog_file=setup-env.catalog\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "env/catalogs/setup-env.catalog"), []byte("TOOLS=utils/demo-cli\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "utils/demo-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "utils/demo-cli/demo-cli"), []byte("#!/usr/bin/env bash\nreadonly SCRIPT_FILE_VERSION=\"2026.12.17.2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := &config.RuntimeConfig{
		Version:        "v1.0.0",
		Hostname:       "testhost",
		SourceMode:     config.SourceLocal,
		RepoDir:        repo,
		HomeDir:        tmp,
		BashEnvFile:    filepath.Join(tmp, ".bashrc"),
		XDGStateHome:   filepath.Join(tmp, "state"),
		GlobalStateDir: filepath.Join(tmp, "global-state"),
		XDGCacheHome:   filepath.Join(tmp, "cache"),
		XDGDataHome:    filepath.Join(tmp, "data"),
		XDGConfigHome:  filepath.Join(tmp, "cfg"),
		TargetOS:       "linux",
		Settings:       config.DefaultSettings(),
	}
	src := registry.NewSource(cfg)
	store := manifest.NewStore(cfg)
	rel := release.NewClient(src)
	notices := tx.NewNoticeCollector()

	var buf bytes.Buffer
	eng := tx.NewEngine(cfg, src, store, rel, notices)
	eng.Stdout = &buf
	eng.Stderr = &buf

	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatal(err)
	}
	sim.SetSize(120, 32)

	application := New(cfg, eng, nil, Options{
		InitialTab:   ui.TabInstalled,
		Screen:       sim,
		WaitForEnter: false,
		Stdin:        strings.NewReader("\n"),
		Stdout:       &buf,
	})

	cleanup := func() {
		sim.Fini()
		notices.Cleanup()
	}
	return application, sim, cleanup
}

func TestAppQuitConfirmationResizeAndInToolModalProgress(t *testing.T) {
	application, sim, cleanup := setupTestApp(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- application.Run(ctx)
	}()
	stopped := false
	stopApp := func() {
		if !stopped {
			stopped = true
			cancel()
			if err := <-doneCh; err != nil {
				t.Errorf("App.Run returned error: %v", err)
			}
		}
	}
	defer stopApp()

	waitUntil(t, 2*time.Second, "initial load and first layout", func() bool {
		application.state.mu.RLock()
		loaded := !application.state.loadingProgress.Active
		application.state.mu.RUnlock()
		return loaded && application.getLastLayout().SplitBorderX > 0
	})

	// 1. Shift+Right adjusts split ratio
	application.state.mu.RLock()
	origRatio := application.state.splitRatio
	application.state.mu.RUnlock()
	origBorderX := application.getLastLayout().SplitBorderX

	sim.InjectKey(tcell.KeyRight, 0, tcell.ModShift)
	waitUntil(t, 1*time.Second, "Shift+Right increases splitRatio and layout border", func() bool {
		application.state.mu.RLock()
		curRatio := application.state.splitRatio
		application.state.mu.RUnlock()
		return curRatio > origRatio && application.getLastLayout().SplitBorderX > origBorderX
	})

	application.state.mu.RLock()
	afterKeyRatio := application.state.splitRatio
	application.state.mu.RUnlock()

	// 2. Mouse drag on center divider adjusts split ratio
	borderX := application.getLastLayout().SplitBorderX
	sim.InjectMouse(borderX, 10, tcell.Button1, tcell.ModNone)
	waitUntil(t, 1*time.Second, "split drag started", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.draggingSplit
	})
	sim.InjectMouse(borderX-12, 10, tcell.Button1, tcell.ModNone)
	sim.InjectMouse(borderX-12, 10, tcell.ButtonNone, tcell.ModNone)
	waitUntil(t, 1*time.Second, "left drag decreases splitRatio", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return !application.state.draggingSplit && application.state.splitRatio < afterKeyRatio
	})

	// 3. In-tool install dialog (Components tab -> install utils/demo-cli -> confirm -> ModalProgress completes)
	sim.InjectKey(tcell.KeyRune, '3', tcell.ModNone) // Components tab
	waitUntil(t, 1*time.Second, "components tab active", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeTab == ui.TabComponents
	})
	sim.InjectKey(tcell.KeyRune, 'i', tcell.ModNone) // Open confirm modal
	waitUntil(t, 1*time.Second, "install confirm modal open", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalConfirm
	})
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone) // Execute in-tool ModalProgress
	waitUntil(t, 2*time.Second, "install ModalProgress completed with logs", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalProgress &&
			!application.state.progressModal.Active &&
			len(application.state.progressModal.Logs) > 0 &&
			application.state.progressModal.Success
	})
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone) // Close ModalProgress
	waitUntil(t, 1*time.Second, "install ModalProgress closed", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalNone
	})

	// 4. [q] opens Quit confirmation modal -> [n] cancels -> [q] + [y] exits cleanly
	sim.InjectKey(tcell.KeyRune, 'ㅂ', tcell.ModNone) // Korean 'q'
	waitUntil(t, 1*time.Second, "ModalQuit opened on Korean q", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalQuit
	})

	sim.InjectKey(tcell.KeyRune, 'n', tcell.ModNone) // Cancel quit
	waitUntil(t, 1*time.Second, "ModalQuit cancelled", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalNone
	})

	sim.InjectKey(tcell.KeyRune, 'q', tcell.ModNone) // Open quit modal again
	waitUntil(t, 1*time.Second, "ModalQuit reopened", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalQuit
	})
	sim.InjectKey(tcell.KeyRune, 'y', tcell.ModNone) // Confirm quit

	stopped = true
	if err := <-doneCh; err != nil {
		t.Fatalf("App.Run returned error: %v", err)
	}
}

func TestBuildSimpleUnifiedDiff(t *testing.T) {
	oldData := []byte("a\nb\nc\n")
	newData := []byte("a\nb2\nc\nd\n")
	diff := BuildSimpleUnifiedDiff("env/catalogs/catalogs.ini", oldData, newData)
	joined := strings.Join(diff, "\n")
	if !strings.Contains(joined, "-b") || !strings.Contains(joined, "+b2") || !strings.Contains(joined, "+d") {
		t.Fatalf("unexpected diff output:\n%s", joined)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}

func TestAppRealtimeUpdateClearsUpdatableStatus(t *testing.T) {
	application, sim, cleanup := setupTestApp(t)
	defer cleanup()

	// Prepare net/nicctl v2026.12.17.7 in repo and install older v2026.12.17.6 locally.
	nicDir := filepath.Join(application.cfg.RepoDir, "net/nicctl")
	if err := os.MkdirAll(nicDir, 0o755); err != nil {
		t.Fatal(err)
	}
	newScript := "#!/usr/bin/env bash\nreadonly SCRIPT_FILE_VERSION=\"2026.12.17.7\"\necho ok\n"
	if err := os.WriteFile(filepath.Join(nicDir, "nicctl"), []byte(newScript), 0o755); err != nil {
		t.Fatal(err)
	}

	localBinDir := application.cfg.LocalBinDir()
	if err := os.MkdirAll(localBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldScript := "#!/usr/bin/env bash\nreadonly SCRIPT_FILE_VERSION=\"2026.12.17.6\"\necho old\n"
	localBin := filepath.Join(localBinDir, "nicctl")
	if err := os.WriteFile(localBin, []byte(oldScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := application.engine.Store().SaveTool(context.Background(), manifest.ToolMeta{
		ToolID:      "net/nicctl",
		CmdName:     "nicctl",
		TargetScope: "local",
		SourceType:  "script",
		Version:     "2026.12.17.6",
		BinSHA256:   manifest.SHA256Bytes([]byte(oldScript)),
		BinPath:     localBin,
	}); err != nil {
		t.Fatal(err)
	}
	metaFile := filepath.Join(application.engine.Store().ToolsDir("local"), "nicctl.meta")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- application.Run(ctx)
	}()

	// Wait for initial load to detect net/nicctl as updatable (2026.12.17.6 -> 2026.12.17.7).
	waitUntil(t, 2*time.Second, "initial updatable status", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		st, ok := application.state.updateStatuses[metaFile]
		return !application.state.loadingProgress.Active && ok && st.Status == "updatable" && st.RemoteVer == "2026.12.17.7"
	})

	// Select nicctl with Space, press 'u' -> Enter to run in-tool update.
	sim.InjectKey(tcell.KeyRune, ' ', tcell.ModNone)
	time.Sleep(30 * time.Millisecond)
	sim.InjectKey(tcell.KeyRune, 'u', tcell.ModNone)
	time.Sleep(30 * time.Millisecond)
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)

	// Wait for ModalProgress to finish; status MUST ALREADY be up-to-date without restarting!
	waitUntil(t, 2*time.Second, "modal progress finished", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalProgress && !application.state.progressModal.Active
	})

	application.state.mu.RLock()
	st := application.state.updateStatuses[metaFile]
	checked := application.state.installedChecked[metaFile]
	var curVer string
	for _, rec := range application.state.allInstalled {
		if rec.MetaFile == metaFile {
			curVer = rec.Version
		}
	}
	application.state.mu.RUnlock()

	if curVer != "2026.12.17.7" {
		t.Fatalf("expected live installed version 2026.12.17.7, got %q", curVer)
	}
	if st.Status != "up-to-date" {
		t.Fatalf("expected live updateStatus up-to-date immediately after update, got %+v", st)
	}
	if checked {
		t.Fatalf("expected completed updated item to be unchecked automatically")
	}

	// Close progress modal and toggle [U] (updatable only) -> list must be empty immediately.
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	time.Sleep(30 * time.Millisecond)
	sim.InjectKey(tcell.KeyRune, 'U', tcell.ModNone)
	time.Sleep(30 * time.Millisecond)

	application.state.mu.RLock()
	updItems := application.state.filteredInstalledLocked()
	application.state.mu.RUnlock()
	if len(updItems) != 0 {
		t.Fatalf("expected 0 updatable items after live update, got %d (%+v)", len(updItems), updItems)
	}

	// Turn off [U], delete nicctl ([d] -> Enter), and verify immediate removal from state & statuses.
	sim.InjectKey(tcell.KeyRune, 'U', tcell.ModNone)
	time.Sleep(30 * time.Millisecond)
	sim.InjectKey(tcell.KeyRune, 'd', tcell.ModNone)
	time.Sleep(30 * time.Millisecond)
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)

	waitUntil(t, 2*time.Second, "remove modal finished", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalProgress && !application.state.progressModal.Active
	})

	application.state.mu.RLock()
	remaining := len(application.state.allInstalled)
	_, stillInStatus := application.state.updateStatuses[metaFile]
	application.state.mu.RUnlock()
	if remaining != 0 || stillInStatus {
		t.Fatalf("expected removed item pruned immediately, remaining=%d stillInStatus=%v", remaining, stillInStatus)
	}

	cancel()
	if err := <-doneCh; err != nil {
		t.Fatalf("App.Run returned error: %v", err)
	}
}

func TestAppManualRefreshPopulatesVersionCheckProgressAndLogs(t *testing.T) {
	application, sim, cleanup := setupTestApp(t)
	defer cleanup()

	localBinDir := application.cfg.LocalBinDir()
	if err := os.MkdirAll(localBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptBody := "#!/usr/bin/env bash\nreadonly SCRIPT_FILE_VERSION=\"2026.12.17.1\"\n"
	localBin := filepath.Join(localBinDir, "demo-cli")
	if err := os.WriteFile(localBin, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := application.engine.Store().SaveTool(context.Background(), manifest.ToolMeta{
		ToolID:      "utils/demo-cli",
		CmdName:     "demo-cli",
		TargetScope: "local",
		SourceType:  "script",
		Version:     "2026.12.17.1",
		BinSHA256:   manifest.SHA256Bytes([]byte(scriptBody)),
		BinPath:     localBin,
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- application.Run(ctx)
	}()

	waitUntil(t, 2*time.Second, "initial streaming version check done", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return !application.state.loadingProgress.Active && !application.state.versionCheck.Active && application.state.versionCheck.Completed == 1
	})

	// Trigger manual refresh [r] and verify streaming logs & counters refresh cleanly.
	sim.InjectKey(tcell.KeyRune, 'r', tcell.ModNone)
	waitUntil(t, 2*time.Second, "manual refresh version check done", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return !application.state.versionCheck.Active &&
			application.state.versionCheck.Completed == 1 &&
			application.state.versionCheck.UpdatableCnt == 1 &&
			len(application.state.versionCheck.Logs) == 1 &&
			strings.Contains(application.state.statusMessage, "원격 최신 버전 확인 완료")
	})

	cancel()
	if err := <-doneCh; err != nil {
		t.Fatalf("App.Run returned error: %v", err)
	}
}

func TestAppRemoveConfirmPurgeToggle(t *testing.T) {
	application, sim, cleanup := setupTestApp(t)
	defer cleanup()

	home := application.cfg.HomeDir
	dataDir := filepath.Join(home, ".purgedemo")
	secretFile := filepath.Join(dataDir, "masterkey.pem")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretFile, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}

	toolDir := filepath.Join(application.cfg.RepoDir, "net/purgedemo")
	if err := os.MkdirAll(toolDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toolScript := "#!/usr/bin/env bash\nreadonly SCRIPT_FILE_VERSION=\"2026.12.21.1\"\nif [[ \"$1\" == \"--purge\" ]]; then\n  rm -rf \"" + dataDir + "\"\n  exit 0\nfi\n"
	if err := os.WriteFile(filepath.Join(toolDir, "purgedemo"), []byte(toolScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(toolDir, "purgedemo.purge"), []byte("PURGE_ARGS=--purge --yes\nPURGE_SUMMARY=~/.purgedemo (masterkey.pem)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := application.engine.InstallTool(context.Background(), "net/purgedemo", "local", true, true); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- application.Run(ctx)
	}()

	waitUntil(t, 2*time.Second, "installed item loaded", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return !application.state.loadingProgress.Active && len(application.state.allInstalled) == 1
	})

	// Open remove confirm modal -> toggle --purge ON with Space -> confirm with Enter
	sim.InjectKey(tcell.KeyRune, 'd', tcell.ModNone)
	waitUntil(t, 1*time.Second, "remove confirm modal with toggle", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalConfirm && application.state.confirmModal.ToggleEnabled && !application.state.confirmModal.ToggleChecked
	})

	sim.InjectKey(tcell.KeyRune, ' ', tcell.ModNone)
	waitUntil(t, 1*time.Second, "purge toggle checked", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.confirmModal.ToggleChecked
	})

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitUntil(t, 2*time.Second, "purge modal finished", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalProgress && !application.state.progressModal.Active
	})

	if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
		t.Fatalf("expected dataDir removed via TUI --purge toggle, err=%v", err)
	}
	application.state.mu.RLock()
	remaining := len(application.state.allInstalled)
	application.state.mu.RUnlock()
	if remaining != 0 {
		t.Fatalf("expected 0 installed items after TUI purge removal, got %d", remaining)
	}

	cancel()
	if err := <-doneCh; err != nil {
		t.Fatalf("App.Run returned error: %v", err)
	}
}

func TestAppComponentFallbackWarningPreserved(t *testing.T) {
	var treeHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tree":
			treeHits.Add(1)
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1797910000")
			http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
		case "/env/catalogs/catalogs.ini":
			_, _ = w.Write([]byte("[setup-env]\ntitle=Setup\ncatalog_file=setup-env.catalog\n"))
		case "/env/catalogs/setup-env.catalog":
			_, _ = w.Write([]byte("TOOLS=utils/demo-cli, git/git-commit\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	cfg := &config.RuntimeConfig{
		Version:        "v1.1.0",
		Hostname:       "testhost",
		SourceMode:     config.SourceRemote,
		RepoBaseURL:    srv.URL,
		RepoTreeAPIURL: srv.URL + "/tree",
		HomeDir:        tmp,
		BashEnvFile:    filepath.Join(tmp, ".bash_profile"),
		XDGStateHome:   filepath.Join(tmp, "state"),
		GlobalStateDir: filepath.Join(tmp, "global-state"),
		XDGCacheHome:   filepath.Join(tmp, "cache"),
		XDGDataHome:    filepath.Join(tmp, "data"),
		XDGConfigHome:  filepath.Join(tmp, "cfg"),
		TargetOS:       "darwin",
		Settings:       config.DefaultSettings(),
	}
	src := registry.NewSource(cfg)
	store := manifest.NewStore(cfg)
	rel := release.NewClient(src)
	notices := tx.NewNoticeCollector()
	var buf bytes.Buffer
	eng := tx.NewEngine(cfg, src, store, rel, notices)
	eng.Stdout = &buf
	eng.Stderr = &buf

	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatal(err)
	}
	sim.SetSize(120, 32)
	defer func() {
		sim.Fini()
		notices.Cleanup()
	}()

	application := New(cfg, eng, nil, Options{
		InitialTab:   ui.TabComponents,
		Screen:       sim,
		WaitForEnter: false,
		Stdin:        strings.NewReader("\n"),
		Stdout:       &buf,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- application.Run(ctx)
	}()

	waitUntil(t, 3*time.Second, "initial load completes with fallback warning", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return !application.state.loadingProgress.Active && application.state.compIndex != nil
	})

	application.state.mu.RLock()
	compIdx := application.state.compIndex
	statusMsg := application.state.statusMessage
	statusWarn := application.state.statusIsWarn
	statusErr := application.state.statusIsError
	logs := append([]string(nil), application.state.loadingProgress.Logs...)
	application.state.mu.RUnlock()

	if !compIdx.FromFallback || compIdx.Source != registry.ComponentSourceCatalogUnion {
		t.Fatalf("expected catalog-union fallback, got source=%q fallback=%v", compIdx.Source, compIdx.FromFallback)
	}
	if !statusWarn || statusErr {
		t.Fatalf("expected warning status (warn=true, err=false), got warn=%v err=%v msg=%q", statusWarn, statusErr, statusMsg)
	}
	if !strings.Contains(statusMsg, "폴백") || !strings.Contains(statusMsg, "Rate Limit") {
		t.Fatalf("expected fallback & rate limit warning preserved in status bar, got: %q", statusMsg)
	}
	if treeHits.Load() != 1 {
		t.Fatalf("expected single API hit during startup (deduped via in-memory cache), got %d", treeHits.Load())
	}
	hasWarnLog := false
	for _, ln := range logs {
		if strings.Contains(ln, "폴백") {
			hasWarnLog = true
			break
		}
	}
	if !hasWarnLog {
		t.Fatalf("expected fallback warning in loading logs, got: %v", logs)
	}

	// Pressing 'r' on Tab 3 forces a fresh API attempt and keeps warning status
	sim.InjectKey(tcell.KeyRune, 'r', tcell.ModNone)
	waitUntil(t, 2*time.Second, "manual component refresh retries API", func() bool {
		return treeHits.Load() >= 2
	})
	waitUntil(t, 2*time.Second, "manual refresh settles with warning", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.loadingCount == 0 && application.state.statusIsWarn
	})

	cancel()
	if err := <-doneCh; err != nil {
		t.Fatalf("App.Run returned error: %v", err)
	}
}

func TestAppSudoPromptModalRetrySuccessAndCancel(t *testing.T) {
	application, sim, cleanup := setupTestApp(t)
	defer cleanup()

	var authCalls atomic.Int32
	var receivedPW atomic.Value
	receivedPW.Store("")
	application.sudoCheckFn = func(context.Context) bool { return true }
	application.sudoAuthFn = func(_ context.Context, pw []byte) error {
		receivedPW.Store(strings.TrimSuffix(string(pw), "\n"))
		if authCalls.Add(1) == 1 {
			return errors.New("비밀번호가 올바르지 않습니다")
		}
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- application.Run(ctx)
	}()
	stopped := false
	stopApp := func() {
		if !stopped {
			stopped = true
			cancel()
			if err := <-doneCh; err != nil {
				t.Errorf("App.Run returned error: %v", err)
			}
		}
	}
	// LIFO order guarantees App.Run exits before cleanup() calls sim.Fini().
	defer stopApp()

	waitUntil(t, 2*time.Second, "initial load completes", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return !application.state.loadingProgress.Active
	})

	// Open Components tab -> install utils/demo-cli with global scope to trigger sudo check
	sim.InjectKey(tcell.KeyRune, '3', tcell.ModNone)
	waitUntil(t, 1*time.Second, "switched to components tab", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeTab == ui.TabComponents
	})
	application.state.mu.Lock()
	application.state.txModal.TargetScope = "global"
	application.state.mu.Unlock()

	sim.InjectKey(tcell.KeyRune, 'i', tcell.ModNone)
	waitUntil(t, 1*time.Second, "confirm modal open", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalConfirm
	})

	// Confirm -> should open ModalSudoPrompt (NOT suspend screen)
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitUntil(t, 1*time.Second, "sudo prompt modal open", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalSudoPrompt
	})

	// Empty Enter should show validation error without calling sudoAuthFn
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitUntil(t, 1*time.Second, "empty password warning", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.sudoModal.ErrMessage != ""
	})
	if authCalls.Load() != 0 {
		t.Fatalf("expected 0 sudoAuthFn calls on empty password, got %d", authCalls.Load())
	}

	// Type wrong password "bad!" -> wait until processed -> backspace -> wait until length 3
	for _, r := range "bad!" {
		sim.InjectKey(tcell.KeyRune, r, tcell.ModNone)
	}
	waitUntil(t, 1*time.Second, "masked length 4 before backspace", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return len(application.state.sudoPassword) == 4
	})
	sim.InjectKey(tcell.KeyBackspace2, 0, tcell.ModNone)
	waitUntil(t, 1*time.Second, "masked length 3 after backspace", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return len(application.state.sudoPassword) == 3
	})

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitUntil(t, 1*time.Second, "first auth failure", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return authCalls.Load() == 1 && !application.state.sudoModal.Verifying && application.state.sudoModal.ErrMessage != ""
	})
	if got, _ := receivedPW.Load().(string); got != "bad" {
		t.Fatalf("expected received password 'bad', got %q", got)
	}

	// Switch pending job to local scope before retry so install succeeds in temp dir after sudo auth succeeds
	application.state.mu.Lock()
	application.state.txModal.TargetScope = "local"
	application.state.mu.Unlock()

	for _, r := range "secret" {
		sim.InjectKey(tcell.KeyRune, r, tcell.ModNone)
	}
	waitUntil(t, 1*time.Second, "masked length 6 for retry password", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return len(application.state.sudoPassword) == 6
	})
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitUntil(t, 2*time.Second, "transitions to ModalProgress after sudo auth", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalProgress && !application.state.progressModal.Active
	})
	if got, _ := receivedPW.Load().(string); authCalls.Load() != 2 || got != "secret" {
		t.Fatalf("expected 2nd auth with 'secret', got calls=%d pw=%q", authCalls.Load(), got)
	}

	// Close progress modal, verify isEffectiveDryRun does not leak DryRun onto rebuild apply
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitUntil(t, 1*time.Second, "progress modal closed", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalNone
	})
	if isEffectiveDryRun(pendingRebuildApply, true) {
		t.Fatalf("expected isEffectiveDryRun(pendingRebuildApply, true) == false")
	}

	// Test Esc cancels ModalSudoPrompt and clears password/pendingKind
	application.state.mu.Lock()
	application.state.activeModal = ui.ModalSudoPrompt
	application.state.pendingKind = pendingRebuildApply
	application.state.sudoPassword = []rune("temp")
	application.state.mu.Unlock()

	sim.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	waitUntil(t, 1*time.Second, "sudo prompt cancelled", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalNone &&
			application.state.pendingKind == pendingNone &&
			len(application.state.sudoPassword) == 0
	})

	stopApp()
}

func TestAppComponentScopeToggleAndHangulSyllableQuit(t *testing.T) {
	application, sim, cleanup := setupTestApp(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- application.Run(ctx)
	}()
	stopped := false
	stopApp := func() {
		if !stopped {
			stopped = true
			cancel()
			if err := <-doneCh; err != nil {
				t.Errorf("App.Run returned error: %v", err)
			}
		}
	}
	defer stopApp()

	waitUntil(t, 2*time.Second, "initial load completes", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return !application.state.loadingProgress.Active
	})

	// Switch to Components tab and verify [t] toggles target scope before opening confirm modal.
	sim.InjectKey(tcell.KeyRune, '3', tcell.ModNone)
	waitUntil(t, 1*time.Second, "components tab active", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeTab == ui.TabComponents
	})
	sim.InjectKey(tcell.KeyRune, 't', tcell.ModNone)
	waitUntil(t, 1*time.Second, "components tab toggles scope to global", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.txModal.TargetScope == "global"
	})

	// Open component install confirm modal -> toggle back to local with [Space], then global with [t].
	sim.InjectKey(tcell.KeyRune, 'i', tcell.ModNone)
	waitUntil(t, 1*time.Second, "component confirm modal open with global toggle", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalConfirm &&
			application.state.confirmModal.ToggleEnabled &&
			application.state.confirmModal.ToggleChecked &&
			strings.Contains(strings.Join(application.state.confirmModal.Lines, "\n"), "설치경로 : global")
	})

	sim.InjectKey(tcell.KeyRune, ' ', tcell.ModNone)
	waitUntil(t, 1*time.Second, "confirm modal toggles scope to local via Space", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.txModal.TargetScope == "local" &&
			!application.state.confirmModal.ToggleChecked &&
			strings.Contains(strings.Join(application.state.confirmModal.Lines, "\n"), "설치경로 : local")
	})

	sim.InjectKey(tcell.KeyRune, 't', tcell.ModNone)
	waitUntil(t, 1*time.Second, "confirm modal toggles scope to global via t", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.txModal.TargetScope == "global" &&
			application.state.confirmModal.ToggleChecked &&
			strings.Contains(strings.Join(application.state.confirmModal.Lines, "\n"), "설치경로 : global")
	})

	// Toggle --force ON via [f], then move focus down to Force toggle and toggle OFF via [Space].
	sim.InjectKey(tcell.KeyRune, 'f', tcell.ModNone)
	waitUntil(t, 1*time.Second, "confirm modal toggles force ON via f", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.txModal.ForceOverwrite &&
			len(application.state.confirmModal.Toggles) == 2 &&
			application.state.confirmModal.Toggles[1].Checked &&
			strings.Contains(strings.Join(application.state.confirmModal.Lines, "\n"), "Force : true")
	})

	sim.InjectKey(tcell.KeyDown, 0, tcell.ModNone)
	waitUntil(t, 1*time.Second, "focus moves to force toggle", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.confirmModal.FocusedToggle == 1
	})
	sim.InjectKey(tcell.KeyRune, ' ', tcell.ModNone)
	waitUntil(t, 1*time.Second, "focused force toggle turned OFF via Space", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return !application.state.txModal.ForceOverwrite &&
			!application.state.confirmModal.Toggles[1].Checked &&
			strings.Contains(strings.Join(application.state.confirmModal.Lines, "\n"), "Force : false")
	})

	sim.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	waitUntil(t, 1*time.Second, "confirm modal closed", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalNone
	})

	// Precomposed Hangul syllable '뵤' ('ㅂ'->q + 'ㅛ'->y) opens quit modal and immediately confirms quit.
	sim.InjectKey(tcell.KeyRune, '뵤', tcell.ModNone)
	stopped = true
	if err := <-doneCh; err != nil {
		t.Fatalf("expected clean exit via Hangul syllable '뵤', got error: %v", err)
	}
}

func TestAppSudoPromptSkippedWhenCached(t *testing.T) {
	application, sim, cleanup := setupTestApp(t)
	defer cleanup()

	var checkCalled atomic.Bool
	application.sudoCheckFn = func(context.Context) bool {
		checkCalled.Store(true)
		return false // simulates sudo -n true succeeding (cached credential reused)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- application.Run(ctx)
	}()
	stopped := false
	stopApp := func() {
		if !stopped {
			stopped = true
			cancel()
			if err := <-doneCh; err != nil {
				t.Errorf("App.Run returned error: %v", err)
			}
		}
	}
	defer stopApp()

	waitUntil(t, 2*time.Second, "initial load completes", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return !application.state.loadingProgress.Active
	})

	sim.InjectKey(tcell.KeyRune, '3', tcell.ModNone)
	waitUntil(t, 1*time.Second, "switched to components tab", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeTab == ui.TabComponents
	})
	application.state.mu.Lock()
	application.state.txModal.TargetScope = "global"
	application.state.txModal.DryRun = false
	application.state.mu.Unlock()

	sim.InjectKey(tcell.KeyRune, 'i', tcell.ModNone)
	waitUntil(t, 1*time.Second, "confirm modal open", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalConfirm
	})

	application.state.mu.Lock()
	application.state.pendingPlan = nil
	application.state.mu.Unlock()

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitUntil(t, 2*time.Second, "modal progress opens without sudo prompt", func() bool {
		application.state.mu.RLock()
		defer application.state.mu.RUnlock()
		return application.state.activeModal == ui.ModalProgress && !application.state.progressModal.Active
	})
	if !checkCalled.Load() {
		t.Fatalf("expected sudoCheckFn to be called for global scope")
	}

	stopApp()
}
