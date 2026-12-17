package catalog

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/registry"
)

func TestParseIndexPreservesOrder(t *testing.T) {
	ini := `
# comment
[setup-env]
title=환경구성
description=기본
catalog_file=setup-env.catalog

[docker]
title=Docker
description=Docker tools
catalog_file=docker.catalog
`
	idx := ParseIndex(ini)
	wantOrder := []string{"setup-env", "docker"}
	if !reflect.DeepEqual(idx.Order, wantOrder) {
		t.Fatalf("order mismatch: got %v, want %v", idx.Order, wantOrder)
	}
	if idx.Items["docker"].CatalogFile != "docker.catalog" {
		t.Fatalf("unexpected docker meta: %+v", idx.Items["docker"])
	}
}

func TestResolveIncludesCycleAndLegacyTypo(t *testing.T) {
	tmp := t.TempDir()
	catDir := filepath.Join(tmp, "env", "catalogs")
	if err := os.MkdirAll(catDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile := func(name, body string) {
		if err := os.WriteFile(filepath.Join(catDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("catalogs.ini", `
[base]
title=Base
catalog_file=base.catalog
[child]
title=Child
catalog_file=child.catalog
`)
	writeFile("base.catalog", `
INCLUDES=child
INSTALL_PACKAGES=curl, \
  jq
TOOLS=utils/scriptctl
COMMADNS=legacy-cmd
`)
	writeFile("child.catalog", `
INCLUDES=base
INSTALL_PACKAGES=jq, git
TOOLS=git/git-commit, utils/scriptctl
SSH_KEYS=ymtech-internal
`)

	cfg := &config.RuntimeConfig{
		SourceMode: config.SourceLocal,
		RepoDir:    tmp,
	}
	src := registry.NewSource(cfg)
	idx, err := LoadIndex(context.Background(), src)
	if err != nil {
		t.Fatalf("LoadIndex failed: %v", err)
	}
	plan := NewTransactionPlan()
	if err := Resolve(context.Background(), src, idx, plan, "child"); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	if !reflect.DeepEqual(plan.Catalogs, []string{"base", "child"}) {
		t.Fatalf("unexpected catalog order: %v", plan.Catalogs)
	}
	if !reflect.DeepEqual(plan.InstallPkgs, []string{"curl", "jq", "git"}) {
		t.Fatalf("unexpected install pkgs: %v", plan.InstallPkgs)
	}
	if !reflect.DeepEqual(plan.Tools, []string{"utils/scriptctl", "git/git-commit"}) {
		t.Fatalf("unexpected tools: %v", plan.Tools)
	}
	if !reflect.DeepEqual(plan.Commands, []string{"legacy-cmd"}) {
		t.Fatalf("expected legacy COMMADNS compatibility, got: %v", plan.Commands)
	}
	if !reflect.DeepEqual(plan.SSHKeys, []string{"ymtech-internal"}) {
		t.Fatalf("unexpected ssh keys: %v", plan.SSHKeys)
	}
}
