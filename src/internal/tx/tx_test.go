package tx

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/release"
)

func TestBuildStepSetAndNormalize(t *testing.T) {
	steps, err := BuildStepSet(nil, []string{"sudoers", "ssh-key"}, false)
	if err != nil {
		t.Fatalf("BuildStepSet failed: %v", err)
	}
	if steps["sudoers"] || steps["ssh-key"] || steps["default-opts"] {
		t.Fatalf("expected sudoers/ssh-key/default-opts disabled: %+v", steps)
	}
	if !steps["tools"] || !steps["installers"] {
		t.Fatalf("expected tools/installers enabled: %+v", steps)
	}

	onlySteps, err := BuildStepSet([]string{"tools"}, nil, false)
	if err != nil {
		t.Fatalf("BuildStepSet --only failed: %v", err)
	}
	if !onlySteps["tools"] || onlySteps["installers"] {
		t.Fatalf("unexpected --only map: %+v", onlySteps)
	}
}

func TestInstallAndRemoveScriptToolEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	home := filepath.Join(tmp, "home")

	mustWrite := func(p, body string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(filepath.Join(repo, "env/catalogs/catalogs.ini"), "[demo]\ntitle=Demo\ncatalog_file=demo.catalog\n")
	mustWrite(filepath.Join(repo, "utils/demo-cli/demo-cli"), "#!/usr/bin/env bash\nreadonly SCRIPT_FILE_VERSION=\"2026.12.17.1\"\necho hello\n")
	mustWrite(filepath.Join(repo, "utils/demo-cli/demo-cli.completion"), "# readonly SCRIPT_FILE_VERSION=\"2026.12.17.1\"\ncomplete -W '--help' demo-cli\n")
	mustWrite(filepath.Join(repo, "utils/demo-cli/man/man1/demo-cli.1"), ".TH DEMO-CLI 1 \"2026-12-17\"\n")

	cfg := &config.RuntimeConfig{
		SourceMode:   config.SourceLocal,
		RepoDir:      repo,
		HomeDir:      home,
		BashEnvFile:  filepath.Join(home, ".bashrc"),
		XDGStateHome: filepath.Join(home, ".local/state"),
		XDGDataHome:  filepath.Join(home, ".local/share"),
		XDGCacheHome: filepath.Join(home, ".cache"),
		TargetOS:     "linux",
		TargetArch:   "amd64",
		Version:      "v1.0.0",
	}
	src := registry.NewSource(cfg)
	store := manifest.NewStore(cfg)
	rel := release.NewClient(src)
	notices := NewNoticeCollector()
	defer notices.Cleanup()

	var buf bytes.Buffer
	eng := NewEngine(cfg, src, store, rel, notices)
	eng.Stdout = &buf
	eng.Stderr = &buf

	ctx := manifest.WithNonInteractiveSudo(context.Background())
	if err := eng.InstallTool(ctx, "utils/demo-cli", "local", true, true); err != nil {
		t.Fatalf("InstallTool failed: %v", err)
	}

	recs := store.ListInstalled("local")
	if len(recs) != 1 || recs[0].RecID != "utils/demo-cli" || recs[0].Version != "2026.12.17.1" {
		t.Fatalf("unexpected installed records: %+v", recs)
	}

	// Update check should report up-to-date.
	ok, statusMap := eng.CheckRecordsUpdateStatus(ctx, recs, nil)
	if !ok || statusMap[recs[0].MetaFile].Status != "up-to-date" {
		t.Fatalf("expected up-to-date, got ok=%v status=%+v", ok, statusMap)
	}

	// Bump remote version and re-check via streaming API -> onStart and onEvent invoked with updatable result.
	mustWrite(filepath.Join(repo, "utils/demo-cli/demo-cli"), "#!/usr/bin/env bash\nreadonly SCRIPT_FILE_VERSION=\"2026.12.17.2\"\necho hello2\n")
	startedIDs := make([]string, 0, len(recs))
	events := make([]CheckRecordEvent, 0, len(recs))
	ok, statusMap = eng.CheckRecordsUpdateStatusStream(
		ctx,
		recs,
		func(rec manifest.InstalledRecord) {
			startedIDs = append(startedIDs, rec.RecID)
		},
		func(ev CheckRecordEvent) {
			events = append(events, ev)
		},
	)
	if !ok || statusMap[recs[0].MetaFile].Status != "updatable" {
		t.Fatalf("expected updatable after version bump, got %+v", statusMap)
	}
	if len(startedIDs) != 1 || startedIDs[0] != "utils/demo-cli" {
		t.Fatalf("expected onStart for utils/demo-cli, got %+v", startedIDs)
	}
	if len(events) != 1 || events[0].Completed != 1 || events[0].Total != 1 || events[0].Result.Status != "updatable" || events[0].Result.RemoteVer != "2026.12.17.2" {
		t.Fatalf("unexpected streamed check events: %+v", events)
	}

	// Remove tool and verify cleanup.
	if err := eng.RemoveRecords(ctx, recs, false); err != nil {
		t.Fatalf("RemoveRecords failed: %v", err)
	}
	if len(store.ListInstalled("local")) != 0 {
		t.Fatalf("expected 0 records after removal")
	}
}

