package tx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/hook"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/release"
)

func (e *Engine) setupTools(ctx context.Context, plan *catalog.TransactionPlan, targetScope string, forceOverwrite, autoYes bool) {
	if plan == nil || len(plan.Tools) == 0 || e.executedFlags["setup_tools"] {
		return
	}
	for _, t := range plan.Tools {
		if strings.TrimSpace(t) != "" {
			if err := e.InstallTool(ctx, t, targetScope, forceOverwrite, autoYes); err != nil {
				e.eprintf(" - [❌] '%s' 설치 오류: %v\n", t, err)
			}
		}
	}
	e.executedFlags["setup_tools"] = true
}

// InstallCompletion installs a bash completion script to the standard local or global path.
func (e *Engine) InstallCompletion(
	ctx context.Context,
	compRef, targetCmd, scope string,
	forceOverwrite bool,
	compBytes []byte,
	skipVersionCheck bool,
) (string, error) {
	var compDir string
	useSudo := false

	if scope == "local" {
		compDir = e.cfg.LocalCompletionDir()
		if err := os.MkdirAll(compDir, 0o755); err != nil {
			return "", err
		}
	} else if e.cfg.TargetOS == "darwin" {
		if brewBin, err := exec.LookPath("brew"); err == nil && brewBin != "" {
			if out, runErr := exec.CommandContext(ctx, brewBin, "--prefix").Output(); runErr == nil {
				bp := strings.TrimSpace(string(out))
				if bp != "" {
					cand1 := filepath.Join(bp, "etc", "bash_completion.d")
					cand2 := filepath.Join(bp, "share", "bash-completion", "completions")
					if dirExists(cand1) {
						compDir = cand1
					} else if dirExists(cand2) {
						compDir = cand2
					}
				}
			}
		}
		if compDir == "" {
			compDir = filepath.Join(e.cfg.HomeDir, ".bash_completion.d")
			if err := os.MkdirAll(compDir, 0o755); err != nil {
				return "", err
			}
		}
		useSudo = !canWriteDir(compDir)
	} else {
		if pkgCfg, err := exec.LookPath("pkg-config"); err == nil && pkgCfg != "" {
			if out, runErr := exec.CommandContext(ctx, pkgCfg, "--variable=completionsdir", "bash-completion").Output(); runErr == nil {
				compDir = strings.TrimSpace(string(out))
			}
		}
		if compDir == "" && dirExists("/usr/share/bash-completion/completions") {
			compDir = "/usr/share/bash-completion/completions"
		} else if compDir == "" && dirExists("/etc/bash_completion.d") {
			compDir = "/etc/bash_completion.d"
		}
		if compDir == "" {
			compDir = "/etc/bash_completion.d"
			if mkErr := manifest.SudoCommandContext(ctx, "mkdir", "-p", compDir).Run(); mkErr != nil {
				return "", mkErr
			}
		}
		useSudo = !canWriteDir(compDir)
	}

	data := compBytes
	if len(data) == 0 {
		fetched, err := e.src.FetchBytes(ctx, compRef)
		if err != nil {
			return "", err
		}
		data = fetched
	}
	if len(data) == 0 {
		return "", nil
	}

	var targetFile string
	if strings.Contains(compDir, "/etc/bash_completion.d") || strings.Contains(compDir, ".bash_completion.d") {
		targetFile = filepath.Join(compDir, targetCmd+".completion")
	} else {
		targetFile = filepath.Join(compDir, targetCmd)
	}

	if existing, err := os.ReadFile(targetFile); err == nil {
		if bytes.Equal(existing, data) {
			return targetFile, nil
		}
		if !forceOverwrite && !skipVersionCheck {
			localVer := manifest.ExtractScriptVersionFromText(string(existing))
			remoteVer := manifest.ExtractScriptVersionFromText(string(data))
			if localVer != "" && remoteVer != "" && !manifest.IsNewerVersion(localVer, remoteVer) {
				return targetFile, nil
			}
		}
	}

	tmp, err := os.CreateTemp(os.TempDir(), targetCmd+".comp.*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		closeErr := tmp.Close()
		rmErr := os.Remove(tmpPath)
		return "", fmt.Errorf("write temp completion: %w (close=%v, rm=%v)", err, closeErr, rmErr)
	}
	if err := tmp.Close(); err != nil {
		rmErr := os.Remove(tmpPath)
		return "", fmt.Errorf("close temp completion: %w (rm=%v)", err, rmErr)
	}
	if err := manifest.AtomicMoveFile(ctx, tmpPath, targetFile, useSudo, 0o644, e.cfg.TargetOS); err != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return "", fmt.Errorf("move completion failed (%w) and cleanup failed (%v)", err, rmErr)
		}
		return "", err
	}
	e.printf(" - [🧩] '%s' 자동완성 파일을 설치했습니다: %s\n", targetCmd, targetFile)
	return targetFile, nil
}

