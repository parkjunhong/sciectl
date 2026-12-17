package manifest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parkjunhong/sciectl/src/internal/config"
)

func TestVersionParsingAndComparison(t *testing.T) {
	script := `#!/usr/bin/env bash
# @depends: git/git-commit, utils/scriptctl
readonly SCRIPT_FILE_VERSION="2026.12.17.3"
`
	if got := ExtractScriptVersionFromText(script); got != "2026.12.17.3" {
		t.Fatalf("ExtractScriptVersionFromText got %q", got)
	}
	deps := ExtractScriptDependsFromText(script)
	if len(deps) != 2 || deps[0] != "git/git-commit" || deps[1] != "utils/scriptctl" {
		t.Fatalf("unexpected depends: %v", deps)
	}

	cases := []struct {
		local  string
		remote string
		want   bool
	}{
		{"2026.12.17.2", "2026.12.17.3", true},
		{"2026.12.17.3", "2026.12.17.3", false},
		{"2026.12.17.3", "2026.12.17.2", false},
		{"v1.0.0-rc.1", "v1.0.0", true},
		{"v1.0.0", "v1.0.0-rc.1", false},
		{"v1.2.3", "v1.2.10", true},
		{"1.2.3", "v1.2.3", false},
	}
	for _, tc := range cases {
		if got := IsNewerVersion(tc.local, tc.remote); got != tc.want {
			t.Errorf("IsNewerVersion(%q, %q) = %v, want %v", tc.local, tc.remote, got, tc.want)
		}
	}
}

func TestShellBlockApplyReplaceRemove(t *testing.T) {
	tmp := t.TempDir()
	rc := filepath.Join(tmp, ".bashrc")
	if err := os.WriteFile(rc, []byte("export FOO=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := ApplyShellBlock(ctx, rc, "dockmon", "alias dm=dockmon", "linux"); err != nil {
		t.Fatalf("ApplyShellBlock failed: %v", err)
	}
	// Replace existing block idempotently
	if err := ApplyShellBlock(ctx, rc, "dockmon", "alias dm='dockmon --tui'", "linux"); err != nil {
		t.Fatalf("ApplyShellBlock replace failed: %v", err)
	}
	content, err := os.ReadFile(rc)
	if err != nil {
		t.Fatal(err)
	}
	s := string(content)
	if strings.Count(s, "# >>> sciectl:tool:dockmon >>>") != 1 {
		t.Fatalf("expected exactly one marker block, got:\n%s", s)
	}
	if !strings.Contains(s, "alias dm='dockmon --tui'") {
		t.Fatalf("expected updated block body, got:\n%s", s)
	}

	removed, err := RemoveShellBlock(ctx, rc, "dockmon", false, "linux")
	if err != nil || !removed {
		t.Fatalf("RemoveShellBlock failed: removed=%v err=%v", removed, err)
	}
	after, err := os.ReadFile(rc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), "dockmon") {
		t.Fatalf("expected block removed, got:\n%s", string(after))
	}
	if strings.TrimSpace(string(after)) != "export FOO=1" {
		t.Fatalf("expected original content preserved, got:\n%s", string(after))
	}
}

func TestStoreSaveListAndSort(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.RuntimeConfig{
		HomeDir:      tmp,
		XDGStateHome: filepath.Join(tmp, "state"),
		XDGDataHome:  filepath.Join(tmp, "data"),
		TargetOS:     "linux",
	}
	store := NewStore(cfg)

	binA := filepath.Join(tmp, "binA")
	binB := filepath.Join(tmp, "binB")
	if err := os.WriteFile(binA, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binB, []byte("ELF"), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := store.SaveTool(ctx, ToolMeta{
		ToolID:      "git/git-commit",
		CmdName:     "git-commit",
		TargetScope: "local",
		SourceType:  "script",
		Version:     "2026.12.17.1",
		BinPath:     binA,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveTool(ctx, ToolMeta{
		ToolID:      "docker/dockmon",
		CmdName:     "dockmon",
		TargetScope: "local",
		SourceType:  "release",
		SourceRepo:  "parkjunhong/dockmon",
		Version:     "v2.0.3",
		BinSHA256:   SHA256File(binB),
		BinPath:     binB,
	}); err != nil {
		t.Fatal(err)
	}

	recs := store.ListInstalled("local")
	if len(recs) != 2 {
		t.Fatalf("expected 2 installed records, got %d", len(recs))
	}

	sortedAsc, err := SortInstalledRecords("id/asc", recs)
	if err != nil {
		t.Fatal(err)
	}
	if sortedAsc[0].RecID != "docker/dockmon" || sortedAsc[1].RecID != "git/git-commit" {
		t.Fatalf("unexpected asc sort: %+v", sortedAsc)
	}

	sortedDesc, err := SortInstalledRecords("id/desc", recs)
	if err != nil {
		t.Fatal(err)
	}
	if sortedDesc[0].RecID != "git/git-commit" {
		t.Fatalf("unexpected desc sort: %+v", sortedDesc)
	}
}
