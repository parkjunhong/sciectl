package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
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

func TestAppEventLoopTabsSearchAndCleanExit(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "env/catalogs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "env/catalogs/catalogs.ini"), []byte("[setup-env]\ntitle=Setup\ncatalog_file=setup-env.catalog\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "env/catalogs/setup-env.catalog"), []byte("TOOLS=env/sciectl\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.RuntimeConfig{
		Version:       "v1.0.0",
		SourceMode:    config.SourceLocal,
		RepoDir:       repo,
		HomeDir:       tmp,
		XDGStateHome:  filepath.Join(tmp, "state"),
		XDGCacheHome:  filepath.Join(tmp, "cache"),
		XDGDataHome:   filepath.Join(tmp, "data"),
		XDGConfigHome: filepath.Join(tmp, "cfg"),
		TargetOS:      "linux",
		Settings:      config.DefaultSettings(),
	}
	src := registry.NewSource(cfg)
	store := manifest.NewStore(cfg)
	rel := release.NewClient(src)
	notices := tx.NewNoticeCollector()
	defer notices.Cleanup()

	var buf bytes.Buffer
	eng := tx.NewEngine(cfg, src, store, rel, notices)
	eng.Stdout = &buf
	eng.Stderr = &buf

	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatal(err)
	}
	defer sim.Fini()
	sim.SetSize(100, 30)

	application := New(cfg, eng, nil, Options{
		InitialTab:   ui.TabInstalled,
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

	time.Sleep(80 * time.Millisecond)
	sim.InjectKey(tcell.KeyRune, '2', tcell.ModNone) // Switch to Catalogs
	sim.InjectKey(tcell.KeyRune, '3', tcell.ModNone) // Switch to Components
	sim.InjectKey(tcell.KeyRune, '4', tcell.ModNone) // Switch to Maintenance
	sim.InjectKey(tcell.KeyRune, '?', tcell.ModNone) // Open Help Modal
	sim.InjectKey(tcell.KeyEscape, 0, tcell.ModNone) // Close Help Modal
	sim.InjectKey(tcell.KeyRune, 'ㅂ', tcell.ModNone) // Korean 2-bulsik 'q' to quit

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