// InstallManpagesFromDir installs all man/man[1-8]/* files found inside a local man directory.
func (e *Engine) InstallManpagesFromDir(ctx context.Context, srcManDir, scope string) ([]string, error) {
	if srcManDir == "" || !dirExists(srcManDir) {
		return nil, nil
	}
	destBase, useSudo := e.resolveManBaseDir(ctx, scope)
	installed := make([]string, 0, 4)

	entries, err := os.ReadDir(srcManDir)
	if err != nil {
		return nil, err
	}
	for _, sec := range entries {
		if !sec.IsDir() || !strings.HasPrefix(sec.Name(), "man") {
			continue
		}
		secPath := filepath.Join(srcManDir, sec.Name())
		files, fErr := os.ReadDir(secPath)
		if fErr != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			srcFile := filepath.Join(secPath, f.Name())
			data, readErr := os.ReadFile(srcFile)
			if readErr != nil {
				continue
			}
			destFile := filepath.Join(destBase, sec.Name(), f.Name())
			if err := e.writeManFile(ctx, data, destFile, useSudo); err != nil {
				continue
			}
			installed = append(installed, destFile)
		}
	}
	return installed, nil
}

// InstallManpagesFromRegistry fetches man/man1/<cmd>.1 (and known companions) from registry.
func (e *Engine) InstallManpagesFromRegistry(ctx context.Context, toolDirRef, targetCmd, scope string) []string {
	destBase, useSudo := e.resolveManBaseDir(ctx, scope)
	candidates := []string{path.Join("man/man1", targetCmd+".1")}
	switch targetCmd {
	case "sshctl":
		candidates = append(candidates, "man/man5/sshctl.conf.5", "man/man7/sshctl-security.7")
	case "sciectl":
		candidates = append(candidates, "man/man5/sciectl-catalog.5")
	case "dockmon":
		candidates = append(candidates, "man/man5/dockmon.conf.5")
	}

	installed := make([]string, 0, len(candidates))
	for _, relMan := range candidates {
		data, err := e.src.FetchBytesWithOptions(ctx, path.Join(toolDirRef, relMan), registry.FetchOptions{
			Timeout:    5 * time.Second,
			MaxRetries: 0,
			NoCache:    true,
		})
		if err != nil || len(data) == 0 {
			continue
		}
		sub := strings.TrimPrefix(relMan, "man/")
		destFile := filepath.Join(destBase, filepath.FromSlash(sub))
		if writeErr := e.writeManFile(ctx, data, destFile, useSudo); writeErr == nil {
			installed = append(installed, destFile)
		}
	}
	return installed
}

func (e *Engine) resolveManBaseDir(ctx context.Context, scope string) (string, bool) {
	if scope != "global" {
		return e.cfg.LocalManDir(), false
	}
	manBase := "/usr/local/share/man"
	if e.cfg.TargetOS == "darwin" {
		if brewBin, err := exec.LookPath("brew"); err == nil && brewBin != "" {
			if out, runErr := exec.CommandContext(ctx, brewBin, "--prefix").Output(); runErr == nil {
				bp := strings.TrimSpace(string(out))
				if bp != "" && dirExists(filepath.Join(bp, "share", "man")) {
					manBase = filepath.Join(bp, "share", "man")
				}
			}
		}
	}
	return manBase, !canWriteDir(manBase)
}

