package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

func TestRemoteDiscoveryETagAndInMemoryCache(t *testing.T) {
	var hits atomic.Int32
	var gotIfNoneMatch atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tree" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		inm := r.Header.Get("If-None-Match")
		gotIfNoneMatch.Store(inm)
		if inm == `"tree-v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"tree-v1"`)
		if err := json.NewEncoder(w).Encode(map[string]any{
			"tree": []map[string]string{
				{"path": "docker/dockmon/dockmon.release", "type": "blob"},
				{"path": "git/git-commit/git-commit", "type": "blob"},
				{"path": "env/installers/install-htop/install-htop", "type": "blob"},
				{"path": "env/keys/ymtech-internal/ymtech-internal.pub", "type": "blob"},
			},
		}); err != nil {
			t.Errorf("encode tree response: %v", err)
		}
	}))
	defer srv.Close()

	cacheHome := t.TempDir()
	cfg := &config.RuntimeConfig{
		SourceMode:     config.SourceRemote,
		RepoBaseURL:    srv.URL,
		RepoTreeAPIURL: srv.URL + "/tree",
		XDGCacheHome:   cacheHome,
		Version:        "v1.1.0",
	}
	src := NewSource(cfg)

	// 1st call: fetches 200 OK and persists components_index.json with ETag
	idx1, err := src.DiscoverComponents(context.Background())
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if idx1.FromFallback || idx1.Source != ComponentSourceGitHubAPI {
		t.Fatalf("unexpected source metadata: source=%q fallback=%v", idx1.Source, idx1.FromFallback)
	}
	if !idx1.ExternalTools["docker/dockmon"] {
		t.Fatalf("expected docker/dockmon marked external, got: %+v", idx1.ExternalTools)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 API hit, got %d", hits.Load())
	}

	// 2nd call without reset: served from in-memory cache (0 extra API hits)
	idx2, err := src.DiscoverComponents(context.Background())
	if err != nil || idx2.Total() != idx1.Total() || hits.Load() != 1 {
		t.Fatalf("expected in-memory cache hit without extra request: err=%v hits=%d", err, hits.Load())
	}

	// 3rd call after reset: sends If-None-Match and handles 304 Not Modified
	src.ResetComponentCache()
	idx3, err := src.DiscoverComponents(context.Background())
	if err != nil {
		t.Fatalf("expected nil error on 304 Not Modified, got: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 API hits after reset, got %d", hits.Load())
	}
	if inm, _ := gotIfNoneMatch.Load().(string); inm != `"tree-v1"` {
		t.Fatalf("expected If-None-Match header %q, got %q", `"tree-v1"`, inm)
	}
	if idx3.FromFallback || idx3.Source != ComponentSourceGitHubAPI || !idx3.ExternalTools["docker/dockmon"] {
		t.Fatalf("unexpected 304 index: %+v", idx3)
	}
}

