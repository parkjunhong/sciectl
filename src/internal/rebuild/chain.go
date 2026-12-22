package rebuild

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/tx"
)

// Result summarizes changes made (or planned in dryRun) across all rebuild stages.
type Result struct {
	LocalCompletionMoved int
	CompletionSynced     int
	LocalBinMigrated     int
	WarningCount         int
	ErrorCount           int
	Warnings             []string
	Errors               []string
	Logs                 []string
}

// TotalChanges returns the total count of changes across all stages.
func (r Result) TotalChanges() int {
	return r.LocalCompletionMoved + r.CompletionSynced + r.LocalBinMigrated
}

// HasIssues reports whether any warning or error occurred during rebuild.
func (r Result) HasIssues() bool {
	return r.WarningCount > 0 || r.ErrorCount > 0
}

// Runner executes the asis -> tobe environment repair chain.
type Runner struct {
	engine *tx.Engine
	out    io.Writer
}

// NewRunner creates a rebuild Runner backed by eng.
func NewRunner(eng *tx.Engine, out io.Writer) *Runner {
	if out == nil {
		out = eng.Stdout
	}
	return &Runner{engine: eng, out: out}
}

func (r *Runner) log(res *Result, format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	res.Logs = append(res.Logs, line)
	if r.out != nil {
		if _, err := fmt.Fprintf(r.out, "%s\n", line); err != nil {
			return
		}
	}
}

func (r *Runner) warn(res *Result, format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	res.WarningCount++
	res.Warnings = append(res.Warnings, line)
	res.Logs = append(res.Logs, line)
	if r.out != nil {
		if _, err := fmt.Fprintf(r.out, "%s\n", line); err != nil {
			return
		}
	}
}

func (r *Runner) fail(res *Result, format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	res.ErrorCount++
	res.Errors = append(res.Errors, line)
	res.Logs = append(res.Logs, line)
	if r.out != nil {
		if _, err := fmt.Fprintf(r.out, "%s\n", line); err != nil {
			return
		}
	}
}

// NeedsSudo reports whether applying the rebuild chain on the current host may require sudo.
// It inspects local files and manifests only (no network access).
func NeedsSudo(ctx context.Context, eng *tx.Engine) bool {
	if eng == nil || eng.Config() == nil || eng.Config().TargetOS == "darwin" || os.Geteuid() == 0 {
		return false
	}
	store := eng.Store()

	// Stage 1: removing legacy global bash-completion files for --target local tools.
	localTools := filterTools(store.ListInstalled("local"))
	globalTools := filterTools(store.ListInstalled("global"))
	globalSet := make(map[string]bool, len(globalTools))
	for _, g := range globalTools {
		globalSet[g.Name] = true
	}
	for _, rec := range localTools {
		if globalSet[rec.Name] {
			continue
		}
		fields := manifest.ParseMetaFile(rec.MetaFile)
		for _, gp := range findGlobalCompletionCandidates(rec.Name, fields["COMPLETION_PATH"]) {
			if !canWriteDir(filepath.Dir(gp)) {
				return true
			}
		}
	}

	// Stage 2: syncing missing or version-mismatched bash-completion files for --target global tools.
	for _, rec := range globalTools {
		fields := manifest.ParseMetaFile(rec.MetaFile)
		srcType := fields["SOURCE_TYPE"]
		if srcType == "" {
			srcType = rec.SourceType
		}
		if srcType == "release" {
			continue
		}
		compPath := fields["COMPLETION_PATH"]
		if compPath == "" {
			compPath, _ = store.DiscoverCompanions(ctx, rec.Name, rec.Scope)
		} else if _, err := os.Stat(compPath); err != nil {
			compPath, _ = store.DiscoverCompanions(ctx, rec.Name, rec.Scope)
		}
		binVer := manifest.ExtractScriptVersion(rec.PrimaryPath)
		compVer := ""
		if compPath != "" {
			compVer = manifest.ExtractScriptVersion(compPath)
		}
		needCheck := compPath == "" || compVer == "" || (binVer != "" && compVer != binVer)
		if !needCheck {
			continue
		}
		resolvedRef := registry.ResolveToolPath(rec.RecID)
		if resolvedRef == "" || strings.HasPrefix(resolvedRef, "http://") || strings.HasPrefix(resolvedRef, "https://") {
			continue
		}
		if compPath != "" {
			if !canWriteDir(filepath.Dir(compPath)) {
				return true
			}
		} else {
			if !canWriteDir("/usr/share/bash-completion/completions") && !canWriteDir("/etc/bash_completion.d") {
				return true
			}
		}
	}

	return false
}