func (e *Engine) writeManFile(ctx context.Context, data []byte, destFile string, useSudo bool) error {
	tmp, err := os.CreateTemp(os.TempDir(), "sciectl.man.*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		closeErr := tmp.Close()
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("write man temp: %w (close=%v, rm=%v)", err, closeErr, rmErr)
	}
	if err := tmp.Close(); err != nil {
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("close man temp: %w (rm=%v)", err, rmErr)
	}
	if err := manifest.AtomicMoveFile(ctx, tmpPath, destFile, useSudo, 0o644, e.cfg.TargetOS); err != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("move man failed (%w) and cleanup failed (%v)", err, rmErr)
		}
		return err
	}
	return nil
}

// InstallTool installs a single script-based or external-release CLI tool with all companions.
func (e *Engine) InstallTool(ctx context.Context, toolRef, targetScope string, forceOverwrite, autoYes bool) error {
	if targetScope == "" {
		targetScope = "local"
	}
	canonID := e.src.ResolveToolCanonicalID(ctx, toolRef)
	resolvedRef := registry.ResolveToolPath(canonID)
	targetCmd := path.Base(resolvedRef)
	targetCmd = strings.TrimSuffix(targetCmd, ".sh")
	targetCmd = strings.TrimSuffix(targetCmd, ".release")

	// Check external .release manifest first for external tools or when script does not exist.
	relSpec, hasRelease := e.rel.FetchSpec(ctx, canonID)
	if hasRelease && relSpec != nil {
		return e.installReleaseTool(ctx, canonID, relSpec, targetScope, forceOverwrite, autoYes)
	}

	return e.installScriptTool(ctx, canonID, resolvedRef, targetCmd, targetScope, forceOverwrite, autoYes)
}

