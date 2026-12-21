package tx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/release"
)

// DefaultVersionCheckWorkers is the maximum number of concurrent workers used for remote version checks.
const DefaultVersionCheckWorkers = 8

// UpdateCheckResult holds the remote comparison status for an installed record.
type UpdateCheckResult struct {
	Status     string // "updatable" | "up-to-date" | "unknown"
	RemoteVer  string
	FailReason string
}

// CheckProgressFunc reports (completed, total) during parallel version checks.
type CheckProgressFunc func(completed, total int)

// CheckRecordEvent holds the completion result and progress counters for a single installed record check.
type CheckRecordEvent struct {
	Record    manifest.InstalledRecord
	Result    UpdateCheckResult
	Completed int
	Total     int
}

// CheckStartFunc is invoked right before a worker checks a record's remote latest version.
type CheckStartFunc func(rec manifest.InstalledRecord)

// CheckEventFunc is invoked immediately after a worker finishes checking a record's remote latest version.
type CheckEventFunc func(ev CheckRecordEvent)

// CheckRecordsUpdateStatus concurrently checks remote latest versions for all records.
func (e *Engine) CheckRecordsUpdateStatus(
	ctx context.Context,
	records []manifest.InstalledRecord,
	progress CheckProgressFunc,
) (bool, map[string]UpdateCheckResult) {
	var onEvent CheckEventFunc
	if progress != nil {
		onEvent = func(ev CheckRecordEvent) {
			progress(ev.Completed, ev.Total)
		}
	}
	return e.CheckRecordsUpdateStatusStream(ctx, records, nil, onEvent)
}

// CheckRecordsUpdateStatusStream concurrently checks remote latest versions for all records
// and streams per-record start/completion events as each worker progresses.
func (e *Engine) CheckRecordsUpdateStatusStream(
	ctx context.Context,
	records []manifest.InstalledRecord,
	onStart CheckStartFunc,
	onEvent CheckEventFunc,
) (bool, map[string]UpdateCheckResult) {
	results := make(map[string]UpdateCheckResult, len(records))
	if len(records) == 0 {
		return true, results
	}

	total := len(records)
	if !e.src.CheckReachable(ctx) {
		for idx, rec := range records {
			res := UpdateCheckResult{Status: "unknown", FailReason: "Offline"}
			results[rec.MetaFile] = res
			if onEvent != nil {
				onEvent(CheckRecordEvent{
					Record:    rec,
					Result:    res,
					Completed: idx + 1,
					Total:     total,
				})
			}
		}
		return false, results
	}
	if e.cfg.SourceMode != config.SourceLocal {
		e.src.ResolveRemoteCacheToken(ctx)
	}

	workers := DefaultVersionCheckWorkers
	if total < workers {
		workers = total
	}
	if workers < 1 {
		workers = 1
	}

	jobs := make(chan manifest.InstalledRecord, total)
	for _, r := range records {
		jobs <- r
	}
	close(jobs)

	var mu sync.Mutex
	var completed atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rec := range jobs {
				if ctx.Err() != nil {
					return
				}
				if onStart != nil {
					onStart(rec)
				}
				res := e.checkOneRecord(ctx, rec)
				mu.Lock()
				results[rec.MetaFile] = res
				mu.Unlock()
				done := int(completed.Add(1))
				if onEvent != nil {
					onEvent(CheckRecordEvent{
						Record:    rec,
						Result:    res,
						Completed: done,
						Total:     total,
					})
				}
			}
		}()
	}
	wg.Wait()
	return true, results
}