func findGlobalCompletionCandidates(cmdName, recordedComp string) []string {
	globalCands := []string{
		filepath.Join("/usr/share/bash-completion/completions", cmdName),
		filepath.Join("/etc/bash_completion.d", cmdName+".completion"),
	}
	if recordedComp != "" && isGlobalCompletionPath(recordedComp) {
		globalCands = append([]string{recordedComp}, globalCands...)
	}

	foundGlobals := make([]string, 0, len(globalCands))
	seen := make(map[string]struct{})
	for _, gp := range globalCands {
		if _, ok := seen[gp]; ok {
			continue
		}
		seen[gp] = struct{}{}
		if info, err := os.Lstat(gp); err == nil && !info.IsDir() {
			foundGlobals = append(foundGlobals, gp)
		}
	}
	return foundGlobals
}

func canWriteDir(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	f, err := os.CreateTemp(dir, ".sciectl_wtest.*")
	if err != nil {
		return false
	}
	name := f.Name()
	closeErr := f.Close()
	rmErr := os.Remove(name)
	if closeErr != nil {
		return false
	}
	return rmErr == nil
}

// RunAll executes all 3 repair stages in order:
//  1. Migrate --target local global bash-completion files to user completion path
//  2. Sync mismatched/missing script bash-completion versions from registry
//  3. Migrate --target local binaries from ~/bin to ~/.local/bin
func (r *Runner) RunAll(ctx context.Context, dryRun bool) Result {
	return r.RunAllWithProgress(ctx, dryRun, nil)
}

// RunAllWithProgress executes all 3 repair stages in order and notifies onProgress at each stage boundary.
func (r *Runner) RunAllWithProgress(ctx context.Context, dryRun bool, onProgress func(completed, total int, label string)) Result {
	res := Result{}
	r.engine.SyncLegacyManifests(ctx)

	report := func(completed int, label string) {
		if onProgress != nil {
			onProgress(completed, 3, label)
		}
	}

	r.log(&res, "============================================================")
	r.log(&res, " 🔧 %s --rebuild (설치 환경 보정 체인 실행)", r.engine.Config().BinaryName)
	r.log(&res, "============================================================")

	if ctx.Err() != nil {
		r.fail(&res, " - [❌] 작업이 취소되었습니다: %v", ctx.Err())
		return res
	}
	report(0, "[1/3] 로컬 bash-completion 위치 보정 중...")
	res.LocalCompletionMoved = r.RebuildLocalBashCompletion(ctx, dryRun, &res)
	report(1, "[1/3] 로컬 bash-completion 위치 보정 완료")

	if ctx.Err() != nil {
		r.fail(&res, " - [❌] 작업이 취소되었습니다: %v", ctx.Err())
		return res
	}
	report(1, "[2/3] bash-completion 버전 동기화 중...")
	res.CompletionSynced = r.RebuildBashCompletionVersion(ctx, dryRun, &res)
	report(2, "[2/3] bash-completion 버전 동기화 완료")

	if ctx.Err() != nil {
		r.fail(&res, " - [❌] 작업이 취소되었습니다: %v", ctx.Err())
		return res
	}
	report(2, "[3/3] 로컬 실행 파일 경로 이관 중...")
	res.LocalBinMigrated = r.RebuildLocalBinDir(ctx, dryRun, &res)
	report(3, fmt.Sprintf("보정 체인 완료 (총 %d건)", res.TotalChanges()))
	return res
}

