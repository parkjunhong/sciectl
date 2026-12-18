package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/release"
	"github.com/parkjunhong/sciectl/src/internal/tx"
)

// CheckInfo summarizes the current vs latest GitHub Release of sciectl.
type CheckInfo struct {
	CurrentVersion string
	LatestTag      string
	Updatable      bool
	SkippedReason  string
}

// Updater manages sciectl self-updates exclusively against GitHub Releases (parkjunhong/sciectl).
// It honors the _SCIECTL_SELF_UPDATED=1 loop-prevention contract without containing any Python migration code.
type Updater struct {
	cfg     *config.RuntimeConfig
	rel     *release.Client
	store   *manifest.Store
	engine  *tx.Engine
	exePath string
	out     io.Writer
	execFn  func(argv0 string, argv []string, envv []string) error
}

// NewUpdater creates a self-update engine.
func NewUpdater(cfg *config.RuntimeConfig, rel *release.Client, store *manifest.Store, eng *tx.Engine, out io.Writer) *Updater {
	exe, err := os.Executable()
	if err == nil {
		if resolved, evalErr := filepath.EvalSymlinks(exe); evalErr == nil {
			exe = resolved
		}
	}
	if out == nil {
		out = os.Stderr
	}
	return &Updater{
		cfg:     cfg,
		rel:     rel,
		store:   store,
		engine:  eng,
		exePath: exe,
		out:     out,
		execFn:  syscall.Exec,
	}
}

func (u *Updater) selfSpec() *release.Spec {
	return &release.Spec{
		ToolID:         "env/sciectl",
		ToolName:       "sciectl",
		Provider:       "github-release",
		Repo:           u.cfg.SelfRepo,
		ReleaseTag:     "latest",
		AssetFormat:    "archive",
		ArchiveType:    "tar.gz",
		AssetPattern:   "{tool}-{os}-{arch}.tar.gz",
		ChecksumAsset:  "SHA256SUMS",
		ChecksumAlgo:   "sha256",
		BinaryPath:     "sciectl",
		CompletionPath: "sciectl.completion",
		ManDir:         "man",
		VersionCmd:     "{bin} --version",
	}
}

// ShouldSkip reports whether automatic self-update should be skipped along with the reason.
func (u *Updater) ShouldSkip(ctx context.Context) (bool, string) {
	// Mandatory Hand-off & loop-prevention contract: _SCIECTL_SELF_UPDATED=1 skips once.
	if u.cfg.SelfUpdatedSkip || strings.TrimSpace(os.Getenv("_SCIECTL_SELF_UPDATED")) == "1" {
		return true, "_SCIECTL_SELF_UPDATED=1"
	}
	if u.cfg.NoUpdate {
		return true, "--no-update"
	}
	if !u.cfg.AutoUpdate && !u.cfg.ForceUpdate {
		return true, "SCIECTL_AUTO_UPDATE=false"
	}
	if u.exePath == "" {
		return true, "executable path unknown"
	}
	if isLocalGitWorktree(ctx, filepath.Dir(u.exePath)) {
		return true, "local git worktree"
	}
	return false, ""
}

// CheckLatest queries GitHub Releases for the latest sciectl tag.
func (u *Updater) CheckLatest(ctx context.Context) (*CheckInfo, error) {
	info := &CheckInfo{
		CurrentVersion: u.cfg.Version,
	}
	tag, err := u.rel.ResolveTag(ctx, u.selfSpec())
	if err != nil {
		return info, err
	}
	info.LatestTag = tag
	if u.cfg.ForceUpdate || manifest.IsNewerVersion(u.cfg.Version, tag) {
		info.Updatable = true
	}
	return info, nil
}

// CheckAndApply checks for a newer sciectl release and atomically replaces the running binary,
// companion files, and manifest, then re-execs the process with _SCIECTL_SELF_UPDATED=1.
// Returns true if an update was applied (only reachable in tests with custom execFn).
func (u *Updater) CheckAndApply(ctx context.Context, rawArgs []string, reexec bool) (bool, error) {
	if skip, _ := u.ShouldSkip(ctx); skip {
		return false, nil
	}

	info, err := u.CheckLatest(ctx)
	if err != nil {
		return false, nil
	}
	if !info.Updatable {
		return false, nil
	}

	if err := u.ApplyTag(ctx, info.LatestTag); err != nil {
		return false, err
	}

	if !reexec {
		return true, nil
	}

	nextArgs := make([]string, 0, len(rawArgs)+1)
	nextArgs = append(nextArgs, u.exePath)
	for _, a := range rawArgs {
		if a == "--force-update" {
			continue
		}
		nextArgs = append(nextArgs, a)
	}
	env := mergeEnv(os.Environ(), "_SCIECTL_SELF_UPDATED", "1")
	if err := u.execFn(u.exePath, nextArgs, env); err != nil {
		return true, fmt.Errorf("re-exec failed: %w", err)
	}
	return true, nil
}

