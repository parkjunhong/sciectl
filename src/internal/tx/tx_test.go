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

	ctx := context.Background()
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