func isGlobalCompletionPath(p string) bool {
	return strings.HasPrefix(p, "/usr/share/bash-completion/") || strings.HasPrefix(p, "/etc/bash_completion.d/")
}

// RebuildLocalBashCompletion migrates global bash completion files for --target local tools.
func (r *Runner) RebuildLocalBashCompletion(ctx context.Context, dryRun bool, res *Result) int {
	r.log(res, "")
	r.log(res, "############### rebuild_local_bash_completion ###############")

	store := r.engine.Store()
	cfg := r.engine.Config()

	localTools := filterTools(store.ListInstalled("local"))
	globalTools := filterTools(store.ListInstalled("global"))
	globalSet := make(map[string]bool, len(globalTools))
	for _, g := range globalTools {
		globalSet[g.Name] = true
	}

	if len(localTools) == 0 {
		r.log(res, " - 보정할 '--target local' 설치 도구가 없습니다.")
		return 0
	}

	changed := 0
	for _, rec := range localTools {
		cmdName := rec.Name
		fields := manifest.ParseMetaFile(rec.MetaFile)
		recordedComp := fields["COMPLETION_PATH"]
		targetLocalComp := cfg.LocalCompletionFile(cmdName)

		foundGlobals := findGlobalCompletionCandidates(cmdName, recordedComp)

		if len(foundGlobals) == 0 {
			if recordedComp != "" && recordedComp != targetLocalComp {
				if info, err := os.Stat(targetLocalComp); err == nil && !info.IsDir() {
					if dryRun {
						r.log(res, " - [DRY-RUN] '%s' 매니페스트 COMPLETION_PATH 갱신 예정: %s", cmdName, targetLocalComp)
					} else {
						if err := saveUpdatedMeta(ctx, store, rec, fields, rec.PrimaryPath, targetLocalComp); err == nil {
							r.log(res, " - '%s' 매니페스트 COMPLETION_PATH를 보정했습니다: %s", cmdName, targetLocalComp)
						}
					}
					changed++
				}
			}
			continue
		}

		srcGlobal := foundGlobals[0]
		keepGlobal := globalSet[cmdName]
		if dryRun {
			r.log(res, " - [DRY-RUN] '%s' completion 이관 예정: %s -> %s", cmdName, srcGlobal, targetLocalComp)
			for _, gp := range foundGlobals {
				if keepGlobal {
					r.log(res, " - [DRY-RUN] '%s'는 '--target global'로도 설치되어 있어 전역 파일 유지: %s", cmdName, gp)
				} else {
					r.log(res, " - [DRY-RUN] 전역 completion 삭제 예정: %s", gp)
				}
			}
			changed++
			continue
		}

		data, readErr := os.ReadFile(srcGlobal)
		if readErr != nil {
			r.fail(res, " - [❌] '%s' 전역 completion 읽기 실패 (%s): %v", cmdName, srcGlobal, readErr)
			continue
		}
		if mkErr := os.MkdirAll(filepath.Dir(targetLocalComp), 0o755); mkErr != nil {
			r.fail(res, " - [❌] '%s' 사용자 completion 디렉토리 생성 실패: %v", cmdName, mkErr)
			continue
		}

		needWrite := true
		if cur, err := os.ReadFile(targetLocalComp); err == nil && bytes.Equal(cur, data) {
			needWrite = false
		}
		if needWrite {
			tmp, tmpErr := os.CreateTemp(os.TempDir(), cmdName+".comp.*")
			if tmpErr != nil {
				r.fail(res, " - [❌] '%s' 임시 파일 생성 실패: %v", cmdName, tmpErr)
				continue
			}
			tmpPath := tmp.Name()
			_, wErr := tmp.Write(data)
			cErr := tmp.Close()
			if wErr != nil || cErr != nil {
				if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					r.warn(res, " - [⚠️] 임시 파일 정리 경고: %v", rmErr)
				}
				continue
			}
			if mvErr := manifest.AtomicMoveFile(ctx, tmpPath, targetLocalComp, false, 0o644, cfg.TargetOS); mvErr != nil {
				if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					r.warn(res, " - [⚠️] 임시 파일 정리 경고: %v", rmErr)
				}
				r.fail(res, " - [❌] '%s' 사용자 completion 저장 실패: %s", cmdName, targetLocalComp)
				continue
			}
			r.log(res, " - '%s' completion을 사용자 경로로 이관했습니다: %s", cmdName, targetLocalComp)
		} else {
			r.log(res, " - '%s' 사용자 completion이 이미 최신 상태입니다: %s", cmdName, targetLocalComp)
		}

		if keepGlobal {
			r.log(res, " - '%s'는 '--target global'로도 설치되어 있어 전역 completion 파일을 유지합니다.", cmdName)
		} else {
			for _, gp := range foundGlobals {
				if rmErr := os.Remove(gp); rmErr == nil {
					r.log(res, " - 전역 completion 파일을 삭제했습니다: %s", gp)
				} else if sudoErr := manifest.SudoCommandContext(ctx, "rm", "-f", "--", gp).Run(); sudoErr == nil {
					r.log(res, " - 전역 completion 파일을 삭제했습니다: %s", gp)
				} else {
					r.warn(res, " - [⚠️] 전역 completion 파일 삭제 실패 (수동 확인 필요): %s (%v)", gp, sudoErr)
				}
			}
		}

		if saveErr := saveUpdatedMeta(ctx, store, rec, fields, rec.PrimaryPath, targetLocalComp); saveErr != nil {
			r.warn(res, " - [⚠️] 매니페스트 갱신 경고: %v", saveErr)
		}
		changed++
	}

	if changed == 0 {
		r.log(res, " - 모든 '--target local' 도구의 bash-completion 위치가 이미 정상입니다.")
	} else {
		r.log(res, " - bash-completion 위치 보정 완료 (대상: %d건).", changed)
	}
	return changed
}