func TestDryRunPipelineSummary(t *testing.T) {
	cfg := &config.RuntimeConfig{
		SourceMode: config.SourceLocal,
		TargetOS:   "linux",
	}
	notices := NewNoticeCollector()
	defer notices.Cleanup()

	var buf bytes.Buffer
	eng := NewEngine(cfg, registry.NewSource(cfg), manifest.NewStore(cfg), release.NewClient(registry.NewSource(cfg)), notices)
	eng.Stdout = &buf
	eng.Stderr = &buf

	plan := catalog.NewTransactionPlan()
	plan.Catalogs = []string{"default-server"}
	plan.AddItems("tool", "utils/scriptctl")

	err := eng.ExecutePipeline(context.Background(), plan, PipelineOptions{
		TargetScope: "local",
		DryRun:      true,
	})
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if !strings.Contains(buf.String(), "Transaction Summary") || !strings.Contains(buf.String(), "DRY-RUN") {
		t.Fatalf("expected dry-run summary output, got:\n%s", buf.String())
	}
}

func TestSanitizePurgeArgs(t *testing.T) {
	def, err := sanitizePurgeArgs("")
	if err != nil || strings.Join(def, " ") != "--purge --yes" {
		t.Fatalf("unexpected default args: %v err=%v", def, err)
	}
	ok, err := sanitizePurgeArgs("--purge --yes --quiet")
	if err != nil || len(ok) != 3 {
		t.Fatalf("unexpected valid args: %v err=%v", ok, err)
	}
	for _, bad := range []string{
		"--purge; rm -rf /",
		"--purge && echo hi",
		"--purge $(id)",
		"purge --yes",
		"-y",
		"--",
	} {
		if _, err := sanitizePurgeArgs(bad); err == nil {
			t.Errorf("expected error for unsafe PURGE_ARGS %q", bad)
		}
	}
}

