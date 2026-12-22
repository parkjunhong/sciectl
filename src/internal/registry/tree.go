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
	"strconv"
	"strings"
	"time"

	"github.com/parkjunhong/sciectl/src/internal/config"
)

const (
	ComponentSourceLocal           = "local"
	ComponentSourceGitHubAPI       = "github-api"
	ComponentSourceCacheJSON       = "cache-json"
	ComponentSourceCacheCanonical  = "cache-canonical"
	ComponentSourceCatalogUnion    = "catalog-union"
	ComponentSourceBuiltinFallback = "builtin-fallback"

	componentCacheFileName = "components_index.json"
)

// ComponentIndex holds discovered Canonical components in the shellscripts registry.
type ComponentIndex struct {
	Tools         []string
	ExternalTools map[string]bool
	Installers    []string
	Commands      []string
	Keys          []string
	Source        string
	FromFallback  bool
}

// Total returns the combined count of tools, installers, commands, and SSH keys.
func (idx *ComponentIndex) Total() int {
	if idx == nil {
		return 0
	}
	return len(idx.Tools) + len(idx.Installers) + len(idx.Commands) + len(idx.Keys)
}

// SourceLabel returns a human-readable Korean label for the component index origin.
func (idx *ComponentIndex) SourceLabel() string {
	if idx == nil {
		return "알 수 없음"
	}
	switch idx.Source {
	case ComponentSourceLocal:
		return "로컬 저장소"
	case ComponentSourceGitHubAPI:
		return "GitHub Tree API"
	case ComponentSourceCacheJSON:
		return "로컬 캐시(components_index.json)"
	case ComponentSourceCacheCanonical:
		return "자동완성 캐시(canonical_*.txt)"
	case ComponentSourceCatalogUnion:
		return "카탈로그 합집합(*.catalog)"
	case ComponentSourceBuiltinFallback:
		return "내장 기본 목록"
	default:
		if idx.Source != "" {
			return idx.Source
		}
		return "알 수 없음"
	}
}

type cachedComponentIndex struct {
	ETag          string          `json:"etag,omitempty"`
	TreeAPIURL    string          `json:"tree_api_url,omitempty"`
	UpdatedAt     string          `json:"updated_at,omitempty"`
	Tools         []string        `json:"tools"`
	ExternalTools map[string]bool `json:"external_tools,omitempty"`
	Installers    []string        `json:"installers"`
	Commands      []string        `json:"commands"`
	Keys          []string        `json:"keys"`
}

type gitTreeResponse struct {
	Tree []struct {
		Path string `json:"path"`
		Type string `json:"type"`
	} `json:"tree"`
}

// DiscoverComponents scans either the local repository filesystem or the GitHub Git Trees API.
// In remote mode, results are cached in memory per session to avoid duplicate API calls, and
// failures fall back through: components_index.json -> canonical_*.txt -> *.catalog union -> builtin defaults.
func (s *Source) DiscoverComponents(ctx context.Context) (*ComponentIndex, error) {
	if s.cfg.SourceMode == config.SourceLocal {
		root, err := s.LocalRepoRoot()
		if err != nil {
			return nil, err
		}
		return discoverLocalComponents(root)
	}

	s.compMu.Lock()
	defer s.compMu.Unlock()
	if s.compCache != nil {
		return s.compCache, s.compCacheErr
	}
	idx, err := s.discoverRemoteComponents(ctx)
	if idx != nil {
		s.compCache = idx
		s.compCacheErr = err
	}
	return idx, err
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

	idx := buildComponentIndex(toolSet, extTools, instSet, cmdSet, keySet)
	idx.Source = ComponentSourceLocal
	return idx, nil
}

func (s *Source) componentCacheDir() string {
	if s.cfg == nil || strings.TrimSpace(s.cfg.XDGCacheHome) == "" {
		return ""
	}
	return s.cfg.CompletionCacheDir()
}