// RebuildBashCompletionVersion syncs missing or mismatched script bash-completion files.
func (r *Runner) RebuildBashCompletionVersion(ctx context.Context, dryRun bool, res *Result) int {
	r.log(res, "")
	r.log(res, "############### rebuild_bash_completion_version ###############")

	store := r.engine.Store()
	src := r.engine.Source()
	records := filterTools(store.ListInstalled("all"))
	if len(records) == 0 {
		r.log(res, " - 점검할 설치 도구가 없습니다.")
		return 0
	}

	type candidate struct {
		rec      manifest.InstalledRecord
		fields   map[string]string
		compPath string
		compVer  string
		compRef  string
	}
	cands := make([]candidate, 0)
	for _, rec := range records {
		fields := manifest.ParseMetaFile(rec.MetaFile)
		srcType := fields["SOURCE_TYPE"]
		if srcType == "" {
			srcType = rec.SourceType
		}
		if srcType == "release" {
			continue
		}
		compPath := fields["COMPLETION_PATH"]
		if compPath == "" {
			compPath, _ = store.DiscoverCompanions(ctx, rec.Name, rec.Scope)
		} else if _, err := os.Stat(compPath); err != nil {
			compPath, _ = store.DiscoverCompanions(ctx, rec.Name, rec.Scope)
		}

		binVer := manifest.ExtractScriptVersion(rec.PrimaryPath)
		compVer := ""
		if compPath != "" {
			compVer = manifest.ExtractScriptVersion(compPath)
		}

		needCheck := compPath == "" || compVer == "" || (binVer != "" && compVer != binVer)
		if !needCheck {
			continue
		}
		resolvedRef := registry.ResolveToolPath(rec.RecID)
		if resolvedRef == "" || strings.HasPrefix(resolvedRef, "http://") || strings.HasPrefix(resolvedRef, "https://") {
			continue
		}
		cands = append(cands, candidate{
			rec:      rec,
			fields:   fields,
			compPath: compPath,
			compVer:  compVer,
			compRef:  resolvedRef + ".completion",
		})
	}

	if len(cands) == 0 {
		r.log(res, " - 모든 설치 도구의 bash-completion 버전이 본체와 일치합니다.")
		return 0
	}

	fetched := make([][]byte, len(cands))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, c := range cands {
		i, c := i, c
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			data, err := src.FetchBytesWithOptions(ctx, c.compRef, registry.FetchOptions{
				Timeout:    5 * time.Second,
				MaxRetries: 1,
				NoCache:    true,
			})
			if err == nil && len(data) > 0 {
				fetched[i] = data
			}
		}()
	}
	wg.Wait()

	changed := 0
	for i, c := range cands {
		data := fetched[i]
		if len(data) == 0 {
			continue
		}
		if c.compPath != "" {
			if cur, err := os.ReadFile(c.compPath); err == nil && bytes.Equal(cur, data) {
				continue
			}
		}
		remoteVer := manifest.ExtractScriptVersionFromText(string(data))
		if dryRun {
			cv := c.compVer
			if cv == "" {
				cv = "none"
			}
			rv := remoteVer
			if rv == "" {
				rv = "unknown"
			}
			r.log(res, " - [DRY-RUN] '%s' (%s) completion 동기화 예정 (v%s -> v%s)", c.rec.Name, c.rec.Scope, cv, rv)
			changed++
			continue
		}
		newCompPath, err := r.engine.InstallCompletion(ctx, c.compRef, c.rec.Name, c.rec.Scope, true, data, false)
		if err != nil {
			r.warn(res, " - [⚠️] '%s' (%s) completion 동기화 실패: %v", c.rec.Name, c.rec.Scope, err)
			continue
		}
		if newCompPath != "" {
			if saveErr := saveUpdatedMeta(ctx, store, c.rec, c.fields, c.rec.PrimaryPath, newCompPath); saveErr != nil {
				r.warn(res, " - [⚠️] 매니페스트 갱신 경고: %v", saveErr)
			}
			changed++
		}
	}

	if changed == 0 {
		r.log(res, " - 동기화가 필요한 bash-completion 파일이 없습니다.")
	} else {
		r.log(res, " - bash-completion 버전 동기화 완료 (대상: %d건).", changed)
	}
	return changed
}