func TestRemoteDiscoveryFallbackChain(t *testing.T) {
	rateLimitHandler := func(serveCatalogs bool) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/tree":
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", "1797910000")
				http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
			case "/env/catalogs/catalogs.ini":
				if !serveCatalogs {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte("[dev]\ntitle=Dev\ncatalog_file=dev.catalog\n"))
			case "/env/catalogs/dev.catalog":
				if !serveCatalogs {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte("TOOLS=\\\n  git/git-commit, \\\n  utils/scriptctl\nINSTALLERS=install-htop\nCOMMADNS=firewall-cmd-set-priority\nSSH_KEYS=ymtech-internal\n"))
			default:
				http.NotFound(w, r)
			}
		})
	}

	// 1. cache-json fallback
	t.Run("cache-json", func(t *testing.T) {
		srv := httptest.NewServer(rateLimitHandler(true))
		defer srv.Close()
		cacheHome := t.TempDir()
		cacheFile := filepath.Join(cacheHome, "sciectl", componentCacheFileName)
		saveComponentIndexJSON(cacheFile, srv.URL+"/tree", `"e1"`, &ComponentIndex{
			Tools:         []string{"docker/dockmon", "env/sciectl"},
			ExternalTools: map[string]bool{"docker/dockmon": true},
			Installers:    []string{"install-htop"},
			Keys:          []string{"ymtech-internal"},
		})

		src := NewSource(&config.RuntimeConfig{
			SourceMode:     config.SourceRemote,
			RepoBaseURL:    srv.URL,
			RepoTreeAPIURL: srv.URL + "/tree",
			XDGCacheHome:   cacheHome,
		})
		idx, err := src.DiscoverComponents(context.Background())
		if err == nil || !strings.Contains(err.Error(), "Rate Limit") || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
			t.Fatalf("expected rate limit error hint, got: %v", err)
		}
		if !idx.FromFallback || idx.Source != ComponentSourceCacheJSON || !idx.ExternalTools["docker/dockmon"] {
			t.Fatalf("unexpected cache-json fallback: %+v", idx)
		}
	})

	// 2. cache-canonical fallback
	t.Run("cache-canonical", func(t *testing.T) {
		srv := httptest.NewServer(rateLimitHandler(true))
		defer srv.Close()
		cacheHome := t.TempDir()
		dir := filepath.Join(cacheHome, "sciectl")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "canonical_tools.txt"), []byte("git/git-commit sys/vim-cli\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "canonical_installers.txt"), []byte("install-htop\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		src := NewSource(&config.RuntimeConfig{
			SourceMode:     config.SourceRemote,
			RepoBaseURL:    srv.URL,
			RepoTreeAPIURL: srv.URL + "/tree",
			XDGCacheHome:   cacheHome,
		})
		idx, err := src.DiscoverComponents(context.Background())
		if err == nil {
			t.Fatalf("expected error when falling back to canonical cache")
		}
		if !idx.FromFallback || idx.Source != ComponentSourceCacheCanonical || idx.Total() != 3 {
			t.Fatalf("unexpected canonical fallback: %+v", idx)
		}
	})

	// 3. catalog-union fallback
	t.Run("catalog-union", func(t *testing.T) {
		srv := httptest.NewServer(rateLimitHandler(true))
		defer srv.Close()
		src := NewSource(&config.RuntimeConfig{
			SourceMode:     config.SourceRemote,
			RepoBaseURL:    srv.URL,
			RepoTreeAPIURL: srv.URL + "/tree",
			XDGCacheHome:   t.TempDir(),
		})
		idx, err := src.DiscoverComponents(context.Background())
		if err == nil {
			t.Fatalf("expected error when falling back to catalog union")
		}
		if !idx.FromFallback || idx.Source != ComponentSourceCatalogUnion {
			t.Fatalf("unexpected catalog-union fallback: source=%q fallback=%v", idx.Source, idx.FromFallback)
		}
		// tools: env/sciectl, git/git-commit, utils/scriptctl (3) + inst(1) + cmd(1) + key(1) = 6
		if idx.Total() != 6 || len(idx.Commands) != 1 || idx.Commands[0] != "firewall-cmd-set-priority" {
			t.Fatalf("unexpected catalog-union items: %+v", idx)
		}
	})

	// 4. builtin-fallback (14 items)
	t.Run("builtin-fallback", func(t *testing.T) {
		srv := httptest.NewServer(rateLimitHandler(false))
		defer srv.Close()
		src := NewSource(&config.RuntimeConfig{
			SourceMode:     config.SourceRemote,
			RepoBaseURL:    srv.URL,
			RepoTreeAPIURL: srv.URL + "/tree",
			XDGCacheHome:   t.TempDir(),
		})
		idx, err := src.DiscoverComponents(context.Background())
		if err == nil {
			t.Fatalf("expected error on builtin fallback")
		}
		if !idx.FromFallback || idx.Source != ComponentSourceBuiltinFallback || idx.Total() != 14 {
			t.Fatalf("unexpected builtin fallback: source=%q fallback=%v total=%d", idx.Source, idx.FromFallback, idx.Total())
		}
	})
}

func TestRemoteDiscoveryTransientRetry(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		if err := json.NewEncoder(w).Encode(map[string]any{
			"tree": []map[string]string{
				{"path": "git/git-commit/git-commit", "type": "blob"},
			},
		}); err != nil {
			t.Errorf("encode tree response: %v", err)
		}
	}))
	defer srv.Close()

	src := NewSource(&config.RuntimeConfig{
		SourceMode:     config.SourceRemote,
		RepoBaseURL:    srv.URL,
		RepoTreeAPIURL: srv.URL + "/tree",
		XDGCacheHome:   t.TempDir(),
	})
	idx, err := src.DiscoverComponents(context.Background())
	if err != nil {
		t.Fatalf("expected retry to succeed, got: %v", err)
	}
	if idx.FromFallback || hits.Load() != 2 {
		t.Fatalf("expected 2 hits and non-fallback result, got hits=%d fallback=%v", hits.Load(), idx.FromFallback)
	}
}
