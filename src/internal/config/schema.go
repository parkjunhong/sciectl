package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	DefaultRepoBaseURL     = "https://raw.githubusercontent.com/parkjunhong/shellscripts/refs/heads/main"
	DefaultRepoWebBaseURL  = "https://github.com/parkjunhong/shellscripts/blob/main"
	DefaultGitHubWebURL    = "https://github.com"
	DefaultGitHubAPIURL    = "https://api.github.com"
	DefaultRepoTreeAPIURL  = "https://api.github.com/repos/parkjunhong/shellscripts/git/trees/main?recursive=1"
	DefaultSelfRepo        = "parkjunhong/sciectl"
	DefaultDownloadStreams = 4
	DefaultParallelMinSize = 1048576
	AuthorEmail            = "parkjunhong77@gmail.com"
	DefaultSplitRatio      = 0.52
	MinSplitRatio          = 0.25
	MaxSplitRatio          = 0.75
)

// SourceMode represents where registry resources are loaded from.
type SourceMode string

const (
	SourceRemote SourceMode = "remote"
	SourceLocal  SourceMode = "local"
)

// Settings represents persisted user TUI/CLI preferences stored in settings.json.
type Settings struct {
	DefaultScope    string  `json:"default_scope"`
	DefaultTab      string  `json:"default_tab"`
	DefaultOrderBy  string  `json:"default_orderby"`
	AutoUpdate      bool    `json:"auto_update"`
	DownloadStreams int     `json:"download_streams"`
	SplitRatio      float64 `json:"split_ratio"`
	LastRepoDir     string  `json:"last_repo_dir,omitempty"`
}

// RuntimeConfig holds resolved environment variables and execution context.
type RuntimeConfig struct {
	BinaryName       string
	Version          string
	BuildDate        string
	Commit           string
	Hostname         string
	SourceMode       SourceMode
	RepoDir          string
	RepoBaseURL      string
	RepoWebBaseURL   string
	GitHubWebBaseURL string
	GitHubAPIBaseURL string
	RepoTreeAPIURL   string
	SelfRepo         string
	TargetOS         string
	TargetArch       string
	HomeDir          string
	BashEnvFile      string
	XDGStateHome     string
	GlobalStateDir   string // Optional override for /var/lib/sciectl (primarily for isolated tests)
	XDGCacheHome     string
	XDGDataHome      string
	XDGConfigHome    string
	GitHubToken      string
	AutoUpdate       bool
	NoUpdate         bool
	ForceUpdate      bool
	SelfUpdatedSkip  bool
	DownloadStreams  int
	ParallelMinBytes int64
	Settings         Settings
}

// DefaultSettings returns default user preferences.
func DefaultSettings() Settings {
	return Settings{
		DefaultScope:    "local",
		DefaultTab:      "installed",
		DefaultOrderBy:  "id",
		AutoUpdate:      true,
		DownloadStreams: DefaultDownloadStreams,
		SplitRatio:      DefaultSplitRatio,
	}
}

// DetectOS returns the normalized target OS ("linux" or "darwin").
func DetectOS() string {
	forced := strings.ToLower(strings.TrimSpace(os.Getenv("SCIECTL_FORCE_OS")))
	if forced == "darwin" || forced == "linux" {
		return forced
	}
	if runtime.GOOS == "darwin" {
		return "darwin"
	}
	return "linux"
}

// DetectArch returns the normalized target architecture ("amd64" or "arm64").
func DetectArch() string {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("SCIECTL_FORCE_ARCH")))
	if raw == "" {
		raw = strings.ToLower(runtime.GOARCH)
	}
	switch raw {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	default:
		return raw
	}
}