// RebuildLocalBinDir migrates --target local binaries from ~/bin to ~/.local/bin.
func (r *Runner) RebuildLocalBinDir(ctx context.Context, dryRun bool, res *Result) int {
	r.log(res, "")
	r.log(res, "############### rebuild_local_bin_dir ###############")

	cfg := r.engine.Config()
	store := r.engine.Store()
	oldBinDir := filepath.Join(cfg.HomeDir, "bin")
	newBinDir := cfg.LocalBinDir()

	localTools := filterTools(store.ListInstalled("local"))
	if len(localTools) == 0 {
		r.log(res, " - 보정할 '--target local' 설치 도구가 없습니다.")
		return 0
	}

	changed := 0
	for _, rec := range localTools {
		cmdName := rec.Name
		fields := manifest.ParseMetaFile(rec.MetaFile)
		srcBin := rec.PrimaryPath
		if srcBin == "" {
			srcBin = filepath.Join(oldBinDir, cmdName)
		}
		legacyBin := filepath.Join(oldBinDir, cmdName)
		if filepath.Dir(srcBin) != oldBinDir {
			if info, err := os.Lstat(legacyBin); err == nil && !info.IsDir() {
				srcBin = legacyBin
			} else {
				continue
			}
		}
		if info, err := os.Lstat(srcBin); err != nil || info.IsDir() {
			continue
		}

		destBin := filepath.Join(newBinDir, cmdName)
		if dryRun {
			r.log(res, " - [DRY-RUN] '%s' 이관 예정: %s -> %s", cmdName, srcBin, destBin)
			changed++
			continue
		}

		data, readErr := os.ReadFile(srcBin)
		if readErr != nil {
			r.fail(res, " - [❌] '%s' 파일 읽기 실패 (%s): %v", cmdName, srcBin, readErr)
			continue
		}
		if mkErr := os.MkdirAll(newBinDir, 0o755); mkErr != nil {
			r.fail(res, " - [❌] '%s' 대상 디렉토리 생성 실패: %v", cmdName, mkErr)
			continue
		}

		needWrite := true
		if cur, err := os.ReadFile(destBin); err == nil && bytes.Equal(cur, data) {
			needWrite = false
		}
		if needWrite {
			tmp, tmpErr := os.CreateTemp(os.TempDir(), cmdName+".bin.*")
			if tmpErr != nil {
				continue
			}
			tmpPath := tmp.Name()
			_, wErr := tmp.Write(data)
			cErr := tmp.Close()
			if wErr != nil || cErr != nil {
				if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					r.warn(res, " - [⚠️] 임시 파일 정리 경고: %v", rmErr)
				}
				continue
			}
			if mvErr := manifest.AtomicMoveFile(ctx, tmpPath, destBin, false, 0o755, cfg.TargetOS); mvErr != nil {
				if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					r.warn(res, " - [⚠️] 임시 파일 정리 경고: %v", rmErr)
				}
				r.fail(res, " - [❌] '%s' 이관 실패: %s", cmdName, destBin)
				continue
			}
			r.log(res, " - '%s' 실행 파일을 이관했습니다: %s", cmdName, destBin)
		} else {
			r.log(res, " - '%s' 대상 경로에 동일 파일이 이미 존재합니다: %s", cmdName, destBin)
		}

		if rmErr := os.Remove(srcBin); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			r.warn(res, " - [⚠️] 구 경로 파일 삭제 실패 (수동 확인 필요): %s (%v)", srcBin, rmErr)
		} else {
			r.log(res, " - 구 경로 파일을 삭제했습니다: %s", srcBin)
		}

		if saveErr := saveUpdatedMeta(ctx, store, rec, fields, destBin, fields["COMPLETION_PATH"]); saveErr != nil {
			r.warn(res, " - [⚠️] 매니페스트 갱신 경고: %v", saveErr)
		}
		changed++
	}

	if changed > 0 {
		if _, envErr := r.engine.EnsureLocalBinInShellEnv(newBinDir, dryRun); envErr != nil {
			r.warn(res, " - [⚠️] PATH 환경 보정 경고: %v", envErr)
		}
	}

	if changed == 0 {
		r.log(res, " - 모든 '--target local' 도구가 이미 '~/.local/bin' 경로에 위치해 있습니다.")
	} else {
		r.log(res, " - 실행 파일 경로 이관 완료 (대상: %d건).", changed)
	}
	return changed
}