func (s *Source) discoverRemoteComponents(ctx context.Context) (*ComponentIndex, error) {
	cacheDir := s.componentCacheDir()
	cachePath := ""
	var cached *cachedComponentIndex
	if cacheDir != "" {
		cachePath = filepath.Join(cacheDir, componentCacheFileName)
		cached = loadComponentIndexJSON(cachePath, s.cfg.RepoTreeAPIURL)
	}

	etag := ""
	if cached != nil && cached.ETag != "" && cached.total() > 0 {
		etag = cached.ETag
	}

	parsedIdx, newETag, notModified, apiErr := s.fetchGitTree(ctx, etag)
	if notModified && cached != nil && cached.total() > 0 {
		idx := cached.toComponentIndex(ComponentSourceGitHubAPI, false)
		return idx, nil
	}
	if apiErr == nil && parsedIdx != nil && parsedIdx.Total() > 0 {
		parsedIdx.Source = ComponentSourceGitHubAPI
		parsedIdx.FromFallback = false
		if cachePath != "" {
			saveComponentIndexJSON(cachePath, s.cfg.RepoTreeAPIURL, newETag, parsedIdx)
		}
		return parsedIdx, nil
	}
	if apiErr == nil {
		apiErr = fmt.Errorf("GitHub Tree API 빈 응답")
	}

	// Fallback 1: Disk JSON cache (preserves ExternalTools)
	if cached != nil && cached.total() > 0 {
		return cached.toComponentIndex(ComponentSourceCacheJSON, true), apiErr
	}

	// Fallback 2: Legacy Bash completion cache (canonical_*.txt)
	if cacheDir != "" {
		if canonIdx := loadCanonicalCacheFiles(cacheDir); canonIdx != nil && canonIdx.Total() > 0 {
			canonIdx.Source = ComponentSourceCacheCanonical
			canonIdx.FromFallback = true
			return canonIdx, apiErr
		}
	}

	// Fallback 3: Union of raw.githubusercontent.com env/catalogs/*.catalog (no REST API rate limit)
	if ctx.Err() == nil {
		if catIdx := s.discoverFromCatalogs(ctx); catIdx != nil && catIdx.Total() > 0 {
			catIdx.Source = ComponentSourceCatalogUnion
			catIdx.FromFallback = true
			return catIdx, apiErr
		}
	}

	// Fallback 4: Hardcoded minimal list
	fb := fallbackComponentIndex()
	fb.Source = ComponentSourceBuiltinFallback
	fb.FromFallback = true
	return fb, apiErr
}

func (s *Source) fetchGitTree(ctx context.Context, etag string) (idx *ComponentIndex, newETag string, notModified bool, err error) {
	const maxAttempts = 3
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		req, reqErr := http.NewRequestWithContext(reqCtx, http.MethodGet, s.cfg.RepoTreeAPIURL, nil)
		if reqErr != nil {
			cancel()
			return nil, "", false, reqErr
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", s.UserAgent())
		if s.cfg.GitHubToken != "" {
			req.Header.Set("Authorization", "Bearer "+s.cfg.GitHubToken)
		}
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}

		resp, doErr := s.httpClient.Do(req)
		if doErr != nil {
			cancel()
			lastErr = fmt.Errorf("GitHub Tree API %s", formatNetErr(doErr))
			if ctx.Err() != nil {
				return nil, "", false, ctx.Err()
			}
			if attempt < maxAttempts-1 {
				if waitErr := sleepWithContext(ctx, 300*time.Millisecond); waitErr != nil {
					return nil, "", false, waitErr
				}
				continue
			}
			return nil, "", false, lastErr
		}

		body, readErr := io.ReadAll(resp.Body)
		closeErr := resp.Body.Close()
		cancel()

		if resp.StatusCode == http.StatusNotModified {
			return nil, resp.Header.Get("ETag"), true, nil
		}
		if readErr != nil {
			lastErr = fmt.Errorf("GitHub Tree API 응답 읽기 실패: %w", readErr)
		} else if closeErr != nil {
			lastErr = fmt.Errorf("GitHub Tree API 연결 종료 실패: %w", closeErr)
		} else if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			return nil, "", false, formatGitHubRateLimitErr(resp, body)
		} else if resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("GitHub Tree API HTTP %d", resp.StatusCode)
		} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, "", false, fmt.Errorf("GitHub Tree API HTTP %d", resp.StatusCode)
		} else {
			var parsed gitTreeResponse
			if unmarshalErr := json.Unmarshal(body, &parsed); unmarshalErr != nil {
				return nil, "", false, fmt.Errorf("GitHub Tree API JSON 파싱 실패: %w", unmarshalErr)
			}
			toolSet := make(map[string]struct{})
			extTools := make(map[string]bool)
			instSet := make(map[string]struct{})
			cmdSet := make(map[string]struct{})
			keySet := make(map[string]struct{})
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
			return buildComponentIndex(toolSet, extTools, instSet, cmdSet, keySet), resp.Header.Get("ETag"), false, nil
		}

		if attempt < maxAttempts-1 {
			if waitErr := sleepWithContext(ctx, 300*time.Millisecond); waitErr != nil {
				return nil, "", false, waitErr
			}
		}
	}

	return nil, "", false, lastErr
}

