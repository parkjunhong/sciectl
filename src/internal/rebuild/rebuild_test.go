package rebuild

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/release"
	"github.com/parkjunhong/sciectl/src/internal/tx"
)

func TestRebuildLocalBinMigrationDryRunAndApply(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	repo := filepath.Join(tmp, "repo")
	oldBin := filepath.Join(home, "bin", "demo-cli")

	if err := os.MkdirAll(filepath.Dir(oldBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldBin, []byte("#!/usr/bin/env bash\nreadonly SCRIPT_FILE_VERSION=\"2026.12.17.1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "env/catalogs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "env/catalogs/catalogs.ini"), []byte("[demo]\ntitle=Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.RuntimeConfig{
		BinaryName:   "sciectl",
		SourceMode:   config.SourceLocal,
		RepoDir:      repo,
		HomeDir:      home,
		BashEnvFile:  filepath.Join(home, ".bashrc"),
		XDGStateHome: filepath.Join(home, ".local/state"),
		XDGDataHome:  filepath.Join(home, ".local/share"),
		TargetOS:     "linux",
	}
	src := registry.NewSource(cfg)
	store := manifest.NewStore(cfg)
	rel := release.NewClient(src)
	notices := tx.NewNoticeCollector()
	defer notices.Cleanup()

	ctx := context.Background()
	if err := store.SaveTool(ctx, manifest.ToolMeta{
		ToolID:      "utils/demo-cli",
		CmdName:     "demo-cli",
		TargetScope: "local",
		SourceType:  "script",
		Version:     "2026.12.17.1",
		BinPath:     oldBin,
	}); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	eng := tx.NewEngine(cfg, src, store, rel, notices)
	eng.Stdout = &buf
	eng.Stderr = &buf

	runner := NewRunner(eng, &buf)
	dryRes := runner.RunAll(ctx, true)
	if dryRes.LocalBinMigrated != 1 {
		t.Fatalf("expected 1 local bin migration in dry-run, got %+v", dryRes)
	}
	if _, err := os.Stat(oldBin); err != nil {
		t.Fatalf("dry-run should not remove oldBin")
	}

	applyRes := runner.RunAll(ctx, false)
	if applyRes.LocalBinMigrated != 1 {
		t.Fatalf("expected 1 local bin migration on apply, got %+v", applyRes)
	}
	newBin := filepath.Join(home, ".local/bin", "demo-cli")
	if _, err := os.Stat(newBin); err != nil {
		t.Fatalf("expected migrated bin at %s: %v", newBin, err)
	}
	if _, err := os.Stat(oldBin); !os.IsNotExist(err) {
		t.Fatalf("expected old bin removed")
	}
}

func TestRebuildProgressCallbacksWarningsAndNonInteractiveSudo(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "env/catalogs"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.RuntimeConfig{
		BinaryName:   "sciectl",
		SourceMode:   config.SourceLocal,
		RepoDir:      repo,
		HomeDir:      home,
		BashEnvFile:  filepath.Join(home, ".bashrc"),
		XDGStateHome: filepath.Join(home, ".local/state"),
		XDGDataHome:  filepath.Join(home, ".local/share"),
		TargetOS:     "linux",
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

	ctx := manifest.WithNonInteractiveSudo(context.Background())
	if !manifest.IsNonInteractiveSudo(ctx) {
		t.Fatalf("expected non-interactive sudo flag on context")
	}
	if NeedsSudo(ctx, eng) {
		t.Fatalf("expected NeedsSudo=false when no global completion cleanup/sync is needed")
	}

	runner := NewRunner(eng, &buf)
	var steps []int
	res := runner.RunAllWithProgress(ctx, false, func(completed, total int, _ string) {
		if total != 3 {
			t.Fatalf("expected total=3, got %d", total)
		}
		steps = append(steps, completed)
	})
	if len(steps) != 6 || steps[0] != 0 || steps[len(steps)-1] != 3 {
		t.Fatalf("unexpected progress sequence: %v", steps)
	}
	if res.HasIssues() {
		t.Fatalf("expected no issues on clean rebuild, got warnings=%d errors=%d", res.WarningCount, res.ErrorCount)
	}

	runner.warn(&res, " - [⚠️] 테스트 경고")
	if !res.HasIssues() || res.WarningCount != 1 || len(res.Warnings) != 1 {
		t.Fatalf("expected warning tracked, got %+v", res)
	}

	// Verify darwin always returns false for NeedsSudo
	cfg.TargetOS = "darwin"
	if NeedsSudo(ctx, eng) {
		t.Fatalf("expected NeedsSudo=false on darwin")
	}
}