func (e *Engine) checkOneRecord(ctx context.Context, rec manifest.InstalledRecord) UpdateCheckResult {
	if rec.RecType == "ssh-key" {
		pub, err := e.src.ResolveSSHKeyContent(ctx, rec.RecID)
		if err != nil || pub == "" {
			return UpdateCheckResult{Status: "unknown", FailReason: "Key Fetch Error"}
		}
		fields := strings.Fields(pub)
		newBody := ""
		newComment := "ssh-rsa"
		if len(fields) >= 2 {
			newBody = fields[1]
		}
		if len(fields) >= 3 {
			newComment = strings.Join(fields[2:], " ")
		}
		status := "up-to-date"
		if newBody != "" && rec.KeyBody != newBody {
			status = "updatable"
		}
		return UpdateCheckResult{Status: status, RemoteVer: newComment}
	}

	if rec.RecType != "tool" {
		return UpdateCheckResult{Status: "up-to-date"}
	}

	resolvedRef := registry.ResolveToolPath(rec.RecID)
	relSpec, hasRelease := e.rel.FetchSpec(ctx, rec.RecID)
	if hasRelease && relSpec != nil {
		tag, err := e.rel.ResolveTag(ctx, relSpec)
		if err != nil {
			return UpdateCheckResult{Status: "unknown", FailReason: err.Error()}
		}
		existingMeta := manifest.ParseMetaFile(rec.MetaFile)
		if manifest.IsLegacyScriptInstall(rec.PrimaryPath, existingMeta) || rec.SourceType != "release" {
			return UpdateCheckResult{Status: "updatable", RemoteVer: tag}
		}
		localVer := rec.Version
		if localVer == "unknown" {
			localVer = ""
		}
		if localVer == "" {
			localVer = release.ExtractBinaryVersion(ctx, rec.PrimaryPath, relSpec)
		}
		status := "up-to-date"
		if localVer == "" || manifest.IsNewerVersion(localVer, tag) {
			status = "updatable"
		}
		return UpdateCheckResult{Status: status, RemoteVer: tag}
	}

	data, err := e.src.FetchBytes(ctx, resolvedRef)
	if err != nil {
		return UpdateCheckResult{Status: "unknown", FailReason: err.Error()}
	}
	remoteVer := manifest.ExtractScriptVersionFromText(string(data))
	localVer := rec.Version
	if localVer == "unknown" {
		localVer = ""
	}
	sameBytes := false
	if localData, rErr := os.ReadFile(rec.PrimaryPath); rErr == nil {
		sameBytes = bytes.Equal(localData, data)
	}

	status := "up-to-date"
	switch {
	case localVer == "":
		if remoteVer != "" || !sameBytes {
			status = "updatable"
		}
	case remoteVer != "":
		if manifest.IsNewerVersion(localVer, remoteVer) || (localVer == remoteVer && !sameBytes) {
			status = "updatable"
		}
	}
	return UpdateCheckResult{Status: status, RemoteVer: remoteVer}
}

// UpdateRecords updates selected installed tools and SSH keys.
func (e *Engine) UpdateRecords(ctx context.Context, records []manifest.InstalledRecord, forceOverwrite, autoYes, dryRun bool) error {
	if len(records) == 0 {
		return nil
	}
	for _, rec := range records {
		if rec.RecType == "tool" {
			if dryRun {
				e.printf(" - [DRY-RUN] 도구 업데이트 예정: %s (%s, %s)\n", rec.RecID, rec.Scope, rec.PrimaryPath)
				continue
			}
			if err := e.InstallTool(ctx, rec.RecID, rec.Scope, forceOverwrite, autoYes); err != nil {
				e.eprintf(" - [❌] '%s' 업데이트 실패: %v\n", rec.RecID, err)
			}
			continue
		}
		if rec.RecType == "ssh-key" {
			e.updateSSHKey(ctx, rec, dryRun)
		}
	}
	return nil
}