func (e *Engine) installScriptTool(ctx context.Context, canonID, resolvedRef, targetCmd, targetScope string, forceOverwrite, autoYes bool) error {
	e.printf("\n############### install_tool (%s) ###############\n", canonID)
	data, err := e.src.FetchBytes(ctx, resolvedRef)
	if err != nil && !strings.HasSuffix(resolvedRef, ".sh") {
		data, err = e.src.FetchBytes(ctx, resolvedRef+".sh")
	}
	if err != nil {
		return fmt.Errorf("도구 스크립트를 가져올 수 없습니다 (%s): %w", resolvedRef, err)
	}

	text := string(data)
	remoteVer := manifest.ExtractScriptVersionFromText(text)

	// Recursively install @depends tools.
	for _, dep := range manifest.ExtractScriptDependsFromText(text) {
		depKey := dep + "@" + targetScope
		if e.verifiedDeps[depKey] {
			continue
		}
		e.verifiedDeps[depKey] = true
		if depErr := e.InstallTool(ctx, dep, targetScope, forceOverwrite, autoYes); depErr != nil {
			e.eprintf(" - [⚠️] 선행 의존 도구 '%s' 설치 경고: %v\n", dep, depErr)
		}
	}

	binDir := e.cfg.LocalBinDir()
	useSudo := false
	if targetScope == "global" {
		binDir = e.resolveGlobalBinDir()
		useSudo = !canWriteDir(binDir)
	}
	destBin := filepath.Join(binDir, targetCmd)

	shouldInstall := true
	if existing, readErr := os.ReadFile(destBin); readErr == nil {
		if bytes.Equal(existing, data) && !forceOverwrite {
			e.printf(" - '%s' 도구가 이미 최신 상태입니다 (v%s).\n", targetCmd, remoteVer)
			shouldInstall = false
		} else if !forceOverwrite {
			localVer := manifest.ExtractScriptVersionFromText(string(existing))
			if localVer != "" && remoteVer != "" && !manifest.IsNewerVersion(localVer, remoteVer) {
				if !autoYes {
					shouldInstall = e.PromptYesNo(fmt.Sprintf(" - '%s' 로컬 버전(%s)과 원격 버전(%s)이 다릅니다. 덮어쓰시겠습니까? (y/N): ", targetCmd, localVer, remoteVer))
				}
			}
		}
	}

	if shouldInstall {
		tmp, tmpErr := os.CreateTemp(os.TempDir(), targetCmd+".bin.*")
		if tmpErr != nil {
			return tmpErr
		}
		tmpPath := tmp.Name()
		if _, wErr := tmp.Write(data); wErr != nil {
			closeErr := tmp.Close()
			rmErr := os.Remove(tmpPath)
			return fmt.Errorf("write tool temp: %w (close=%v, rm=%v)", wErr, closeErr, rmErr)
		}
		if cErr := tmp.Close(); cErr != nil {
			rmErr := os.Remove(tmpPath)
			return fmt.Errorf("close tool temp: %w (rm=%v)", cErr, rmErr)
		}
		if mvErr := manifest.AtomicMoveFile(ctx, tmpPath, destBin, useSudo, 0o755, e.cfg.TargetOS); mvErr != nil {
			if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return fmt.Errorf("install tool failed (%w) and cleanup failed (%v)", mvErr, rmErr)
			}
			return mvErr
		}
		e.printf(" - [🛠️] '%s' 도구를 설치했습니다: %s (v%s)\n", targetCmd, destBin, remoteVer)
	}

	compPath, compErr := e.InstallCompletion(ctx, resolvedRef+".completion", targetCmd, targetScope, forceOverwrite, nil, false)
	if compErr != nil {
		compPath = ""
	}
	manPaths := e.InstallManpagesFromRegistry(ctx, path.Dir(resolvedRef), targetCmd, targetScope)

	// Optional .post-install hook
	tracked := e.runPostInstallHook(ctx, resolvedRef+".post-install", nil, canonID, targetCmd, targetScope, destBin)

	// Optional .purge declaration (persisted in local .meta for offline removal & version-skew safety)
	purgeSpec := e.FetchPurgeSpec(ctx, resolvedRef)

	secureLink := ""
	if targetScope == "global" {
		secureLink = e.ensureGlobalSecurePathSymlink(ctx, destBin, targetCmd)
	}

	prevMeta := manifest.ParseMetaFile(filepath.Join(e.store.ToolsDir(targetScope), targetCmd+".meta"))
	extraFiles := manifest.MergeTrackedItems(":", prevMeta["EXTRA_FILES"], strings.Join(tracked.Files, ":"), secureLink)
	extraDirs := manifest.MergeTrackedItems(":", prevMeta["EXTRA_DIRS"], strings.Join(tracked.Dirs, ":"))
	shellBlocks := manifest.MergeTrackedItems(";", prevMeta["SHELL_BLOCKS"], strings.Join(tracked.ShellBlocks, ";"))

	return e.store.SaveTool(ctx, manifest.ToolMeta{
		ToolID:         canonID,
		CmdName:        targetCmd,
		TargetScope:    targetScope,
		SourceType:     "script",
		Version:        remoteVer,
		BinSHA256:      manifest.SHA256Bytes(data),
		BinPath:        destBin,
		CompletionPath: compPath,
		ManPaths:       strings.Join(manPaths, ":"),
		ExtraFiles:     extraFiles,
		ExtraDirs:      extraDirs,
		ShellBlocks:    shellBlocks,
		PurgeSupported: purgeSpec.Supported,
		PurgeArgs:      purgeSpec.Args,
		PurgeSummary:   purgeSpec.Summary,
	})
}