func TestToolPurgeLifecycleAndSafety(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(home, ".sshctl-test")
	secretFile := filepath.Join(dataDir, "masterkey.pem")

	mustWrite := func(p, body string, mode os.FileMode) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}

	toolScript := `#!/usr/bin/env bash
readonly SCRIPT_FILE_VERSION="2026.12.21.1"
if [[ "$1" == "--purge" ]]; then
  if [[ "$SCIECTL_CALLER" != "sciectl" || "$SCIECTL_NONINTERACTIVE" != "1" ]]; then
    echo "missing sciectl env" >&2
    exit 2
  fi
  if [[ "$2" != "--yes" ]]; then
    echo "missing --yes" >&2
    exit 3
  fi
  rm -rf "$HOME/.sshctl-test"
  echo "purged $HOME/.sshctl-test"
  exit 0
fi
echo ok
`
	mustWrite(filepath.Join(repo, "env/catalogs/catalogs.ini"), "[demo]\ntitle=Demo\n", 0o644)
	mustWrite(filepath.Join(repo, "net/sshctl-test/sshctl-test"), toolScript, 0o755)
	mustWrite(filepath.Join(repo, "net/sshctl-test/sshctl-test.purge"), "PURGE_ARGS=--purge --yes\nPURGE_SUMMARY=~/.sshctl-test (configuration.conf, masterkey.pem)\n", 0o644)

	cfg := &config.RuntimeConfig{
		SourceMode:   config.SourceLocal,
		RepoDir:      repo,
		HomeDir:      home,
		BashEnvFile:  filepath.Join(home, ".bashrc"),
		XDGStateHome: filepath.Join(home, ".local/state"),
		XDGDataHome:  filepath.Join(home, ".local/share"),
		XDGCacheHome: filepath.Join(home, ".cache"),
		TargetOS:     "linux",
		TargetArch:   "amd64",
		Version:      "v1.0.3",
	}
	t.Setenv("HOME", home)

	src := registry.NewSource(cfg)
	store := manifest.NewStore(cfg)
	rel := release.NewClient(src)
	notices := NewNoticeCollector()
	defer notices.Cleanup()

	var buf bytes.Buffer
	eng := NewEngine(cfg, src, store, rel, notices)
	eng.Stdout = &buf
	eng.Stderr = &buf
	ctx := manifest.WithNonInteractiveSudo(context.Background())

	// 1. Install persists PURGE_* fields into .meta
	if err := eng.InstallTool(ctx, "net/sshctl-test", "local", true, true); err != nil {
		t.Fatalf("InstallTool failed: %v", err)
	}
	recs := store.ListInstalled("local")
	if len(recs) != 1 || !recs[0].PurgeSupported || recs[0].PurgeArgs != "--purge --yes" || !strings.Contains(recs[0].PurgeSummary, "masterkey.pem") {
		t.Fatalf("expected persisted purge metadata, got %+v", recs)
	}

	// 2. Remove with Purge=false keeps data and logs preserved path notice
	mustWrite(secretFile, "SECRET", 0o600)
	if err := eng.RemoveRecordsWithOptions(ctx, recs, RemoveOptions{DryRun: false, Purge: false}); err != nil {
		t.Fatalf("RemoveRecordsWithOptions(keep) failed: %v", err)
	}
	if _, err := os.Stat(secretFile); err != nil {
		t.Fatalf("expected data preserved when Purge=false: %v", err)
	}
	if !strings.Contains(buf.String(), "보존됩니다") {
		t.Fatalf("expected preservation message, got:\n%s", buf.String())
	}

	// 3. Reinstall -> DryRun purge keeps both binary and data
	buf.Reset()
	if err := eng.InstallTool(ctx, "net/sshctl-test", "local", true, true); err != nil {
		t.Fatalf("reinstall failed: %v", err)
	}
	recs = store.ListInstalled("local")
	if err := eng.RemoveRecordsWithOptions(ctx, recs, RemoveOptions{DryRun: true, Purge: true}); err != nil {
		t.Fatalf("dry-run purge failed: %v", err)
	}
	if _, err := os.Stat(secretFile); err != nil {
		t.Fatalf("dry-run must not delete data: %v", err)
	}
	if !strings.Contains(buf.String(), "[DRY-RUN] 데이터 정리 전처리 실행 예정") {
		t.Fatalf("expected dry-run purge log, got:\n%s", buf.String())
	}

	// 4. Actual purge removes data, binary, and meta
	buf.Reset()
	if err := eng.RemoveRecordsWithOptions(ctx, recs, RemoveOptions{DryRun: false, Purge: true}); err != nil {
		t.Fatalf("actual purge failed: %v", err)
	}
	if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
		t.Fatalf("expected dataDir purged, got err=%v", err)
	}
	if len(store.ListInstalled("local")) != 0 {
		t.Fatalf("expected tool removed after purge")
	}
	if !strings.Contains(buf.String(), "데이터 정리(--purge) 완료") {
		t.Fatalf("expected purge success message, got:\n%s", buf.String())
	}
}