func (e *Engine) updateSSHKey(ctx context.Context, rec manifest.InstalledRecord, dryRun bool) {
	pub, err := e.src.ResolveSSHKeyContent(ctx, rec.RecID)
	if err != nil || pub == "" {
		e.eprintf(" - [❌] SSH 공개키('%s') 원격 조회 실패\n", rec.RecID)
		return
	}
	fields := strings.Fields(pub)
	if len(fields) < 2 {
		return
	}
	newBody := fields[1]
	newComment := ""
	if len(fields) >= 3 {
		newComment = strings.Join(fields[2:], " ")
	}
	if rec.KeyBody == newBody {
		e.printf(" - '%s' SSH 공개키가 이미 최신 상태입니다.\n", rec.RecID)
		return
	}
	if dryRun {
		e.printf(" - [DRY-RUN] SSH 공개키 업데이트 예정: %s (%s)\n", rec.RecID, rec.PrimaryPath)
		return
	}
	authFile := rec.PrimaryPath
	oldData, readErr := os.ReadFile(authFile)
	if readErr != nil {
		e.eprintf(" - [❌] authorized_keys 읽기 실패: %v\n", readErr)
		return
	}
	outLines := make([]string, 0)
	for _, ln := range strings.Split(string(oldData), "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		if rec.KeyBody != "" && strings.Contains(ln, rec.KeyBody) {
			continue
		}
		outLines = append(outLines, ln)
	}
	outLines = append(outLines, pub)
	newText := strings.Join(outLines, "\n") + "\n"
	if err := manifest.WriteTextPreservingPerms(ctx, authFile, newText, e.cfg.TargetOS); err != nil {
		e.eprintf(" - [❌] SSH 공개키 교체 실패: %v\n", err)
		return
	}
	if err := e.store.SaveKey(ctx, manifest.KeyMeta{
		KeyID:      rec.RecID,
		KeyBody:    newBody,
		KeyComment: newComment,
		AuthFile:   authFile,
	}); err != nil {
		e.eprintf(" - [⚠️] 키 매니페스트 갱신 경고: %v\n", err)
	}
	e.printf(" - [🔑] '%s' SSH 공개키를 최신 내용으로 업데이트했습니다.\n", rec.RecID)
}

// RemoveOptions controls tool removal behavior.
type RemoveOptions struct {
	DryRun bool
	Purge  bool
}

// RemoveRecords safely uninstalls selected tools (including tracked companions & shell blocks) and SSH keys.
func (e *Engine) RemoveRecords(ctx context.Context, records []manifest.InstalledRecord, dryRun bool) error {
	return e.RemoveRecordsWithOptions(ctx, records, RemoveOptions{DryRun: dryRun})
}

// RemoveRecordsWithOptions uninstalls selected records, optionally invoking each tool's --purge pre-remove hook.
func (e *Engine) RemoveRecordsWithOptions(ctx context.Context, records []manifest.InstalledRecord, opts RemoveOptions) error {
	for _, rec := range records {
		if rec.RecType == "tool" {
			e.removeToolByMeta(ctx, rec.MetaFile, opts)
		} else if rec.RecType == "ssh-key" {
			e.removeSSHKey(ctx, rec, opts.DryRun)
		}
	}
	return nil
}

