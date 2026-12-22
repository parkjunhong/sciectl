package registry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parkjunhong/sciectl/src/internal/config"
)

// FetchOptions controls HTTP fetch behavior.
type FetchOptions struct {
	Timeout    time.Duration
	MaxRetries int
	NoCache    bool
}

// Source provides unified read access to the shellscripts registry (remote or local).
type Source struct {
	cfg        *config.RuntimeConfig
	httpClient *http.Client

	mu            sync.RWMutex
	localRepoRoot string
	localChecked  bool
	cacheToken    string
	lastErr       string

	compMu       sync.Mutex
	compCache    *ComponentIndex
	compCacheErr error
}

// NewSource creates a new registry Source with a shared Keep-Alive HTTP client.
func NewSource(cfg *config.RuntimeConfig) *Source {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   8 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &Source{
		cfg: cfg,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   30 * time.Second,
		},
	}
}

// Config returns the underlying runtime configuration.
func (s *Source) Config() *config.RuntimeConfig {
	return s.cfg
}

// HTTPClient returns the shared Keep-Alive HTTP client.
func (s *Source) HTTPClient() *http.Client {
	return s.httpClient
}

// LastError returns the most recent fetch error message.
func (s *Source) LastError() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastErr
}

func (s *Source) setLastError(msg string) {
	s.mu.Lock()
	s.lastErr = msg
	s.mu.Unlock()
}

// LocalRepoRoot resolves and caches the local repository root when SourceMode is local.
func (s *Source) LocalRepoRoot() (string, error) {
	if s.cfg.SourceMode != config.SourceLocal {
		return "", nil
	}
	s.mu.RLock()
	if s.localChecked {
		root := s.localRepoRoot
		s.mu.RUnlock()
		if root == "" {
			return "", fmt.Errorf("로컬 저장소를 찾을 수 없습니다")
		}
		return root, nil
	}
	s.mu.RUnlock()

	root, err := DetectLocalRepo(s.cfg.RepoDir)
	s.mu.Lock()
	s.localChecked = true
	if err == nil {
		s.localRepoRoot = root
	}
	s.mu.Unlock()
	return root, err
}

// OptionalLocalRepoRoot returns the detected local repo root if available without failing.
func (s *Source) OptionalLocalRepoRoot() string {
	if s.cfg.SourceMode != config.SourceLocal {
		return ""
	}
	root, err := s.LocalRepoRoot()
	if err != nil {
		return ""
	}
	return root
}

// ResetLocalCache clears cached local detection when source mode or repo dir changes.
func (s *Source) ResetLocalCache() {
	s.mu.Lock()
	s.localChecked = false
	s.localRepoRoot = ""
	s.mu.Unlock()
	s.ResetComponentCache()
}

// ResetComponentCache clears the in-memory component discovery cache so the next call re-fetches.
func (s *Source) ResetComponentCache() {
	s.compMu.Lock()
	s.compCache = nil
	s.compCacheErr = nil
	s.compMu.Unlock()
}

// ResetRemoteCacheToken clears the cached remote cache-busting token so the next refresh fetches fresh HEAD.
func (s *Source) ResetRemoteCacheToken() {
	s.mu.Lock()
	s.cacheToken = ""
	s.mu.Unlock()
}

// ResolveRemoteCacheToken retrieves the latest main commit SHA (12 chars) via git ls-remote
// or falls back to a Unix timestamp for cache busting.
func (s *Source) ResolveRemoteCacheToken(ctx context.Context) string {
	s.mu.RLock()
	if s.cacheToken != "" {
		tok := s.cacheToken
		s.mu.RUnlock()
		return tok
	}
	s.mu.RUnlock()

	token := ""
	if gitPath, err := exec.LookPath("git"); err == nil && gitPath != "" {
		gitURL := strings.SplitN(s.cfg.RepoWebBaseURL, "/blob/", 2)[0] + ".git"
		cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		cmd := exec.CommandContext(cmdCtx, gitPath, "ls-remote", gitURL, "refs/heads/main")
		out, runErr := cmd.Output()
		cancel()
		if runErr == nil {
			fields := strings.Fields(string(out))
			if len(fields) > 0 && len(fields[0]) >= 12 {
				token = fields[0][:12]
			}
		}
	}
	if token == "" {
		token = fmt.Sprintf("%d", time.Now().Unix())
	}

	s.mu.Lock()
	s.cacheToken = token
	s.mu.Unlock()
	return token
}

// CheckReachable verifies that the registry is accessible in the current mode.
func (s *Source) CheckReachable(ctx context.Context) bool {
	if s.cfg.SourceMode == config.SourceLocal {
		root, err := s.LocalRepoRoot()
		return err == nil && root != ""
	}

	checkURL := s.cfg.RepoBaseURL + "/" + catalogsIndexRelPath
	for attempt := 0; attempt < 4; attempt++ {
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, checkURL, nil)
		if err != nil {
			cancel()
			s.setLastError(err.Error())
			return false
		}
		req.Header.Set("User-Agent", s.UserAgent())
		req.Header.Set("Cache-Control", "no-cache")
		req.Header.Set("Pragma", "no-cache")

		resp, err := s.httpClient.Do(req)
		cancel()
		if err == nil {
			status := resp.StatusCode
			if closeErr := resp.Body.Close(); closeErr != nil {
				s.setLastError(closeErr.Error())
			}
			if status >= 200 && status < 300 {
				s.setLastError("")
				return true
			}
			s.setLastError(fmt.Sprintf("HTTP %d", status))
		} else {
			s.setLastError(formatNetErr(err))
		}
		if attempt < 3 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
	return false
}