func (e *Engine) installReleaseTool(ctx context.Context, canonID string, spec *release.Spec, targetScope string, forceOverwrite, autoYes bool) error {
	e.printf("\n############### install_tool (%s [external: %s]) ###############\n", canonID, spec.Repo)

	for _, dep := range spec.Depends {
		depKey := dep + "@" + targetScope
		if e.verifiedDeps[depKey] {
			continue
		}
		e.verifiedDeps[depKey] = true
		if depErr := e.InstallTool(ctx, dep, targetScope, forceOverwrite, autoYes); depErr != nil {
			e.eprintf(" - [⚠️] 선행 의존 도구 '%s' 설치 경고: %v\n", dep, depErr)
		}
	}

	tag, err := e.rel.ResolveTag(ctx, spec)
	if err != nil {
		return fmt.Errorf("릴리스 태그 조회 실패 (%s): %w", spec.Repo, err)
	}

	binDir := e.cfg.LocalBinDir()
	useSudo := false
	if targetScope == "global" {
		binDir = e.resolveGlobalBinDir()
		useSudo = !canWriteDir(binDir)
	}
	destBin := filepath.Join(binDir, spec.ToolName)
	metaFile := filepath.Join(e.store.ToolsDir(targetScope), spec.ToolName+".meta")
	prevMeta := manifest.ParseMetaFile(metaFile)

	if !forceOverwrite && !manifest.IsLegacyScriptInstall(destBin, prevMeta) {
		if prevMeta["SOURCE_TYPE"] == "release" && prevMeta["VERSION"] != "" && !manifest.IsNewerVersion(prevMeta["VERSION"], tag) {
			if _, statErr := os.Stat(destBin); statErr == nil {
				if targetScope == "global" {
					if linkPath := e.ensureGlobalSecurePathSymlink(ctx, destBin, spec.ToolName); linkPath != "" && !strings.Contains(prevMeta["EXTRA_FILES"], linkPath) {
						mergedExtra := manifest.MergeTrackedItems(":", prevMeta["EXTRA_FILES"], linkPath)
						if saveErr := e.saveExistingToolWithExtraFiles(ctx, canonID, spec.ToolName, targetScope, prevMeta, destBin, mergedExtra); saveErr != nil {
							e.eprintf(" - [⚠️] 매니페스트 EXTRA_FILES 갱신 경고: %v\n", saveErr)
						}
					}
				}
				e.printf(" - '%s' 외부 릴리스 도구가 이미 최신 버전입니다 (%s).\n", spec.ToolName, tag)
				return nil
			}
		}
	}

	assetName := release.RenderTemplate(spec.AssetPattern, spec, e.cfg.TargetOS, e.cfg.TargetArch, tag)
	assetURL := e.rel.BuildAssetURL(spec.Repo, tag, assetName)
	e.printf(" - [⬇️ ] 외부 릴리스 다운로드 중: %s (%s)\n", assetName, tag)

	dlRes, err := e.rel.DownloadExternal(ctx, assetURL, true, nil)
	if err != nil {
		return fmt.Errorf("에셋 다운로드 실패 (%s): %w", assetName, err)
	}
	speedStr := release.FormatBytesHuman(float64(len(dlRes.Data))/maxFloat(0.01, dlRes.Elapsed.Seconds())) + "/s"
	streamTag := ""
	if dlRes.Streams > 1 {
		streamTag = fmt.Sprintf(", %dx", dlRes.Streams)
	}
	e.printf(" - [⬇️ ] 외부 다운로드 완료: %s (%s, %.2fs, %s%s)\n",
		assetName, release.FormatBytesHuman(float64(len(dlRes.Data))), dlRes.Elapsed.Seconds(), speedStr, streamTag)

	// Verify SHA256SUMS if configured
	if strings.TrimSpace(spec.ChecksumAsset) != "" {
		csAsset := release.RenderTemplate(spec.ChecksumAsset, spec, e.cfg.TargetOS, e.cfg.TargetArch, tag)
		csURL := e.rel.BuildAssetURL(spec.Repo, tag, csAsset)
		csRes, csErr := e.rel.DownloadExternal(ctx, csURL, false, nil)
		if csErr != nil {
			return fmt.Errorf("체크섬 파일(%s) 다운로드 실패: %w", csAsset, csErr)
		}
		checksums := release.ParseChecksumFile(string(csRes.Data))
		if vErr := release.VerifyAssetChecksum(dlRes.Data, assetName, checksums); vErr != nil {
			return vErr
		}
		e.printf(" - [🔐] SHA-256 무결성 검증 통과 (%s)\n", assetName)
	}

	extractDir, err := os.MkdirTemp(os.TempDir(), "sciectl_rel_*")
	if err != nil {
		return err
	}
	defer func() {
		if rmErr := os.RemoveAll(extractDir); rmErr != nil {
			return
		}
	}()

	var rootDir string
	if spec.AssetFormat == "archive" {
		if extErr := release.SafeExtractTarGz(dlRes.Data, extractDir); extErr != nil {
			return extErr
		}
		rootDir = release.LocateArchiveRoot(extractDir, spec.BinaryPath)
	} else {
		rootDir = extractDir
		rawBinPath := filepath.Join(extractDir, spec.ToolName)
		if writeErr := os.WriteFile(rawBinPath, dlRes.Data, 0o755); writeErr != nil {
			return writeErr
		}
	}

	srcBin := filepath.Join(rootDir, filepath.FromSlash(spec.BinaryPath))
	if _, statErr := os.Stat(srcBin); statErr != nil {
		return fmt.Errorf("아카이브에서 실행 바이너리를 찾을 수 없습니다: %s", spec.BinaryPath)
	}
	binSHA := manifest.SHA256File(srcBin)

	if mvErr := manifest.AtomicMoveFile(ctx, srcBin, destBin, useSudo, 0o755, e.cfg.TargetOS); mvErr != nil {
		return fmt.Errorf("바이너리 설치 실패: %w", mvErr)
	}
	e.printf(" - [🛠️] '%s' 바이너리를 설치했습니다: %s (%s)\n", spec.ToolName, destBin, tag)

	compPath := ""
	if spec.CompletionPath != "" {
		srcComp := filepath.Join(rootDir, filepath.FromSlash(spec.CompletionPath))
		if compData, rErr := os.ReadFile(srcComp); rErr == nil && len(compData) > 0 {
			if cp, cpErr := e.InstallCompletion(ctx, "", spec.ToolName, targetScope, true, compData, true); cpErr == nil {
				compPath = cp
			}
		}
	}

	var manPaths []string
	if spec.ManDir != "" {
		srcManDir := filepath.Join(rootDir, filepath.FromSlash(spec.ManDir))
		if mp, mpErr := e.InstallManpagesFromDir(ctx, srcManDir, targetScope); mpErr == nil {
			manPaths = mp
		}
	}

	var tracked hook.TrackedArtifacts
	if spec.PostInstallPath != "" {
		srcPost := filepath.Join(rootDir, filepath.FromSlash(spec.PostInstallPath))
		if postData, rErr := os.ReadFile(srcPost); rErr == nil && len(postData) > 0 {
			tracked = e.runPostInstallHook(ctx, spec.PostInstallPath, postData, canonID, spec.ToolName, targetScope, destBin)
		}
	}

	secureLink := ""
	if targetScope == "global" {
		secureLink = e.ensureGlobalSecurePathSymlink(ctx, destBin, spec.ToolName)
	}

	purgeSpec := resolveReleasePurgeSpec(spec)
	extraFiles := manifest.MergeTrackedItems(":", prevMeta["EXTRA_FILES"], strings.Join(tracked.Files, ":"), secureLink)
	extraDirs := manifest.MergeTrackedItems(":", prevMeta["EXTRA_DIRS"], strings.Join(tracked.Dirs, ":"))
	shellBlocks := manifest.MergeTrackedItems(";", prevMeta["SHELL_BLOCKS"], strings.Join(tracked.ShellBlocks, ";"))

	return e.store.SaveTool(ctx, manifest.ToolMeta{
		ToolID:         canonID,
		CmdName:        spec.ToolName,
		TargetScope:    targetScope,
		SourceType:     "release",
		SourceRepo:     spec.Repo,
		Version:        tag,
		BinSHA256:      binSHA,
		BinPath:        destBin,
		CompletionPath: compPath,
		ManPaths:       strings.Join(manPaths, ":"),
		ExtraFiles:     extraFiles,
		ExtraDirs:      extraDirs,
		ShellBlocks:    shellBlocks,
		PurgeSupported: purgeSpec.Supported,
		PurgeArgs:      purgeSpec.Args,
		PurgeSummary:   purgeSpec.Summary,
	})
}