func (e *Engine) removeToolByMeta(ctx context.Context, metaFile string, opts RemoveOptions) {
	dryRun := opts.DryRun
	fields := manifest.ParseMetaFile(metaFile)
	cmdName := fields["CMD_NAME"]
	scope := fields["TARGET_SCOPE"]
	if scope == "" {
		scope = "local"
	}
	binPath := fields["BIN_PATH"]
	compPath := fields["COMPLETION_PATH"]
	manPaths := splitNonEmpty(fields["MAN_PATHS"], ":")
	extraFiles := splitNonEmpty(fields["EXTRA_FILES"], ":")
	extraDirs := splitNonEmpty(fields["EXTRA_DIRS"], ":")
	shellBlocks := splitNonEmpty(fields["SHELL_BLOCKS"], ";")

	e.printf("\n🗑️  도구 제거: %s (%s)\n", cmdName, scope)

	purgeSupported := strings.EqualFold(strings.TrimSpace(fields["PURGE_SUPPORTED"]), "true")
	purgeSummary := strings.TrimSpace(fields["PURGE_SUMMARY"])
	if opts.Purge && purgeSupported {
		e.runToolPurge(ctx, fields, cmdName, scope, binPath, dryRun)
	} else if !opts.Purge && purgeSupported && !dryRun {
		if purgeSummary != "" {
			msg := fmt.Sprintf("'%s' 도구가 생성한 데이터는 보존됩니다 (수동 삭제 대상: %s).", cmdName, purgeSummary)
			e.printf(" - [💡] %s\n", msg)
			if e.notices != nil {
				e.notices.Add(" - [remove] [💡] "+msg, true)
			}
		} else {
			e.printf(" - [💡] '%s' 도구가 생성한 데이터는 보존됩니다 (--purge 미지정).\n", cmdName)
		}
	}

	removeFile := func(label, p string) {
		if p == "" {
			return
		}
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return
		}
		if dryRun {
			e.printf(" - [DRY-RUN] %s 삭제 예정: %s\n", label, p)
			return
		}
		if err := os.Remove(p); err != nil {
			if sudoErr := exec.CommandContext(ctx, "sudo", "rm", "-f", "--", p).Run(); sudoErr != nil {
				e.eprintf(" - [⚠️] %s 삭제 실패: %s (%v)\n", label, p, sudoErr)
				return
			}
		}
		e.printf(" - [🗑️] %s 삭제 완료: %s\n", label, p)
	}

	removeFile("실행 파일", binPath)
	removeFile("자동완성 파일", compPath)
	for _, mp := range manPaths {
		removeFile("man 페이지", mp)
	}
	for _, ef := range extraFiles {
		removeFile("추적 파일", ef)
	}
	for _, ed := range extraDirs {
		if ed == "" || ed == "/" || ed == e.cfg.HomeDir {
			continue
		}
		if _, err := os.Stat(ed); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if dryRun {
			e.printf(" - [DRY-RUN] 추적 디렉토리 삭제 예정: %s\n", ed)
			continue
		}
		if err := os.RemoveAll(ed); err != nil {
			if sudoErr := exec.CommandContext(ctx, "sudo", "rm", "-rf", "--", ed).Run(); sudoErr != nil {
				e.eprintf(" - [⚠️] 추적 디렉토리 삭제 실패: %s (%v)\n", ed, sudoErr)
				continue
			}
		}
		e.printf(" - [🗑️] 추적 디렉토리 삭제 완료: %s\n", ed)
	}

	for _, sb := range shellBlocks {
		idx := strings.LastIndex(sb, "|")
		if idx <= 0 || idx >= len(sb)-1 {
			continue
		}
		targetFile := sb[:idx]
		blockID := sb[idx+1:]
		removed, err := manifest.RemoveShellBlock(ctx, targetFile, blockID, dryRun, e.cfg.TargetOS)
		if err != nil {
			e.eprintf(" - [⚠️] 쉘 블록 제거 실패 (%s, %s): %v\n", targetFile, blockID, err)
			continue
		}
		if removed {
			if dryRun {
				e.printf(" - [DRY-RUN] 쉘 블록 제거 예정: %s (block: %s)\n", targetFile, blockID)
			} else {
				e.printf(" - [🗑️] 쉘 블록 제거 완료: %s (block: %s)\n", targetFile, blockID)
			}
		}
	}

	if dryRun {
		e.printf(" - [DRY-RUN] 매니페스트 삭제 예정: %s\n", metaFile)
		return
	}
	if err := e.store.DeleteTool(ctx, cmdName, scope); err != nil {
		e.eprintf(" - [⚠️] 매니페스트 삭제 경고: %v\n", err)
	}
}

func (e *Engine) removeSSHKey(ctx context.Context, rec manifest.InstalledRecord, dryRun bool) {
	if dryRun {
		e.printf(" - [DRY-RUN] SSH 공개키 제거 예정: %s (%s)\n", rec.RecID, rec.PrimaryPath)
		return
	}
	data, err := os.ReadFile(rec.PrimaryPath)
	if err != nil {
		e.eprintf(" - [❌] authorized_keys 읽기 실패: %v\n", err)
		return
	}
	kept := make([]string, 0)
	for _, ln := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		if rec.KeyBody != "" && strings.Contains(ln, rec.KeyBody) {
			continue
		}
		kept = append(kept, ln)
	}
	newText := ""
	if len(kept) > 0 {
		newText = strings.Join(kept, "\n") + "\n"
	}
	if err := manifest.WriteTextPreservingPerms(ctx, rec.PrimaryPath, newText, e.cfg.TargetOS); err != nil {
		e.eprintf(" - [❌] authorized_keys 갱신 실패: %v\n", err)
		return
	}
	if err := e.store.DeleteKey(rec.RecID); err != nil {
		e.eprintf(" - [⚠️] 키 매니페스트 삭제 경고: %v\n", err)
	}
	e.printf(" - [🗑️] '%s' SSH 공개키를 제거했습니다.\n", rec.RecID)
}

func splitNonEmpty(raw, sep string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := make([]string, 0)
	for _, part := range strings.Split(raw, sep) {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}
