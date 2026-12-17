package hook

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecuteScriptTracksArtifactsAndNotices(t *testing.T) {
	tmp := t.TempDir()
	noticeFile := filepath.Join(tmp, "notice.tmp")
	trackFile := filepath.Join(tmp, "track.tmp")
	if err := os.WriteFile(noticeFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(trackFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	script := []byte(`#!/usr/bin/env bash
set -euo pipefail
echo_i "hook-started"
_add_notice "Check post-install notice"
sciectl_track_file "/tmp/a.conf"
sciectl_track_dir "/tmp/a.d"
sciectl_track_block "$HOME/.bashrc" "mytool"
`)

	var out bytes.Buffer
	err := ExecuteScript(context.Background(), nil, "env/installers/test/test", ExecOptions{
		NoticeFile:    noticeFile,
		TrackFile:     trackFile,
		ScriptContent: script,
		Stdout:        &out,
		Stderr:        &out,
	})
	if err != nil {
		t.Fatalf("ExecuteScript failed: %v\noutput:\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "hook-started") {
		t.Fatalf("expected hook output, got %q", out.String())
	}

	tracked := ParseTrackFile(trackFile)
	if len(tracked.Files) != 1 || tracked.Files[0] != "/tmp/a.conf" {
		t.Fatalf("unexpected tracked files: %+v", tracked.Files)
	}
	if len(tracked.Dirs) != 1 || tracked.Dirs[0] != "/tmp/a.d" {
		t.Fatalf("unexpected tracked dirs: %+v", tracked.Dirs)
	}
	if len(tracked.ShellBlocks) != 1 || !strings.HasSuffix(tracked.ShellBlocks[0], "|mytool") {
		t.Fatalf("unexpected tracked shell blocks: %+v", tracked.ShellBlocks)
	}

	noticeBytes, err := os.ReadFile(noticeFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(noticeBytes), "Check post-install notice") {
		t.Fatalf("expected notice captured, got %q", string(noticeBytes))
	}
}

func TestExecuteScriptBlocksPlainHTTP(t *testing.T) {
	err := ExecuteScript(context.Background(), nil, "http://example.com/evil.sh", ExecOptions{})
	if err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("expected HTTPS security error, got %v", err)
	}
}