func (e *Engine) runPostInstallHook(ctx context.Context, hookRef string, scriptBytes []byte, canonID, cmdName, scope, destBin string) hook.TrackedArtifacts {
	data := scriptBytes
	if len(data) == 0 {
		fetched, err := e.src.FetchBytesWithOptions(ctx, hookRef, registry.FetchOptions{
			Timeout:    5 * time.Second,
			MaxRetries: 0,
			NoCache:    true,
		})
		if err != nil || len(fetched) == 0 {
			return hook.TrackedArtifacts{}
		}
		data = fetched
	}

	trackFile, err := os.CreateTemp(os.TempDir(), "sciectl_track_*")
	if err != nil {
		return hook.TrackedArtifacts{}
	}
	trackPath := trackFile.Name()
	if closeErr := trackFile.Close(); closeErr != nil {
		return hook.TrackedArtifacts{}
	}
	defer func() {
		if rmErr := os.Remove(trackPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return
		}
	}()

	e.printf(" - [🪝] '%s' post-install 훅 실행 중...\n", cmdName)
	execErr := hook.ExecuteScript(ctx, e.src, hookRef, hook.ExecOptions{
		BashEnvFile:   e.cfg.BashEnvFile,
		NoticeFile:    e.notices.FilePath(),
		TrackFile:     trackPath,
		ScriptContent: data,
		ExtraEnv: map[string]string{
			"SCIECTL_TOOL_ID":      canonID,
			"SCIECTL_CMD_NAME":     cmdName,
			"SCIECTL_TARGET_SCOPE": scope,
			"SCIECTL_BIN_PATH":     destBin,
		},
		Stdin:  e.Stdin,
		Stdout: e.Stdout,
		Stderr: e.Stderr,
	})
	if execErr != nil {
		e.eprintf(" - [⚠️] '%s' post-install 훅 실행 실패: %v\n", cmdName, execErr)
		e.notices.Add(fmt.Sprintf(" - [post-install] [⚠️] '%s' post-install 훅 실패: %v", cmdName, execErr), true)
	}
	return hook.ParseTrackFile(trackPath)
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func canWriteDir(dir string) bool {
	f, err := os.CreateTemp(dir, ".sciectl_w.*")
	if err != nil {
		return false
	}
	name := f.Name()
	if cErr := f.Close(); cErr != nil {
		if rmErr := os.Remove(name); rmErr != nil {
			return false
		}
		return false
	}
	return os.Remove(name) == nil
}

func (e *Engine) resolveGlobalBinDir() string {
	if strings.TrimSpace(e.globalBinDir) != "" {
		return e.globalBinDir
	}
	return "/usr/local/bin"
}

func (e *Engine) resolveSecurePathLinkDir() string {
	if strings.TrimSpace(e.securePathLinkDir) != "" {
		return e.securePathLinkDir
	}
	return "/usr/bin"
}

// detectSudoSecurePath returns the effective PATH used under sudo (including sudoers.d overrides).
func (e *Engine) detectSudoSecurePath(ctx context.Context) (string, bool) {
	if e.securePathResolver != nil {
		return e.securePathResolver(ctx)
	}
	out, err := manifest.SudoCommandContext(ctx, "sh", "-c", `printf '%s' "$PATH"`).Output()
	if err == nil {
		if sp := strings.TrimSpace(string(out)); sp != "" {
			return sp, true
		}
	}
	// Fallback: inspect /etc/sudoers if readable by current user.
	if data, rErr := os.ReadFile("/etc/sudoers"); rErr == nil {
		if sp, ok := parseSudoersSecurePath(string(data)); ok {
			return sp, true
		}
	}
	return "", false
}

func parseSudoersSecurePath(content string) (string, bool) {
	found := ""
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "Defaults") {
			continue
		}
		idx := strings.Index(line, "secure_path")
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(line[idx+len("secure_path"):])
		rest = strings.TrimPrefix(rest, "+")
		if !strings.HasPrefix(rest, "=") {
			continue
		}
		val := strings.TrimSpace(strings.TrimPrefix(rest, "="))
		val = strings.Trim(val, `"'`)
		if val != "" {
			found = val
		}
	}
	return found, found != ""
}