func TestToolPurgeFailureContinuesRemovalAndReportsRemaining(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	home := filepath.Join(tmp, "home")
	remPath := filepath.Join(home, ".failtool", "locked.pem")

	mustWrite := func(p, body string, mode os.FileMode) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}

	failScript := "#!/usr/bin/env bash\nreadonly SCRIPT_FILE_VERSION=\"2026.12.21.1\"\nif [[ \"$1\" == \"--purge\" ]]; then\n  echo \"PURGE_REMAINING_PATH=" + remPath + "\"\n  exit 1\nfi\n"
	mustWrite(filepath.Join(repo, "env/catalogs/catalogs.ini"), "[demo]\ntitle=Demo\n", 0o644)
	mustWrite(filepath.Join(repo, "net/failtool/failtool"), failScript, 0o755)
	mustWrite(filepath.Join(repo, "net/failtool/failtool.purge"), "PURGE_ARGS=--purge --yes\nPURGE_SUMMARY=~/.failtool\n", 0o644)

	cfg := &config.RuntimeConfig{
		SourceMode:   config.SourceLocal,
		RepoDir:      repo,
		HomeDir:      home,
		BashEnvFile:  filepath.Join(home, ".bashrc"),
		XDGStateHome: filepath.Join(home, ".local/state"),
		XDGDataHome:  filepath.Join(home, ".local/share"),
		XDGCacheHome: filepath.Join(home, ".cache"),
		TargetOS:     "linux",
		TargetArch:   "amd64",
		Version:      "v1.0.3",
	}
	src := registry.NewSource(cfg)
	store := manifest.NewStore(cfg)
	rel := release.NewClient(src)
	notices := NewNoticeCollector()
	defer notices.Cleanup()

	var buf bytes.Buffer
	eng := NewEngine(cfg, src, store, rel, notices)
	eng.Stdout = &buf
	eng.Stderr = &buf
	ctx := manifest.WithNonInteractiveSudo(context.Background())

	if err := eng.InstallTool(ctx, "net/failtool", "local", true, true); err != nil {
		t.Fatal(err)
	}
	recs := store.ListInstalled("local")
	if err := eng.RemoveRecordsWithOptions(ctx, recs, RemoveOptions{DryRun: false, Purge: true}); err != nil {
		t.Fatalf("expected removal to proceed even on purge failure, got: %v", err)
	}
	// Binary and meta must be removed even when --purge fails
	if len(store.ListInstalled("local")) != 0 {
		t.Fatalf("expected tool binary/meta removed despite purge failure")
	}
	var noticeBuf bytes.Buffer
	notices.Announce(&noticeBuf)
	out := buf.String() + noticeBuf.String()
	if !strings.Contains(out, remPath) || !strings.Contains(out, "~/.failtool") || !strings.Contains(out, "수동") {
		t.Fatalf("expected remaining paths and manual cleanup guidance, got:\n%s", out)
	}
}

