package release

import (
	"context"
	"os/exec"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
)

const defaultVersionRegex = `v?([0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?)`

// Spec represents an external GitHub Release tool manifest (<tool>.release).
type Spec struct {
	ToolID            string
	ToolName          string
	Title             string
	Description       string
	Homepage          string
	DocsURL           string
	Depends           []string
	Provider          string
	Repo              string
	ReleaseTag        string
	IncludePrerelease bool
	AssetFormat       string // "archive" | "raw"
	ArchiveType       string // "tar.gz"
	AssetPattern      string
	ChecksumAsset     string
	ChecksumAlgo      string
	BinaryPath        string
	CompletionPath    string
	ManDir            string
	PostInstallPath   string
	BinaryAsset       string
	CompletionAsset   string
	ManAssets         []string
	PostInstallAsset  string
	VersionCmd        string
	VersionRegex      string
	PurgeArgs         string
	PurgeSummary      string
}

// Client manages release spec caching, tag resolution, and downloads.
type Client struct {
	src *registry.Source

	mu        sync.RWMutex
	specCache map[string]*Spec
	tagCache  map[string]tagCacheEntry
}

type tagCacheEntry struct {
	tag string
	err string
}

// NewClient constructs a release Client backed by src.
func NewClient(src *registry.Source) *Client {
	return &Client{
		src:       src,
		specCache: make(map[string]*Spec),
		tagCache:  make(map[string]tagCacheEntry),
	}
}

// ClearCache invalidates cached release specifications and resolved latest tags.
func (c *Client) ClearCache() {
	c.mu.Lock()
	c.specCache = make(map[string]*Spec)
	c.tagCache = make(map[string]tagCacheEntry)
	c.mu.Unlock()
}

// ParseSpec parses a <tool>.release KEY=VALUE manifest string.
func ParseSpec(text, defaultToolName, toolID, githubWebBaseURL string) *Spec {
	kv := make(map[string]string)
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		k := strings.ToUpper(strings.TrimSpace(line[:eq]))
		v := strings.TrimSpace(line[eq+1:])
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		kv[k] = v
	}

	tName := kv["TOOL_NAME"]
	if tName == "" {
		tName = defaultToolName
	}
	if tName == "" && toolID != "" {
		tName = path.Base(toolID)
	}

	splitCSV := func(raw string) []string {
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		out := make([]string, 0)
		for _, p := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(p); s != "" {
				out = append(out, s)
			}
		}
		return out
	}

	repo := strings.Trim(strings.TrimSpace(kv["REPO"]), "/")
	if githubWebBaseURL == "" {
		githubWebBaseURL = "https://github.com"
	}
	githubWebBaseURL = strings.TrimRight(githubWebBaseURL, "/")

	homepage := kv["HOMEPAGE"]
	if homepage == "" && repo != "" {
		homepage = githubWebBaseURL + "/" + repo
	}
	docsURL := kv["DOCS_URL"]
	if docsURL == "" && homepage != "" {
		docsURL = homepage + "#readme"
	}

	getOrDefault := func(key, def string) string {
		if val, ok := kv[key]; ok {
			return val
		}
		return def
	}
	nonEmptyOrDefault := func(key, def string) string {
		if val := strings.TrimSpace(kv[key]); val != "" {
			return val
		}
		return def
	}

	incPre := strings.ToLower(strings.TrimSpace(kv["INCLUDE_PRERELEASE"]))
	resolvedID := toolID
	if resolvedID == "" {
		resolvedID = tName
	}

	return &Spec{
		ToolID:            resolvedID,
		ToolName:          tName,
		Title:             kv["TITLE"],
		Description:       kv["DESCRIPTION"],
		Homepage:          homepage,
		DocsURL:           docsURL,
		Depends:           splitCSV(kv["DEPENDS"]),
		Provider:          strings.ToLower(nonEmptyOrDefault("PROVIDER", "github-release")),
		Repo:              repo,
		ReleaseTag:        nonEmptyOrDefault("RELEASE_TAG", "latest"),
		IncludePrerelease: incPre == "true" || incPre == "1" || incPre == "yes",
		AssetFormat:       strings.ToLower(nonEmptyOrDefault("ASSET_FORMAT", "archive")),
		ArchiveType:       strings.ToLower(nonEmptyOrDefault("ARCHIVE_TYPE", "tar.gz")),
		AssetPattern:      nonEmptyOrDefault("ASSET_PATTERN", "{tool}-{os}-{arch}.tar.gz"),
		ChecksumAsset:     getOrDefault("CHECKSUM_ASSET", "SHA256SUMS"),
		ChecksumAlgo:      strings.ToLower(nonEmptyOrDefault("CHECKSUM_ALGO", "sha256")),
		BinaryPath:        nonEmptyOrDefault("BINARY_PATH", tName),
		CompletionPath:    getOrDefault("COMPLETION_PATH", tName+".completion"),
		ManDir:            getOrDefault("MAN_DIR", "man"),
		PostInstallPath:   getOrDefault("POST_INSTALL_PATH", tName+".post-install"),
		BinaryAsset:       getOrDefault("BINARY_ASSET", tName+"-{os}-{arch}"),
		CompletionAsset:   getOrDefault("COMPLETION_ASSET", tName+".completion"),
		ManAssets:         splitCSV(kv["MAN_ASSETS"]),
		PostInstallAsset:  getOrDefault("POST_INSTALL_ASSET", tName+".post-install"),
		VersionCmd:        getOrDefault("VERSION_CMD", "{bin} --version"),
		VersionRegex:      nonEmptyOrDefault("VERSION_REGEX", defaultVersionRegex),
		PurgeArgs:         strings.TrimSpace(kv["PURGE_ARGS"]),
		PurgeSummary:      strings.TrimSpace(kv["PURGE_SUMMARY"]),
	}
}