// ResolveRuntime builds a RuntimeConfig from process environment variables and user settings.
func ResolveRuntime(binName, version, buildDate, commit string) *RuntimeConfig {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.Getenv("HOME")
	}

	targetOS := DetectOS()
	targetArch := DetectArch()

	bashEnv := filepath.Join(home, ".bashrc")
	if targetOS == "darwin" {
		bashEnv = filepath.Join(home, ".bash_profile")
	}

	xdgState := strings.TrimSpace(os.Getenv("XDG_STATE_HOME"))
	if xdgState == "" {
		xdgState = filepath.Join(home, ".local", "state")
	}
	xdgCache := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME"))
	if xdgCache == "" {
		xdgCache = filepath.Join(home, ".cache")
	}
	xdgData := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
	if xdgData == "" {
		xdgData = filepath.Join(home, ".local", "share")
	}
	xdgConfig := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if xdgConfig == "" {
		xdgConfig = filepath.Join(home, ".config")
	}

	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GH_TOKEN"))
	}

	streams := DefaultDownloadStreams
	if raw := strings.TrimSpace(os.Getenv("SCIECTL_DOWNLOAD_STREAMS")); raw != "" {
		if parsed, parseErr := strconv.Atoi(raw); parseErr == nil {
			streams = parsed
		}
	}
	if streams < 1 {
		streams = 1
	} else if streams > 8 {
		streams = 8
	}

	minBytes := int64(DefaultParallelMinSize)
	if raw := strings.TrimSpace(os.Getenv("SCIECTL_PARALLEL_MIN_BYTES")); raw != "" {
		if parsed, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
			minBytes = parsed
		}
	}
	if minBytes < 65536 {
		minBytes = 65536
	}

	autoUpdate := true
	if raw := strings.ToLower(strings.TrimSpace(os.Getenv("SCIECTL_AUTO_UPDATE"))); raw != "" {
		if raw == "0" || raw == "false" || raw == "no" || raw == "off" {
			autoUpdate = false
		}
	}
	noUpdate := false
	if raw := strings.ToLower(strings.TrimSpace(os.Getenv("SCIECTL_NO_UPDATE"))); raw != "" {
		if raw == "1" || raw == "true" || raw == "yes" || raw == "on" {
			noUpdate = true
		}
	}
	selfUpdatedSkip := strings.TrimSpace(os.Getenv("_SCIECTL_SELF_UPDATED")) == "1"

	if binName == "" {
		binName = "sciectl"
	}
	hostName, hostErr := os.Hostname()
	if hostErr != nil {
		hostName = ""
	}

	cfg := &RuntimeConfig{
		BinaryName:       binName,
		Version:          version,
		BuildDate:        buildDate,
		Commit:           commit,
		Hostname:         strings.TrimSpace(hostName),
		SourceMode:       SourceRemote,
		RepoDir:          strings.TrimSpace(os.Getenv("SCIECTL_LOCAL_REPO")),
		RepoBaseURL:      strings.TrimRight(envOrDefault("SCIECTL_REPO_URL", DefaultRepoBaseURL), "/"),
		RepoWebBaseURL:   strings.TrimRight(envOrDefault("SCIECTL_REPO_WEB_URL", DefaultRepoWebBaseURL), "/"),
		GitHubWebBaseURL: strings.TrimRight(envOrDefault("SCIECTL_GITHUB_WEB_URL", DefaultGitHubWebURL), "/"),
		GitHubAPIBaseURL: strings.TrimRight(envOrDefault("SCIECTL_GITHUB_API_URL", DefaultGitHubAPIURL), "/"),
		RepoTreeAPIURL:   strings.TrimSpace(envOrDefault("SCIECTL_REPO_TREE_API_URL", DefaultRepoTreeAPIURL)),
		SelfRepo:         strings.TrimSpace(envOrDefault("SCIECTL_SELF_REPO", DefaultSelfRepo)),
		TargetOS:         targetOS,
		TargetArch:       targetArch,
		HomeDir:          home,
		BashEnvFile:      bashEnv,
		XDGStateHome:     xdgState,
		XDGCacheHome:     xdgCache,
		XDGDataHome:      xdgData,
		XDGConfigHome:    xdgConfig,
		GitHubToken:      token,
		AutoUpdate:       autoUpdate,
		NoUpdate:         noUpdate,
		SelfUpdatedSkip:  selfUpdatedSkip,
		DownloadStreams:  streams,
		ParallelMinBytes: minBytes,
		Settings:         DefaultSettings(),
	}

	if loaded, loadErr := LoadSettings(cfg.SettingsFilePath()); loadErr == nil {
		cfg.Settings = loaded
	}
	return cfg
}

// SettingsFilePath returns the canonical path for sciectl settings.json.
func (c *RuntimeConfig) SettingsFilePath() string {
	return filepath.Join(c.XDGConfigHome, "sciectl", "settings.json")
}

// CompletionCacheDir returns the cache directory with /tmp fallback.
func (c *RuntimeConfig) CompletionCacheDir() string {
	primary := filepath.Join(c.XDGCacheHome, "sciectl")
	if err := os.MkdirAll(primary, 0o755); err == nil {
		return primary
	}
	fallback := filepath.Join(os.TempDir(), ".sciectl_cache_"+strconv.Itoa(os.Geteuid()))
	if err := os.MkdirAll(fallback, 0o755); err == nil {
		return fallback
	}
	return primary
}

// LocalToolsManifestDir returns ~/.local/state/sciectl/installed/tools.
func (c *RuntimeConfig) LocalToolsManifestDir() string {
	return filepath.Join(c.XDGStateHome, "sciectl", "installed", "tools")
}

// GlobalToolsManifestDir returns /var/lib/sciectl/installed/tools (or <GlobalStateDir>/installed/tools when overridden).
func (c *RuntimeConfig) GlobalToolsManifestDir() string {
	base := strings.TrimSpace(c.GlobalStateDir)
	if base == "" {
		base = "/var/lib/sciectl"
	}
	return filepath.Join(base, "installed", "tools")
}

// KeysManifestDir returns ~/.local/state/sciectl/installed/keys.
func (c *RuntimeConfig) KeysManifestDir() string {
	return filepath.Join(c.XDGStateHome, "sciectl", "installed", "keys")
}

// LocalBinDir returns ~/.local/bin.
func (c *RuntimeConfig) LocalBinDir() string {
	return filepath.Join(c.HomeDir, ".local", "bin")
}

// LocalCompletionDir returns the user-level bash completion directory.
func (c *RuntimeConfig) LocalCompletionDir() string {
	if c.TargetOS == "darwin" {
		return filepath.Join(c.HomeDir, ".bash_completion.d")
	}
	return filepath.Join(c.XDGDataHome, "bash-completion", "completions")
}

// LocalCompletionFile returns the user-level bash completion target file path.
func (c *RuntimeConfig) LocalCompletionFile(cmdName string) string {
	if c.TargetOS == "darwin" {
		return filepath.Join(c.LocalCompletionDir(), cmdName+".completion")
	}
	return filepath.Join(c.LocalCompletionDir(), cmdName)
}

// LocalManDir returns ~/.local/share/man.
func (c *RuntimeConfig) LocalManDir() string {
	return filepath.Join(c.XDGDataHome, "man")
}

func envOrDefault(key, defVal string) string {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return defVal
	}
	return val
}