func filterTools(recs []manifest.InstalledRecord) []manifest.InstalledRecord {
	out := make([]manifest.InstalledRecord, 0, len(recs))
	for _, r := range recs {
		if r.RecType == "tool" {
			out = append(out, r)
		}
	}
	return out
}

func saveUpdatedMeta(ctx context.Context, store *manifest.Store, rec manifest.InstalledRecord, fields map[string]string, binPath, compPath string) error {
	ver := fields["VERSION"]
	if ver == "" {
		ver = rec.Version
	}
	return store.SaveTool(ctx, manifest.ToolMeta{
		ToolID:         rec.RecID,
		CmdName:        rec.Name,
		TargetScope:    rec.Scope,
		SourceType:     fields["SOURCE_TYPE"],
		SourceRepo:     fields["SOURCE_REPO"],
		Version:        ver,
		BinSHA256:      fields["BIN_SHA256"],
		BinPath:        binPath,
		CompletionPath: compPath,
		ManPaths:       fields["MAN_PATHS"],
		ExtraFiles:     fields["EXTRA_FILES"],
		ExtraDirs:      fields["EXTRA_DIRS"],
		ShellBlocks:    fields["SHELL_BLOCKS"],
		PurgeSupported: strings.EqualFold(strings.TrimSpace(fields["PURGE_SUPPORTED"]), "true"),
		PurgeArgs:      strings.TrimSpace(fields["PURGE_ARGS"]),
		PurgeSummary:   strings.TrimSpace(fields["PURGE_SUMMARY"]),
	})
}