// FetchBytes retrieves a resource by repository relative path or full URL.
func (s *Source) FetchBytes(ctx context.Context, relOrURL string) ([]byte, error) {
	return s.FetchBytesWithOptions(ctx, relOrURL, FetchOptions{
		Timeout:    8 * time.Second,
		MaxRetries: 3,
		NoCache:    true,
	})
}

// FetchBytesWithOptions retrieves bytes with custom timeout and retry settings.
func (s *Source) FetchBytesWithOptions(ctx context.Context, relOrURL string, opts FetchOptions) ([]byte, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 8 * time.Second
	}
	if opts.MaxRetries < 0 {
		opts.MaxRetries = 0
	}

	var targetURL string
	if strings.HasPrefix(relOrURL, "https://") || strings.HasPrefix(relOrURL, "http://") {
		targetURL = relOrURL
	} else {
		if s.cfg.SourceMode == config.SourceLocal {
			root, err := s.LocalRepoRoot()
			if err != nil {
				s.setLastError(err.Error())
				return nil, err
			}
			localPath := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(relOrURL, "/")))
			data, readErr := os.ReadFile(localPath)
			if readErr != nil {
				if errors.Is(readErr, os.ErrNotExist) {
					s.setLastError("Local Not Found")
					return nil, fmt.Errorf("Local Not Found: %s", relOrURL)
				}
				s.setLastError(readErr.Error())
				return nil, readErr
			}
			s.setLastError("")
			return data, nil
		}
		targetURL = s.cfg.RepoBaseURL + "/" + strings.TrimPrefix(relOrURL, "/")
	}

	fetchURL := targetURL
	if opts.NoCache {
		s.mu.RLock()
		tok := s.cacheToken
		s.mu.RUnlock()
		if tok == "" {
			tok = fmt.Sprintf("%d", time.Now().Unix())
		}
		sep := "?"
		if strings.Contains(fetchURL, "?") {
			sep = "&"
		}
		fetchURL = fetchURL + sep + "v=" + tok
	}

	var lastErr error
	for attempt := 0; attempt <= opts.MaxRetries; attempt++ {
		reqCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fetchURL, nil)
		if err != nil {
			cancel()
			s.setLastError(err.Error())
			return nil, err
		}
		req.Header.Set("User-Agent", s.UserAgent())
		if opts.NoCache {
			req.Header.Set("Cache-Control", "no-cache")
			req.Header.Set("Pragma", "no-cache")
		}

		resp, err := s.httpClient.Do(req)
		if err != nil {
			cancel()
			lastErr = fmt.Errorf("%s", formatNetErr(err))
		} else {
			body, readErr := io.ReadAll(resp.Body)
			closeErr := resp.Body.Close()
			cancel()
			if readErr != nil {
				lastErr = readErr
			} else if closeErr != nil {
				lastErr = closeErr
			} else if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				if len(body) > 0 {
					s.setLastError("")
					return body, nil
				}
				lastErr = errors.New("Empty Response")
			} else {
				lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
				if resp.StatusCode == http.StatusNotFound && opts.MaxRetries == 0 {
					break
				}
			}
		}

		if attempt < opts.MaxRetries {
			select {
			case <-ctx.Done():
				s.setLastError("Interrupted")
				return nil, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
	}

	if lastErr == nil {
		lastErr = errors.New("Fetch Error")
	}
	s.setLastError(lastErr.Error())
	return nil, lastErr
}

// UserAgent returns the HTTP User-Agent string for sciectl.
func (s *Source) UserAgent() string {
	ver := s.cfg.Version
	if ver == "" {
		ver = "dev"
	}
	return "sciectl/" + ver
}

// ResolveToolPath converts <category>/<name> to <category>/<name>/<name>.
func ResolveToolPath(item string) string {
	if strings.HasPrefix(item, "https://") || strings.HasPrefix(item, "http://") {
		return item
	}
	if strings.Count(item, "/") == 1 {
		parts := strings.SplitN(item, "/", 2)
		return item + "/" + parts[1]
	}
	return item
}

// ResolveInstallerPath converts a logical installer identifier to a repo relative path.
func (s *Source) ResolveInstallerPath(item string) string {
	if strings.HasPrefix(item, "https://") || strings.HasPrefix(item, "http://") {
		return item
	}
	if strings.Contains(item, "/") {
		return ResolveToolPath(item)
	}
	base := strings.TrimSuffix(item, ".sh")
	if root := s.OptionalLocalRepoRoot(); root != "" {
		if fileExists(filepath.Join(root, "env", "installers", base, base)) {
			return path.Join("env/installers", base, base)
		}
		prefixed := "install-" + base
		if fileExists(filepath.Join(root, "env", "installers", prefixed, prefixed)) {
			return path.Join("env/installers", prefixed, prefixed)
		}
		legacy := strings.TrimPrefix(base, "install-")
		if fileExists(filepath.Join(root, "env", "installers", "install-"+legacy+".sh")) {
			return path.Join("env/installers", "install-"+legacy+".sh")
		}
	}
	if strings.HasPrefix(base, "install-") {
		return path.Join("env/installers", base, base)
	}
	return path.Join("env/installers", "install-"+base, "install-"+base)
}

