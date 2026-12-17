package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/parkjunhong/sciectl/src/internal/config"
)

func TestDetectLocalRepoPriority(t *testing.T) {
	tmp := t.TempDir()
	explicitDir := filepath.Join(tmp, "explicit")
	envDir := filepath.Join(tmp, "envrepo")
	for _, d := range []string{explicitDir, envDir} {
		ini := filepath.Join(d, "env", "catalogs", "catalogs.ini")
		if err := os.MkdirAll(filepath.Dir(ini), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ini, []byte("[setup-env]\ntitle=Test\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("SCIECTL_LOCAL_REPO", envDir)
	got, err := DetectLocalRepo(explicitDir)
	if err != nil {
		t.Fatalf("DetectLocalRepo failed: %v", err)
	}
	if got != explicitDir {
		t.Fatalf("expected explicit repo dir %s, got %s", explicitDir, got)
	}

	gotEnv, err := DetectLocalRepo("")
	if err != nil {
		t.Fatalf("DetectLocalRepo via env failed: %v", err)
	}
	if gotEnv != envDir {
		t.Fatalf("expected env repo dir %s, got %s", envDir, gotEnv)
	}
}

func TestSourceLocalAndRemoteDiscovery(t *testing.T) {
	tmp := t.TempDir()
	mustWrite := func(rel, content string) {
		p := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("env/catalogs/catalogs.ini", "[setup-env]\ntitle=Setup\n")
	mustWrite("git/git-commit/git-commit", "#!/usr/bin/env bash\n")
	mustWrite("docker/dockmon/dockmon.release", "TOOL_NAME=dockmon\nREPO=parkjunhong/dockmon\n")
	mustWrite("env/installers/install-htop/install-htop", "#!/usr/bin/env bash\n")
	mustWrite("env/commands/firewall-cmd-set-priority/firewall-cmd-set-priority", "#!/usr/bin/env bash\n")
	mustWrite("env/keys/ymtech-internal/ymtech-internal.pub", "ssh-rsa AAAAB3Nza test@host\n")

	cfg := &config.RuntimeConfig{
		SourceMode: config.SourceLocal,
		RepoDir:    tmp,
		Version:    "v1.0.0",
	}
	src := NewSource(cfg)
	idx, err := src.DiscoverComponents(context.Background())
	if err != nil {
		t.Fatalf("DiscoverComponents local failed: %v", err)
	}
	if len(idx.Tools) != 2 || !idx.ExternalTools["docker/dockmon"] {
		t.Fatalf("unexpected local tools: %+v, ext=%+v", idx.Tools, idx.ExternalTools)
	}
	if len(idx.Installers) != 1 || idx.Installers[0] != "install-htop" {
		t.Fatalf("unexpected installers: %+v", idx.Installers)
	}
	if len(idx.Commands) != 1 || idx.Commands[0] != "firewall-cmd-set-priority" {
		t.Fatalf("unexpected commands: %+v", idx.Commands)
	}
	if len(idx.Keys) != 1 || idx.Keys[0] != "ymtech-internal" {
		t.Fatalf("unexpected keys: %+v", idx.Keys)
	}

	// Remote Tree API & FetchBytes test via httptest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tree":
			resp := map[string]any{
				"tree": []map[string]string{
					{"path": "docker/dockmon/dockmon.release", "type": "blob"},
					{"path": "env/installers/install-htop/install-htop", "type": "blob"},
					{"path": "env/keys/letsencrypt/letsencrypt.pub", "type": "blob"},
				},
			}
			enc := json.NewEncoder(w)
			if err := enc.Encode(resp); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		case "/env/catalogs/catalogs.ini":
			if _, err := w.Write([]byte("[setup-env]\ntitle=Remote\n")); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	remCfg := &config.RuntimeConfig{
		SourceMode:     config.SourceRemote,
		RepoBaseURL:    srv.URL,
		RepoTreeAPIURL: srv.URL + "/tree",
		Version:        "v1.0.0",
	}
	remSrc := NewSource(remCfg)
	if !remSrc.CheckReachable(context.Background()) {
		t.Fatalf("expected remote reachable")
	}
	remIdx, err := remSrc.DiscoverComponents(context.Background())
	if err != nil {
		t.Fatalf("DiscoverComponents remote failed: %v", err)
	}
	if !remIdx.ExternalTools["docker/dockmon"] || len(remIdx.Keys) != 1 {
		t.Fatalf("unexpected remote discovery: %+v", remIdx)
	}
}
