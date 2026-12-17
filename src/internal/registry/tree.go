package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/parkjunhong/sciectl/src/internal/config"
)

// ComponentIndex holds discovered Canonical components in the shellscripts registry.
type ComponentIndex struct {
	Tools         []string
	ExternalTools map[string]bool
	Installers    []string
	Commands      []string
	Keys          []string
}

type gitTreeResponse struct {
	Tree []struct {
		Path string `json:"path"`
		Type string `json:"type"`
	} `json:"tree"`
}

// DiscoverComponents scans either the local repository filesystem or the GitHub Git Trees API.
func (s *Source) DiscoverComponents(ctx context.Context) (*ComponentIndex, error) {
	if s.cfg.SourceMode == config.SourceLocal {
		root, err := s.LocalRepoRoot()
		if err != nil {
			return nil, err
		}
		return discoverLocalComponents(root)
	}
	return s.discoverRemoteComponents(ctx)
}

func discoverLocalComponents(root string) (*ComponentIndex, error) {
	toolSet := make(map[string]struct{})
	extTools := make(map[string]bool)
	instSet := make(map[string]struct{})
	cmdSet := make(map[string]struct{})
	keySet := make(map[string]struct{})

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (strings.HasPrefix(name, ".") || name == "tmp" || name == "docs") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil
		}
		classifyRelPath(filepath.ToSlash(rel), toolSet, extTools, instSet, cmdSet, keySet)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan local repo %s: %w", root, err)
	}

	if fileExists(filepath.Join(root, "docker", "install-docker", "install-docker")) {
		instSet["docker/install-docker"] = struct{}{}
	}

	return buildComponentIndex(toolSet, extTools, instSet, cmdSet, keySet), nil
}

func (s *Source) discoverRemoteComponents(ctx context.Context) (*ComponentIndex, error) {
	toolSet := make(map[string]struct{})
	extTools := make(map[string]bool)
	instSet := make(map[string]struct{})
	cmdSet := make(map[string]struct{})
	keySet := make(map[string]struct{})

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, s.cfg.RepoTreeAPIURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", s.UserAgent())
	if s.cfg.GitHubToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.cfg.GitHubToken)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fallbackComponentIndex(), err
	}
	body, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if readErr != nil {
		return fallbackComponentIndex(), readErr
	}
	if closeErr != nil {
		return fallbackComponentIndex(), closeErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fallbackComponentIndex(), fmt.Errorf("GitHub Tree API HTTP %d", resp.StatusCode)
	}

	var parsed gitTreeResponse
	if unmarshalErr := json.Unmarshal(body, &parsed); unmarshalErr != nil {
		return fallbackComponentIndex(), unmarshalErr
	}

	for _, item := range parsed.Tree {
		if item.Type != "blob" {
			continue
		}
		classifyRelPath(item.Path, toolSet, extTools, instSet, cmdSet, keySet)
		if item.Path == "docker/install-docker/install-docker" {
			instSet["docker/install-docker"] = struct{}{}
		}
	}

	if len(toolSet) > 0 {
		toolSet["env/sciectl"] = struct{}{}
	}
	return buildComponentIndex(toolSet, extTools, instSet, cmdSet, keySet), nil
}

func classifyRelPath(
	slashPath string,
	toolSet map[string]struct{},
	extTools map[string]bool,
	instSet map[string]struct{},
	cmdSet map[string]struct{},
	keySet map[string]struct{},
) {
	parts := strings.Split(slashPath, "/")
	if len(parts) == 3 {
		catName, toolName, fileName := parts[0], parts[1], parts[2]
		if strings.HasPrefix(catName, ".") || catName == "tmp" || catName == "docs" {
			return
		}
		if catName == "env" && (toolName == "installers" || toolName == "commands" || toolName == "keys" || toolName == "catalogs") {
			return
		}
		if fileName == toolName || fileName == toolName+".sh" || fileName == toolName+".release" {
			tid := catName + "/" + toolName
			toolSet[tid] = struct{}{}
			if fileName == toolName+".release" {
				extTools[tid] = true
			}
		}
		return
	}

	if len(parts) == 4 && parts[0] == "env" {
		sub, name, fileName := parts[1], parts[2], parts[3]
		switch sub {
		case "installers":
			if fileName == name || fileName == name+".sh" {
				instSet[name] = struct{}{}
			}
		case "commands":
			if fileName == name || fileName == name+".sh" {
				cmdSet[name] = struct{}{}
			}
		case "keys":
			if strings.HasSuffix(fileName, ".pub") {
				keySet[name] = struct{}{}
			}
		}
	}
}

func buildComponentIndex(
	toolSet map[string]struct{},
	extTools map[string]bool,
	instSet map[string]struct{},
	cmdSet map[string]struct{},
	keySet map[string]struct{},
) *ComponentIndex {
	return &ComponentIndex{
		Tools:         sortedKeys(toolSet),
		ExternalTools: extTools,
		Installers:    sortedKeys(instSet),
		Commands:      sortedKeys(cmdSet),
		Keys:          sortedKeys(keySet),
	}
}

func fallbackComponentIndex() *ComponentIndex {
	return &ComponentIndex{
		Tools: []string{
			"env/sciectl",
			"git/git-commit",
			"maven/build-mvn-package",
			"sudo/sudoers-cli",
			"sys/vim-cli",
			"utils/scriptctl",
		},
		ExternalTools: map[string]bool{},
		Installers: []string{
			"docker/install-docker",
			"install-htop",
			"install-maven-3.9.15",
			"install-temurin-25-jdk",
			"install-temurin-27-jdk",
		},
		Commands: []string{
			"firewall-cmd-set-priority",
		},
		Keys: []string{
			"letsencrypt",
			"ymtech-internal",
		},
	}
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ListKnownKeys returns discovered SSH key IDs, falling back to defaults if unavailable.
func (s *Source) ListKnownKeys(ctx context.Context) []string {
	if root := s.OptionalLocalRepoRoot(); root != "" {
		keysDir := filepath.Join(root, "env", "keys")
		entries, err := os.ReadDir(keysDir)
		if err == nil {
			keys := make([]string, 0, len(entries))
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				if fileExists(filepath.Join(keysDir, e.Name(), e.Name()+".pub")) {
					keys = append(keys, e.Name())
				}
			}
			sort.Strings(keys)
			return keys
		}
	}
	idx, err := s.DiscoverComponents(ctx)
	if err == nil && len(idx.Keys) > 0 {
		return idx.Keys
	}
	return []string{"letsencrypt", "ymtech-internal"}
}