// FetchSpec fetches and caches a <tool>.release manifest for a tool identifier or path.
func (c *Client) FetchSpec(ctx context.Context, rawIDOrRef string) (*Spec, bool) {
	if rawIDOrRef == "" || strings.HasPrefix(rawIDOrRef, "http://") || strings.HasPrefix(rawIDOrRef, "https://") {
		return nil, false
	}
	resolvedRef := registry.ResolveToolPath(rawIDOrRef)
	var relPath, toolName, toolID string
	if strings.HasSuffix(resolvedRef, ".release") {
		relPath = resolvedRef
		toolName = strings.TrimSuffix(path.Base(resolvedRef), ".release")
		toolID = path.Dir(resolvedRef)
	} else {
		relPath = resolvedRef + ".release"
		toolName = path.Base(resolvedRef)
		if strings.Count(rawIDOrRef, "/") == 1 {
			toolID = rawIDOrRef
		} else {
			toolID = path.Dir(resolvedRef)
		}
	}

	c.mu.RLock()
	if cached, ok := c.specCache[relPath]; ok {
		c.mu.RUnlock()
		return cached, cached != nil
	}
	c.mu.RUnlock()

	data, err := c.src.FetchBytesWithOptions(ctx, relPath, registry.FetchOptions{
		Timeout:    8 * time.Second,
		MaxRetries: 1,
		NoCache:    true,
	})
	var spec *Spec
	if err == nil && len(data) > 0 {
		spec = ParseSpec(string(data), toolName, toolID, c.src.Config().GitHubWebBaseURL)
	}

	c.mu.Lock()
	c.specCache[relPath] = spec
	c.mu.Unlock()
	return spec, spec != nil
}

// RenderTemplate substitutes {tool}, {os}, {arch}, {tag}, {version} placeholders.
func RenderTemplate(pattern string, spec *Spec, osName, archName, tag string) string {
	ver := manifest.NormalizeVersion(tag)
	r := strings.NewReplacer(
		"{tool}", spec.ToolName,
		"{os}", osName,
		"{arch}", archName,
		"{tag}", tag,
		"{version}", ver,
	)
	return r.Replace(pattern)
}

// ExtractBinaryVersion runs VERSION_CMD against binPath and extracts the version via VERSION_REGEX.
func ExtractBinaryVersion(ctx context.Context, binPath string, spec *Spec) string {
	if spec == nil || strings.TrimSpace(spec.VersionCmd) == "" {
		return ""
	}
	fields := strings.Fields(spec.VersionCmd)
	if len(fields) == 0 {
		return ""
	}
	args := make([]string, len(fields))
	for i, tok := range fields {
		args[i] = strings.ReplaceAll(tok, "{bin}", binPath)
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, args[0], args[1:]...)
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return ""
	}
	re, reErr := regexp.Compile(spec.VersionRegex)
	if reErr != nil {
		return ""
	}
	m := re.FindStringSubmatch(string(out))
	if len(m) >= 2 {
		return m[1]
	}
	if len(m) == 1 {
		return m[0]
	}
	return ""
}