func formatGitHubRateLimitErr(resp *http.Response, body []byte) error {
	rem := strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining"))
	resetRaw := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset"))
	isRateLimit := resp.StatusCode == http.StatusTooManyRequests ||
		rem == "0" ||
		strings.Contains(strings.ToLower(string(body)), "rate limit")

	if !isRateLimit {
		return fmt.Errorf("GitHub Tree API HTTP %d", resp.StatusCode)
	}
	if resetRaw != "" {
		if epoch, parseErr := strconv.ParseInt(resetRaw, 10, 64); parseErr == nil && epoch > 0 {
			resetAt := time.Unix(epoch, 0).Local().Format("15:04")
			return fmt.Errorf("GitHub API Rate Limit 초과 (HTTP %d, 재설정 ~%s · GITHUB_TOKEN/GH_TOKEN 설정 권장)", resp.StatusCode, resetAt)
		}
	}
	return fmt.Errorf("GitHub API Rate Limit 초과 (HTTP %d · GITHUB_TOKEN/GH_TOKEN 설정 권장)", resp.StatusCode)
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *cachedComponentIndex) total() int {
	if c == nil {
		return 0
	}
	return len(c.Tools) + len(c.Installers) + len(c.Commands) + len(c.Keys)
}

func (c *cachedComponentIndex) toComponentIndex(source string, fromFallback bool) *ComponentIndex {
	ext := make(map[string]bool, len(c.ExternalTools))
	for k, v := range c.ExternalTools {
		if v {
			ext[k] = true
		}
	}
	tools := append([]string(nil), c.Tools...)
	insts := append([]string(nil), c.Installers...)
	cmds := append([]string(nil), c.Commands...)
	keys := append([]string(nil), c.Keys...)
	sort.Strings(tools)
	sort.Strings(insts)
	sort.Strings(cmds)
	sort.Strings(keys)
	return &ComponentIndex{
		Tools:         tools,
		ExternalTools: ext,
		Installers:    insts,
		Commands:      cmds,
		Keys:          keys,
		Source:        source,
		FromFallback:  fromFallback,
	}
}

func loadComponentIndexJSON(cachePath, treeAPIURL string) *cachedComponentIndex {
	data, err := os.ReadFile(cachePath)
	if err != nil || len(data) == 0 {
		return nil
	}
	var cached cachedComponentIndex
	if err := json.Unmarshal(data, &cached); err != nil {
		return nil
	}
	if cached.TreeAPIURL != "" && treeAPIURL != "" && cached.TreeAPIURL != treeAPIURL {
		return nil
	}
	if cached.total() == 0 {
		return nil
	}
	return &cached
}

