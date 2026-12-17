package config

import (
	"path/filepath"
	"testing"
)

func TestLoadAndSaveSettings(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "sciectl", "settings.json")

	// Missing file returns defaults without error.
	got, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("LoadSettings missing file failed: %v", err)
	}
	if got.DefaultScope != "local" || got.DownloadStreams != DefaultDownloadStreams {
		t.Fatalf("unexpected default settings: %+v", got)
	}

	want := Settings{
		DefaultScope:    "global",
		DefaultTab:      "catalogs",
		DefaultOrderBy:  "time/desc",
		AutoUpdate:      false,
		DownloadStreams: 6,
		SplitRatio:      0.60,
		LastRepoDir:     "/tmp/shellscripts",
	}
	if err := SaveSettings(path, want); err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}

	loaded, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("LoadSettings failed: %v", err)
	}
	if loaded != want {
		t.Fatalf("settings mismatch: got %+v, want %+v", loaded, want)
	}
}

func TestResolveRuntimeEnvOverrides(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	t.Setenv("SCIECTL_FORCE_OS", "darwin")
	t.Setenv("SCIECTL_FORCE_ARCH", "aarch64")
	t.Setenv("SCIECTL_DOWNLOAD_STREAMS", "8")
	t.Setenv("SCIECTL_PARALLEL_MIN_BYTES", "2097152")
	t.Setenv("_SCIECTL_SELF_UPDATED", "1")
	t.Setenv("SCIECTL_LOCAL_REPO", "/opt/shellscripts")

	cfg := ResolveRuntime("sciectl", "v1.0.0", "2026.12.17", "abc1234")
	if cfg.TargetOS != "darwin" || cfg.TargetArch != "arm64" {
		t.Fatalf("unexpected platform: %s/%s", cfg.TargetOS, cfg.TargetArch)
	}
	if !cfg.SelfUpdatedSkip {
		t.Fatalf("expected SelfUpdatedSkip=true when _SCIECTL_SELF_UPDATED=1")
	}
	if cfg.DownloadStreams != 8 || cfg.ParallelMinBytes != 2097152 {
		t.Fatalf("unexpected download config: streams=%d min=%d", cfg.DownloadStreams, cfg.ParallelMinBytes)
	}
	if cfg.RepoDir != "/opt/shellscripts" {
		t.Fatalf("unexpected RepoDir: %s", cfg.RepoDir)
	}
	if cfg.LocalCompletionFile("sciectl") != filepath.Join(tmp, ".bash_completion.d", "sciectl.completion") {
		t.Fatalf("unexpected darwin completion file: %s", cfg.LocalCompletionFile("sciectl"))
	}
}