// ResolveCommandPath converts a logical post-install command identifier to a repo relative path.
func (s *Source) ResolveCommandPath(item string) string {
	if strings.HasPrefix(item, "https://") || strings.HasPrefix(item, "http://") {
		return item
	}
	if strings.Contains(item, "/") {
		return ResolveToolPath(item)
	}
	base := strings.TrimSuffix(item, ".sh")
	if root := s.OptionalLocalRepoRoot(); root != "" {
		if fileExists(filepath.Join(root, "env", "commands", base, base)) {
			return path.Join("env/commands", base, base)
		}
		if fileExists(filepath.Join(root, "env", "commands", base+".sh")) {
			return path.Join("env/commands", base+".sh")
		}
	}
	return path.Join("env/commands", base, base)
}

// ResolveSSHKeyContent resolves a logical SSH key name or raw public key line.
func (s *Source) ResolveSSHKeyContent(ctx context.Context, item string) (string, error) {
	trimmed := strings.TrimSpace(item)
	if strings.HasPrefix(trimmed, "ssh-") || strings.HasPrefix(trimmed, "ecdsa-") {
		return trimmed, nil
	}
	base := strings.TrimSuffix(trimmed, ".pub")
	candidates := []string{
		path.Join("env/keys", base, base+".pub"),
		path.Join("env/keys", base+".pub"),
	}
	var lastErr error
	for _, rel := range candidates {
		data, err := s.FetchBytes(ctx, rel)
		if err != nil {
			lastErr = err
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			sLine := strings.TrimSpace(line)
			if sLine != "" && !strings.HasPrefix(sLine, "#") {
				return sLine, nil
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("SSH key not found: %s", item)
	}
	return "", lastErr
}

// ResolveComponentReadmeRel resolves the README.md relative path for a component.
func (s *Source) ResolveComponentReadmeRel(ctx context.Context, compType, item string) string {
	switch compType {
	case "tool":
		canon := s.ResolveToolCanonicalID(ctx, item)
		return path.Join(canon, "README.md")
	case "installer":
		return path.Join(path.Dir(s.ResolveInstallerPath(item)), "README.md")
	case "command":
		return path.Join(path.Dir(s.ResolveCommandPath(item)), "README.md")
	case "ssh-key":
		base := strings.TrimSuffix(item, ".pub")
		return path.Join("env/keys", base, "README.md")
	default:
		return ""
	}
}

// ExtractReadmeSummary extracts the first body paragraph from a component README.md.
func (s *Source) ExtractReadmeSummary(ctx context.Context, readmeRel string) string {
	data, err := s.FetchBytes(ctx, readmeRel)
	if err != nil {
		return "설명이 제공되지 않습니다."
	}
	inBody := false
	parts := make([]string, 0, 4)
	for _, rawLine := range strings.Split(string(data), "\n") {
		rawLine = strings.TrimRight(rawLine, "\r")
		if strings.HasPrefix(rawLine, "#") {
			continue
		}
		if strings.TrimSpace(rawLine) == "" {
			if inBody {
				break
			}
			continue
		}
		if strings.HasPrefix(rawLine, "---") {
			break
		}
		inBody = true
		parts = append(parts, rawLine)
	}
	if len(parts) == 0 {
		return "설명이 제공되지 않습니다."
	}
	return strings.Join(parts, " ")
}

// ResolveToolCanonicalID expands a bare tool name (e.g. "sciectl") to "<cat>/<name>".
func (s *Source) ResolveToolCanonicalID(ctx context.Context, item string) string {
	if strings.Contains(item, "/") {
		return item
	}
	if item == "sciectl" {
		return "env/sciectl"
	}
	if root := s.OptionalLocalRepoRoot(); root != "" {
		entries, err := os.ReadDir(root)
		if err == nil {
			for _, e := range entries {
				if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
					continue
				}
				cand := filepath.Join(root, e.Name(), item)
				if info, statErr := os.Stat(cand); statErr == nil && info.IsDir() {
					return e.Name() + "/" + item
				}
			}
		}
	}
	comp, _ := s.DiscoverComponents(ctx)
	if comp != nil {
		for _, tid := range comp.Tools {
			if path.Base(tid) == item {
				return tid
			}
		}
	}
	return item
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func formatNetErr(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded"):
		return "Timeout"
	case strings.Contains(msg, "no such host") || strings.Contains(msg, "nodename"):
		return "DNS Error"
	case strings.Contains(msg, "tls") || strings.Contains(msg, "x509"):
		return "SSL Error"
	default:
		return "Connect Error"
	}
}