func saveComponentIndexJSON(cachePath, treeAPIURL, etag string, idx *ComponentIndex) {
	if cachePath == "" || idx == nil || idx.Total() == 0 {
		return
	}
	ext := make(map[string]bool, len(idx.ExternalTools))
	for k, v := range idx.ExternalTools {
		if v {
			ext[k] = true
		}
	}
	payload := cachedComponentIndex{
		ETag:          strings.TrimSpace(etag),
		TreeAPIURL:    strings.TrimSpace(treeAPIURL),
		UpdatedAt:     time.Now().Format(time.RFC3339),
		Tools:         idx.Tools,
		ExternalTools: ext,
		Installers:    idx.Installers,
		Commands:      idx.Commands,
		Keys:          idx.Keys,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(cachePath), ".compcache.*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	_, wErr := tmp.Write(raw)
	cErr := tmp.Close()
	if wErr != nil || cErr != nil {
		if rErr := os.Remove(tmpPath); rErr != nil {
			return
		}
		return
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		if rErr := os.Remove(tmpPath); rErr != nil {
			return
		}
		return
	}
	if err := os.Rename(tmpPath, cachePath); err != nil {
		if rErr := os.Remove(tmpPath); rErr != nil {
			return
		}
	}
}

func loadCanonicalCacheFiles(cacheDir string) *ComponentIndex {
	readList := func(name string) []string {
		data, err := os.ReadFile(filepath.Join(cacheDir, name))
		if err != nil || len(data) == 0 {
			return nil
		}
		seen := make(map[string]struct{})
		for _, tok := range strings.Fields(string(data)) {
			if tok != "" {
				seen[tok] = struct{}{}
			}
		}
		return sortedKeys(seen)
	}
	tools := readList("canonical_tools.txt")
	insts := readList("canonical_installers.txt")
	cmds := readList("canonical_commands.txt")
	keys := readList("canonical_keys.txt")
	if len(tools)+len(insts)+len(cmds)+len(keys) == 0 {
		return nil
	}
	return &ComponentIndex{
		Tools:         tools,
		ExternalTools: map[string]bool{},
		Installers:    insts,
		Commands:      cmds,
		Keys:          keys,
	}
}

// discoverFromCatalogs builds a best-effort ComponentIndex from raw env/catalogs/*.catalog files.
// Kept inside internal/registry to avoid an import cycle with internal/catalog.
func (s *Source) discoverFromCatalogs(ctx context.Context) *ComponentIndex {
	opts := FetchOptions{
		Timeout:    6 * time.Second,
		MaxRetries: 1,
		NoCache:    true,
	}
	iniData, err := s.FetchBytesWithOptions(ctx, catalogsIndexRelPath, opts)
	if err != nil || len(iniData) == 0 {
		return nil
	}
	files := parseCatalogFileNames(string(iniData))
	if len(files) == 0 {
		return nil
	}

	toolSet := make(map[string]struct{})
	instSet := make(map[string]struct{})
	cmdSet := make(map[string]struct{})
	keySet := make(map[string]struct{})
	okFiles := 0

	for _, cf := range files {
		if ctx.Err() != nil {
			break
		}
		data, fetchErr := s.FetchBytesWithOptions(ctx, "env/catalogs/"+cf, opts)
		if fetchErr != nil || len(data) == 0 {
			continue
		}
		okFiles++
		parseCatalogComponents(string(data), toolSet, instSet, cmdSet, keySet)
	}
	if okFiles == 0 {
		return nil
	}
	toolSet["env/sciectl"] = struct{}{}
	return buildComponentIndex(toolSet, map[string]bool{}, instSet, cmdSet, keySet)
}

func parseCatalogFileNames(iniText string) []string {
	type entry struct {
		id   string
		file string
	}
	order := make([]string, 0, 16)
	items := make(map[string]*entry, 16)
	curSec := ""
	for _, rawLine := range strings.Split(iniText, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			curSec = strings.TrimSpace(line[1 : len(line)-1])
			if curSec == "" {
				continue
			}
			if _, exists := items[curSec]; !exists {
				order = append(order, curSec)
				items[curSec] = &entry{id: curSec}
			}
			continue
		}
		if curSec == "" {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		if key == "catalog_file" || key == "catalog_url" {
			items[curSec].file = val
		}
	}
	seen := make(map[string]struct{}, len(order))
	out := make([]string, 0, len(order))
	for _, id := range order {
		cf := strings.TrimSpace(items[id].file)
		if cf == "" {
			cf = id + ".catalog"
		}
		if _, dup := seen[cf]; dup {
			continue
		}
		seen[cf] = struct{}{}
		out = append(out, cf)
	}
	return out
}

func parseCatalogComponents(
	text string,
	toolSet, instSet, cmdSet, keySet map[string]struct{},
) {
	accumulated := ""
	for _, rawLine := range strings.Split(text, "\n") {
		stripped := strings.TrimSpace(rawLine)
		if stripped == "" || strings.HasPrefix(stripped, "#") {
			continue
		}
		if strings.HasSuffix(stripped, "\\") {
			accumulated += strings.TrimSuffix(stripped, "\\") + " "
			continue
		}
		fullLine := accumulated + stripped
		accumulated = ""

		eq := strings.IndexByte(fullLine, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(fullLine[:eq])
		val := strings.TrimSpace(fullLine[eq+1:])
		if val == "" {
			continue
		}
		var target map[string]struct{}
		switch key {
		case "TOOLS":
			target = toolSet
		case "INSTALLERS":
			target = instSet
		case "COMMANDS", "COMMADNS":
			target = cmdSet
		case "SSH_KEYS":
			target = keySet
		default:
			continue
		}
		for _, part := range strings.Split(val, ",") {
			item := strings.TrimSpace(part)
			if item != "" {
				target[item] = struct{}{}
			}
		}
	}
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
	idx, _ := s.DiscoverComponents(ctx)
	if idx != nil && len(idx.Keys) > 0 {
		return idx.Keys
	}
	return []string{"letsencrypt", "ymtech-internal"}
}