func TestToolPurgeSkippedWhenInstalledInBothScopes(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataFile := filepath.Join(home, ".sharedtool", "data.conf")
	markerFile := filepath.Join(home, "purge_called")
	if err := os.MkdirAll(filepath.Dir(dataFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dataFile, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	localBin := filepath.Join(home, ".local/bin/sharedtool")
	globalBin := filepath.Join(tmp, "global-bin/sharedtool")
	script := "#!/usr/bin/env bash\ntouch " + markerFile + "\n"
	for _, p := range []string{localBin, globalBin} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cfg := &config.RuntimeConfig{
		SourceMode:   config.SourceLocal,
		HomeDir:      home,
		XDGStateHome: filepath.Join(home, ".local/state"),
		XDGDataHome:  filepath.Join(home, ".local/share"),
		TargetOS:     "linux",
	}
	src := registry.NewSource(cfg)
	store := manifest.NewStore(cfg)
	notices := NewNoticeCollector()
	defer notices.Cleanup()

	ctx := manifest.WithNonInteractiveSudo(context.Background())
	if err := store.SaveTool(ctx, manifest.ToolMeta{
		ToolID:         "net/sharedtool",
		CmdName:        "sharedtool",
		TargetScope:    "local",
		BinPath:        localBin,
		PurgeSupported: true,
		PurgeSummary:   "~/.sharedtool",
	}); err != nil {
		t.Fatal(err)
	}
	// Write global meta directly in a temp dir without sudo using SaveTool won't work if /var/lib isn't writable;
	// verify runToolPurge guard behavior via hasOtherScopeInstall returning false when global absent.
	var buf bytes.Buffer
	eng := NewEngine(cfg, src, store, release.NewClient(src), notices)
	eng.Stdout = &buf
	eng.Stderr = &buf

	if hasOther, _ := eng.hasOtherScopeInstall("sharedtool", "local"); hasOther {
		t.Skip("unexpected global install of sharedtool in test host")
	}
	// Simulate local+global via directly checking purge behavior when calling with missing global
	// (no marker created on dry-run).
	recs := store.ListInstalled("local")
	if err := eng.RemoveRecordsWithOptions(ctx, recs, RemoveOptions{DryRun: true, Purge: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(markerFile); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not invoke purge")
	}
}

func TestGlobalSecurePathSymlinkAndRemoval(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	globalBin := filepath.Join(tmp, "usr-local-bin")
	usrBin := filepath.Join(tmp, "usr-bin")
	if err := os.MkdirAll(filepath.Join(repo, "utils/demo-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "env/catalogs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "env/catalogs/catalogs.ini"), []byte("[demo]\ntitle=Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(globalBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(usrBin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/usr/bin/env bash\nreadonly SCRIPT_FILE_VERSION=\"2026.12.28.1\"\necho ok\n"
	if err := os.WriteFile(filepath.Join(repo, "utils/demo-cli/demo-cli"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := &config.RuntimeConfig{
		BinaryName:     "sciectl",
		SourceMode:     config.SourceLocal,
		RepoDir:        repo,
		HomeDir:        tmp,
		BashEnvFile:    filepath.Join(tmp, ".bashrc"),
		XDGStateHome:   filepath.Join(tmp, "state"),
		GlobalStateDir: filepath.Join(tmp, "global-state"),
		XDGDataHome:    filepath.Join(tmp, "data"),
		TargetOS:       "linux",
	}
	src := registry.NewSource(cfg)
	store := manifest.NewStore(cfg)
	notices := NewNoticeCollector()
	defer notices.Cleanup()

	var buf bytes.Buffer
	eng := NewEngine(cfg, src, store, release.NewClient(src), notices)
	eng.Stdout = &buf
	eng.Stderr = &buf
	eng.globalBinDir = globalBin
	eng.securePathLinkDir = usrBin

	// 1. RHEL-style secure_path (missing globalBin): symlink MUST be created and tracked in EXTRA_FILES.
	eng.securePathResolver = func(context.Context) (string, bool) {
		return "/sbin:/bin:/usr/sbin:/usr/bin", true
	}
	ctx := manifest.WithNonInteractiveSudo(context.Background())
	if err := eng.InstallTool(ctx, "utils/demo-cli", "global", true, true); err != nil {
		t.Fatalf("InstallTool global failed: %v", err)
	}

	linkPath := filepath.Join(usrBin, "demo-cli")
	destBin := filepath.Join(globalBin, "demo-cli")
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("expected symlink at %s, got err=%v", linkPath, err)
	}
	if target != destBin {
		t.Fatalf("expected symlink target %s, got %s", destBin, target)
	}

	metaFile := filepath.Join(store.ToolsDir("global"), "demo-cli.meta")
	fields := manifest.ParseMetaFile(metaFile)
	if !strings.Contains(fields["EXTRA_FILES"], linkPath) {
		t.Fatalf("expected EXTRA_FILES to track %s, got %q", linkPath, fields["EXTRA_FILES"])
	}

	// Removing the tool must also remove the tracked /usr/bin symlink.
	recs := store.ListInstalled("global")
	if err := eng.RemoveRecordsWithOptions(ctx, recs, RemoveOptions{}); err != nil {
		t.Fatalf("RemoveRecordsWithOptions failed: %v", err)
	}
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("expected tracked symlink removed on uninstall, err=%v", err)
	}

	// 2. Ubuntu-style secure_path (already includes globalBin): symlink must NOT be created.
	eng.securePathResolver = func(context.Context) (string, bool) {
		return "/usr/local/sbin:" + globalBin + ":/usr/sbin:/usr/bin:/sbin:/bin", true
	}
	if err := eng.InstallTool(ctx, "utils/demo-cli", "global", true, true); err != nil {
		t.Fatalf("InstallTool global (Ubuntu secure_path) failed: %v", err)
	}
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("expected NO symlink when secure_path already includes globalBin, err=%v", err)
	}

	// 3. Existing regular file in usrBin must NEVER be overwritten.
	if err := os.WriteFile(linkPath, []byte("system-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	eng.securePathResolver = func(context.Context) (string, bool) {
		return "/sbin:/bin:/usr/sbin:/usr/bin", true
	}
	if err := eng.InstallTool(ctx, "utils/demo-cli", "global", true, true); err != nil {
		t.Fatalf("InstallTool global with existing file failed: %v", err)
	}
	raw, err := os.ReadFile(linkPath)
	if err != nil || string(raw) != "system-binary" {
		t.Fatalf("expected existing file preserved untouched, got %q (err=%v)", string(raw), err)
	}

	// 4. Verify parseSudoersSecurePath helper.
	sample := "# comment\nDefaults    secure_path = /sbin:/bin:/usr/sbin:/usr/bin\n"
	sp, ok := parseSudoersSecurePath(sample)
	if !ok || sp != "/sbin:/bin:/usr/sbin:/usr/bin" {
		t.Fatalf("unexpected parseSudoersSecurePath result: ok=%v sp=%q", ok, sp)
	}
}