// ApplyTag downloads, verifies, smoke-tests, and atomically installs a specific sciectl release tag.
func (u *Updater) ApplyTag(ctx context.Context, tag string) error {
	spec := u.selfSpec()
	assetName := release.RenderTemplate(spec.AssetPattern, spec, u.cfg.TargetOS, u.cfg.TargetArch, tag)
	assetURL := u.rel.BuildAssetURL(spec.Repo, tag, assetName)

	u.printf("🔄 [sciectl] 새 버전 발견 (%s -> %s). 자가 업데이트를 진행합니다...\n", u.cfg.Version, tag)
	dlRes, err := u.rel.DownloadExternal(ctx, assetURL, true, nil)
	if err != nil {
		return fmt.Errorf("릴리스 다운로드 실패 (%s): %w", assetName, err)
	}

	csURL := u.rel.BuildAssetURL(spec.Repo, tag, spec.ChecksumAsset)
	csRes, err := u.rel.DownloadExternal(ctx, csURL, false, nil)
	if err != nil {
		return fmt.Errorf("SHA256SUMS 다운로드 실패: %w", err)
	}
	checksums := release.ParseChecksumFile(string(csRes.Data))
	if err := release.VerifyAssetChecksum(dlRes.Data, assetName, checksums); err != nil {
		return err
	}

	extractDir, err := os.MkdirTemp(os.TempDir(), "sciectl_selfupd_*")
	if err != nil {
		return err
	}
	defer func() {
		if rmErr := os.RemoveAll(extractDir); rmErr != nil {
			return
		}
	}()

	if err := release.SafeExtractTarGz(dlRes.Data, extractDir); err != nil {
		return err
	}
	rootDir := release.LocateArchiveRoot(extractDir, spec.BinaryPath)
	newBin := filepath.Join(rootDir, filepath.FromSlash(spec.BinaryPath))
	if err := os.Chmod(newBin, 0o755); err != nil {
		return err
	}

	// Smoke-test extracted binary (--version must exit 0 and contain "sciectl").
	if err := VerifySmokeBinary(ctx, newBin); err != nil {
		return err
	}

	scope := u.ResolveScope()
	useSudo := !canReplaceInDir(filepath.Dir(u.exePath))
	binSHA := manifest.SHA256File(newBin)
	if err := manifest.AtomicMoveFile(ctx, newBin, u.exePath, useSudo, 0o755, u.cfg.TargetOS); err != nil {
		return fmt.Errorf("바이너리 원자적 교체 실패: %w", err)
	}

	compPath := ""
	if u.engine != nil {
		srcComp := filepath.Join(rootDir, filepath.FromSlash(spec.CompletionPath))
		if compData, rErr := os.ReadFile(srcComp); rErr == nil && len(compData) > 0 {
			if cp, cpErr := u.engine.InstallCompletion(ctx, "", "sciectl", scope, true, compData, true); cpErr == nil {
				compPath = cp
			} else {
				u.printf("⚠️  [sciectl] 자동완성 갱신 경고 (%s): %v\n", scope, cpErr)
			}
		}
	}

	var manPaths []string
	if u.engine != nil {
		srcMan := filepath.Join(rootDir, filepath.FromSlash(spec.ManDir))
		if mp, mpErr := u.engine.InstallManpagesFromDir(ctx, srcMan, scope); mpErr == nil {
			manPaths = mp
		} else {
			u.printf("⚠️  [sciectl] man 페이지 갱신 경고 (%s): %v\n", scope, mpErr)
		}
	}

	if u.store != nil {
		if saveErr := u.store.SaveTool(ctx, manifest.ToolMeta{
			ToolID:         "env/sciectl",
			CmdName:        "sciectl",
			TargetScope:    scope,
			SourceType:     "release",
			SourceRepo:     spec.Repo,
			Version:        tag,
			BinSHA256:      binSHA,
			BinPath:        u.exePath,
			CompletionPath: compPath,
			ManPaths:       strings.Join(manPaths, ":"),
		}); saveErr != nil {
			u.printf("⚠️  [sciectl] 매니페스트 갱신 경고: %v\n", saveErr)
		}
	}

	u.printf("✅ [sciectl] %s 버전으로 업데이트 완료되었습니다.\n", tag)
	return nil
}