func pathContainsDir(pathEnv, targetDir string) bool {
	want := filepath.Clean(targetDir)
	for _, entry := range filepath.SplitList(pathEnv) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if filepath.Clean(entry) == want {
			return true
		}
	}
	return false
}

// ensureGlobalSecurePathSymlink checks whether sudo's secure_path includes the global install dir
// (typically /usr/local/bin). If absent on Linux (e.g., RHEL/Rocky/Alma), it creates a symlink
// in /usr/bin/<cmdName> pointing to destBin and returns the symlink path for EXTRA_FILES tracking.
func (e *Engine) ensureGlobalSecurePathSymlink(ctx context.Context, destBin, cmdName string) string {
	if e.cfg == nil || e.cfg.TargetOS != "linux" || strings.TrimSpace(destBin) == "" || strings.TrimSpace(cmdName) == "" {
		return ""
	}
	securePath, ok := e.detectSudoSecurePath(ctx)
	if !ok || pathContainsDir(securePath, filepath.Dir(destBin)) {
		return ""
	}

	linkDir := e.resolveSecurePathLinkDir()
	linkPath := filepath.Join(linkDir, cmdName)
	cleanDest := filepath.Clean(destBin)
	if filepath.Clean(linkPath) == cleanDest {
		return ""
	}

	if info, lErr := os.Lstat(linkPath); lErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if target, rErr := os.Readlink(linkPath); rErr == nil && filepath.Clean(target) == cleanDest {
				return linkPath
			}
		}
		e.eprintf(" - [⚠️] '%s' 경로에 기존 파일/링크가 존재하여 sudo secure_path 심볼릭 링크 생성을 건너뜁니다.\n", linkPath)
		return ""
	} else if !errors.Is(lErr, os.ErrNotExist) {
		e.eprintf(" - [⚠️] '%s' 상태 확인 실패로 심볼릭 링크 생성을 건너뜁니다: %v\n", linkPath, lErr)
		return ""
	}

	if err := os.Symlink(cleanDest, linkPath); err != nil {
		if sudoErr := manifest.SudoCommandContext(ctx, "ln", "-s", cleanDest, linkPath).Run(); sudoErr != nil {
			e.eprintf(" - [⚠️] sudo secure_path 호환 심볼릭 링크 생성 실패 (%s -> %s): %v\n", linkPath, cleanDest, sudoErr)
			return ""
		}
	}
	e.printf(" - [🔗] sudo secure_path 호환 심볼릭 링크를 생성했습니다: %s -> %s\n", linkPath, cleanDest)
	return linkPath
}

func (e *Engine) saveExistingToolWithExtraFiles(ctx context.Context, canonID, cmdName, scope string, prev map[string]string, destBin, extraFiles string) error {
	return e.store.SaveTool(ctx, manifest.ToolMeta{
		ToolID:         canonID,
		CmdName:        cmdName,
		TargetScope:    scope,
		SourceType:     prev["SOURCE_TYPE"],
		SourceRepo:     prev["SOURCE_REPO"],
		Version:        prev["VERSION"],
		BinSHA256:      prev["BIN_SHA256"],
		BinPath:        destBin,
		CompletionPath: prev["COMPLETION_PATH"],
		ManPaths:       prev["MAN_PATHS"],
		ExtraFiles:     extraFiles,
		ExtraDirs:      prev["EXTRA_DIRS"],
		ShellBlocks:    prev["SHELL_BLOCKS"],
		PurgeSupported: strings.EqualFold(strings.TrimSpace(prev["PURGE_SUPPORTED"]), "true"),
		PurgeArgs:      strings.TrimSpace(prev["PURGE_ARGS"]),
		PurgeSummary:   strings.TrimSpace(prev["PURGE_SUMMARY"]),
	})
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