// VerifySmokeBinary executes "<bin> --version" and asserts exit 0 and output containing "sciectl".
func VerifySmokeBinary(ctx context.Context, binPath string) error {
	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out, err := exec.CommandContext(cmdCtx, binPath, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("스모크 테스트 실패 (%s --version): %w (%s)", binPath, err, strings.TrimSpace(string(out)))
	}
	if !strings.Contains(strings.ToLower(string(out)), "sciectl") {
		return fmt.Errorf("스모크 테스트 출력에 'sciectl'이 없습니다: %q", strings.TrimSpace(string(out)))
	}
	return nil
}

func (u *Updater) printf(format string, args ...any) {
	if u.out == nil {
		return
	}
	if _, err := fmt.Fprintf(u.out, format, args...); err != nil {
		return
	}
}

func isLocalGitWorktree(ctx context.Context, dir string) bool {
	if dir == "" {
		return false
	}
	gitBin, err := exec.LookPath("git")
	if err != nil || gitBin == "" {
		return false
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return exec.CommandContext(cmdCtx, gitBin, "-C", dir, "rev-parse", "--is-inside-work-tree").Run() == nil
}

// ResolveScope determines the installation scope ("local" or "global") of the running sciectl binary.
// It inspects the executable path and existing manifests rather than probing O_WRONLY on the running binary,
// preventing Linux ETXTBSY errors from misclassifying local binaries as global.
func (u *Updater) ResolveScope() string {
	exe := normalizePath(u.exePath)
	if exe == "" {
		return "local"
	}

	homeDir := ""
	if u.cfg != nil {
		homeDir = normalizePath(u.cfg.HomeDir)
	}
	if homeDir != "" && isPathWithinDir(exe, homeDir) {
		return "local"
	}

	if u.store != nil {
		if manifestMatchesBin(filepath.Join(u.store.ToolsDir("local"), "sciectl.meta"), exe) {
			return "local"
		}
		if manifestMatchesBin(filepath.Join(u.store.ToolsDir("global"), "sciectl.meta"), exe) {
			return "global"
		}
	}

	if isSystemGlobalPath(exe) {
		return "global"
	}
	return "local"
}

// NeedsSudo reports whether self-updating the running binary or its companion/manifest files requires sudo.
func (u *Updater) NeedsSudo() bool {
	if u.exePath == "" {
		return false
	}
	if !canReplaceInDir(filepath.Dir(u.exePath)) {
		return true
	}
	if u.ResolveScope() == "global" && u.cfg != nil && u.cfg.TargetOS != "darwin" {
		return os.Geteuid() != 0
	}
	return false
}

// canReplaceInDir verifies whether a file inside dir can be atomically replaced via rename(2)
// without opening a running executable O_WRONLY (which fails with ETXTBSY on Linux).
func canReplaceInDir(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	f, err := os.CreateTemp(dir, ".sciectl_wtest.*")
	if err != nil {
		return false
	}
	tmpPath := f.Name()
	closeErr := f.Close()
	rmErr := os.Remove(tmpPath)
	if rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
		return false
	}
	return closeErr == nil
}

func normalizePath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil && resolved != "" {
		trimmed = resolved
	}
	return filepath.Clean(trimmed)
}

func isPathWithinDir(target, dir string) bool {
	if target == "" || dir == "" {
		return false
	}
	rel, err := filepath.Rel(dir, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func isSystemGlobalPath(p string) bool {
	prefixes := []string{"/usr/", "/bin/", "/sbin/", "/opt/homebrew/"}
	for _, prefix := range prefixes {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func manifestMatchesBin(metaPath, normalizedExe string) bool {
	fields := manifest.ParseMetaFile(metaPath)
	binPath := normalizePath(fields["BIN_PATH"])
	return binPath != "" && binPath == normalizedExe
}

func mergeEnv(env []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			out = append(out, prefix+val)
			replaced = true
		} else {
			out = append(out, entry)
		}
	}
	if !replaced {
		out = append(out, prefix+val)
	}
	return out
}
