package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/rebuild"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/selfupdate"
	"github.com/parkjunhong/sciectl/src/internal/tx"
	"github.com/parkjunhong/sciectl/src/internal/ui"
)

var ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// RefreshCacheWithDiff updates the completion cache directory and computes line diffs per changed file.
func RefreshCacheWithDiff(ctx context.Context, cfg *config.RuntimeConfig, eng *tx.Engine) (string, []ui.DiffFileEntry, error) {
	src := eng.Source()
	cacheDir := cfg.CompletionCacheDir()
	lockFile := filepath.Join(cacheDir, ".refresh.lock")
	if err := os.Remove(lockFile); err != nil && !os.IsNotExist(err) {
		return "", nil, err
	}

	if cfg.SourceMode != config.SourceLocal {
		if !src.CheckReachable(ctx) {
			return "", nil, fmt.Errorf("원격 저장소에 연결할 수 없습니다 (%s)", src.LastError())
		}
		src.ResolveRemoteCacheToken(ctx)
	}

	iniData, err := src.FetchBytes(ctx, "env/catalogs/catalogs.ini")
	if err != nil {
		return "", nil, fmt.Errorf("catalogs.ini 로드 실패: %w", err)
	}

	diffs := make([]ui.DiffFileEntry, 0)
	iniPath := filepath.Join(cacheDir, "catalogs.ini")
	oldIni, oldErr := os.ReadFile(iniPath)
	if oldErr != nil {
		oldIni = nil
	}
	if !bytes.Equal(oldIni, iniData) {
		if d := BuildSimpleUnifiedDiff("env/catalogs/catalogs.ini", oldIni, iniData); len(d) > 0 {
			diffs = append(diffs, ui.DiffFileEntry{Path: "env/catalogs/catalogs.ini", Lines: d})
		}
		if wErr := writeAtomicCacheFile(iniPath, iniData); wErr != nil {
			return "", diffs, wErr
		}
	}

	idx := catalog.ParseIndex(string(iniData))
	validFiles := make(map[string]bool)
	okCount := 0
	failCount := 0
	for _, meta := range idx.List() {
		cf := meta.CatalogFile
		if cf == "" {
			cf = meta.ID + ".catalog"
		}
		validFiles[cf] = true
		data, fetchErr := src.FetchBytes(ctx, "env/catalogs/"+cf)
		if fetchErr != nil || len(data) == 0 {
			failCount++
			continue
		}
		okCount++
		dest := filepath.Join(cacheDir, cf)
		oldData, rErr := os.ReadFile(dest)
		if rErr != nil {
			oldData = nil
		}
		if !bytes.Equal(oldData, data) {
			if d := BuildSimpleUnifiedDiff("env/catalogs/"+cf, oldData, data); len(d) > 0 {
				diffs = append(diffs, ui.DiffFileEntry{Path: "env/catalogs/" + cf, Lines: d})
			}
			if wErr := writeAtomicCacheFile(dest, data); wErr != nil {
				failCount++
			}
		}
	}

	// Clean stale *.catalog cache files
	if entries, rErr := os.ReadDir(cacheDir); rErr == nil {
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".catalog") && !validFiles[ent.Name()] {
				if rmErr := os.Remove(filepath.Join(cacheDir, ent.Name())); rmErr != nil && !os.IsNotExist(rmErr) {
					continue
				}
			}
		}
	}

	// Refresh canonical 4 component cache files (only on non-fallback primary success)
	src.ResetComponentCache()
	if compIdx, compErr := src.DiscoverComponents(ctx); compErr == nil && compIdx != nil && !compIdx.FromFallback {
		canonicalFiles := []struct {
			name  string
			items []string
		}{
			{"canonical_tools.txt", compIdx.Tools},
			{"canonical_installers.txt", compIdx.Installers},
			{"canonical_keys.txt", compIdx.Keys},
			{"canonical_commands.txt", compIdx.Commands},
		}
		for _, cf := range canonicalFiles {
			if len(cf.items) == 0 {
				continue
			}
			sorted := make([]string, len(cf.items))
			copy(sorted, cf.items)
			sort.Strings(sorted)
			newBytes := []byte(strings.Join(sorted, " ") + "\n")
			dest := filepath.Join(cacheDir, cf.name)
			oldBytes, rErr := os.ReadFile(dest)
			if rErr != nil {
				oldBytes = nil
			}
			if !bytes.Equal(oldBytes, newBytes) {
				if d := BuildSimpleUnifiedDiff(cf.name, oldBytes, newBytes); len(d) > 0 {
					diffs = append(diffs, ui.DiffFileEntry{Path: cf.name, Lines: d})
				}
				if wErr := writeAtomicCacheFile(dest, newBytes); wErr != nil {
					continue
				}
			}
		}
	}

	summary := fmt.Sprintf("자동완성 캐시 최신화 완료 (성공: %d개, 실패: %d개, 변경: %d개) - %s", okCount, failCount, len(diffs), cacheDir)
	return summary, diffs, nil
}

func writeAtomicCacheFile(dest string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".cache.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_, wErr := tmp.Write(data)
	cErr := tmp.Close()
	if wErr != nil || cErr != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !os.IsNotExist(rmErr) {
			return fmt.Errorf("cache write error (%v/%v) cleanup failed (%v)", wErr, cErr, rmErr)
		}
		if wErr != nil {
			return wErr
		}
		return cErr
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !os.IsNotExist(rmErr) {
			return err
		}
		return err
	}
	return os.Rename(tmpPath, dest)
}

// BuildSimpleUnifiedDiff computes a unified diff representation between oldBytes and newBytes.
func BuildSimpleUnifiedDiff(relPath string, oldBytes, newBytes []byte) []string {
	if oldBytes != nil && bytes.Equal(oldBytes, newBytes) {
		return nil
	}
	var oldLines []string
	if oldBytes != nil && len(oldBytes) > 0 {
		oldLines = strings.Split(strings.TrimSuffix(string(oldBytes), "\n"), "\n")
	}
	var newLines []string
	if len(newBytes) > 0 {
		newLines = strings.Split(strings.TrimSuffix(string(newBytes), "\n"), "\n")
	}

	fromFile := "/dev/null"
	if oldBytes != nil {
		fromFile = "a/" + relPath
	}
	toFile := "b/" + relPath

	out := []string{
		"--- " + fromFile,
		"+++ " + toFile,
		fmt.Sprintf("@@ -1,%d +1,%d @@", len(oldLines), len(newLines)),
	}

	m, n := len(oldLines), len(newLines)
	if m*n > 200000 {
		for _, ln := range oldLines {
			out = append(out, "-"+ln)
		}
		for _, ln := range newLines {
			out = append(out, "+"+ln)
		}
		return out
	}

	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	i, j := 0, 0
	for i < m && j < n {
		if oldLines[i] == newLines[j] {
			out = append(out, " "+oldLines[i])
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			out = append(out, "-"+oldLines[i])
			i++
		} else {
			out = append(out, "+"+newLines[j])
			j++
		}
	}
	for i < m {
		out = append(out, "-"+oldLines[i])
		i++
	}
	for j < n {
		out = append(out, "+"+newLines[j])
		j++
	}
	return out
}

func (a *App) spawnAsync(ctx context.Context, busyMsg string, fn func(context.Context)) {
	a.state.mu.Lock()
	a.state.loadingCount++
	if busyMsg != "" {
		a.state.busyMessage = busyMsg
	}
	a.state.mu.Unlock()
	a.notifyRedraw()

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer func() {
			a.state.mu.Lock()
			if a.state.loadingCount > 0 {
				a.state.loadingCount--
			}
			if a.state.loadingCount == 0 && !a.state.loadingProgress.Active && !a.state.progressModal.Active && !a.state.versionCheck.Active {
				a.state.busyMessage = ""
			}
			a.state.mu.Unlock()
			a.notifyRedraw()
		}()
		fn(ctx)
	}()
}

// runInitialLoadAsync performs staged startup loading with live secaudit-style progress display.
func (a *App) runInitialLoadAsync(ctx context.Context) {
	now := time.Now()
	a.state.mu.Lock()
	a.state.busyMessage = "로컬 매니페스트 및 레지스트리 초기화 중..."
	a.state.loadingProgress = ui.LoadingProgressState{
		Active:       true,
		Title:        "sciectl 환경 및 레지스트리 초기화",
		StartedAt:    now,
		CurrentLabel: "로컬 설치 매니페스트 동기화 중...",
		Stages: []ui.LoadStageItem{
			{Phase: "manifest", Label: "로컬 매니페스트 및 레거시 설치 도구 동기화", State: 1},
			{Phase: "catalogs", Label: "카탈로그 인덱스(catalogs.ini) 로드", State: 0},
			{Phase: "components", Label: "Canonical 컴포넌트(Tools/Installers/Commands/Keys) 스캔", State: 0},
			{Phase: "versions", Label: "원격 저장소 최신 버전 병렬 확인", State: 0},
		},
		Logs: []string{fmt.Sprintf("[%s] 초기화 시작 (%s 모드)", now.Format("15:04:05"), a.cfg.SourceMode)},
	}
	a.state.mu.Unlock()
	a.notifyRedraw()

	a.spawnAsync(ctx, "로컬 매니페스트 및 레지스트리 초기화 중...", func(c context.Context) {
		defer func() {
			a.state.mu.Lock()
			a.state.loadingProgress.Active = false
			a.state.mu.Unlock()
			a.notifyRedraw()
		}()

		// Stage 1: Sync legacy manifests & list installed items
		a.updateLoadStage("manifest", 1, "", "로컬 매니페스트 및 레거시 도구 동기화 중...")
		a.engine.SyncLegacyManifests(c)
		recs := a.engine.Store().ListInstalled("all")
		a.state.mu.Lock()
		a.state.allInstalled = recs
		if len(recs) > 0 {
			a.beginVersionCheckLocked(recs)
		}
		a.state.mu.Unlock()
		a.updateLoadStage("manifest", 2, fmt.Sprintf("%d개", len(recs)), fmt.Sprintf("✓ 로컬 매니페스트 동기화 완료 (%d개 항목)", len(recs)))

		// Run Stage 2 (Catalogs), Stage 3 (Components), and Stage 4 (Remote Versions) concurrently
		var stageWG sync.WaitGroup
		var compWarnMsg string

		stageWG.Add(1)
		go func() {
			defer stageWG.Done()
			a.updateLoadStage("catalogs", 1, "", "카탈로그 인덱스(catalogs.ini) 로드 중...")
			idx, err := catalog.LoadIndex(c, a.engine.Source())
			if err != nil {
				a.updateLoadStage("catalogs", 2, "오류", fmt.Sprintf("카탈로그 로드 실패: %v", err))
				return
			}
			a.state.mu.Lock()
			a.state.catalogIndex = idx
			a.state.mu.Unlock()
			a.updateLoadStage("catalogs", 2, fmt.Sprintf("%d개", len(idx.Order)), fmt.Sprintf("✓ 카탈로그 인덱스 로드 완료 (%d개)", len(idx.Order)))
			if len(idx.Order) > 0 {
				a.loadCatalogPreviewAsync(c, idx.Order[0])
			}
		}()

		stageWG.Add(1)
		go func() {
			defer stageWG.Done()
			a.updateLoadStage("components", 1, "", "Canonical 컴포넌트 스캔 중...")
			compIdx, err := a.engine.Source().DiscoverComponents(c)
			if err != nil && compIdx == nil {
				compWarnMsg = fmt.Sprintf("⚠ 컴포넌트 스캔 실패: %v", err)
				a.updateLoadStage("components", 2, "오류", fmt.Sprintf("컴포넌트 스캔 실패: %v", err))
				return
			}
			a.state.mu.Lock()
			a.state.compIndex = compIdx
			a.state.mu.Unlock()
			totalComp := compIdx.Total()
			if err != nil || compIdx.FromFallback {
				compWarnMsg = formatComponentFallbackWarning(compIdx, err)
				a.updateLoadStage("components", 2, fmt.Sprintf("%d개 (폴백)", totalComp), compWarnMsg)
				return
			}
			a.updateLoadStage("components", 2, fmt.Sprintf("%d개", totalComp), fmt.Sprintf("✓ 컴포넌트 스캔 완료 (도구 %d · 인스톨러 %d · 커맨드 %d · 키 %d)", len(compIdx.Tools), len(compIdx.Installers), len(compIdx.Commands), len(compIdx.Keys)))
		}()

		stageWG.Add(1)
		go func() {
			defer stageWG.Done()
			if len(recs) == 0 {
				a.updateLoadStage("versions", 2, "0개", "✓ 설치된 항목이 없어 버전 확인을 건너뜁니다.")
				return
			}
			a.updateLoadStage("versions", 1, fmt.Sprintf("0/%d", len(recs)), fmt.Sprintf("원격 최신 버전 병렬 확인 중... (0/%d)", len(recs)))
			updCount, _, _, _ := a.runVersionCheckStreaming(c, recs, true, false)
			a.updateLoadStage("versions", 2, fmt.Sprintf("%d개 (업데이트 가능 %d)", len(recs), updCount), fmt.Sprintf("✓ 원격 버전 확인 완료 (총 %d개, 업데이트 가능 %d개)", len(recs), updCount))
		}()

		stageWG.Wait()

		a.state.mu.Lock()
		catCnt := 0
		if a.state.catalogIndex != nil {
			catCnt = len(a.state.catalogIndex.Order)
		}
		updCnt := 0
		for _, res := range a.state.updateStatuses {
			if res.Status == "updatable" {
				updCnt++
			}
		}
		a.state.statusIsError = false
		if compWarnMsg != "" {
			a.state.statusIsWarn = true
			a.state.statusMessage = compWarnMsg
		} else {
			a.state.statusIsWarn = false
			a.state.statusMessage = fmt.Sprintf("✅ 초기화 완료: 설치 항목 %d개 (업데이트 가능 %d개) · 카탈로그 %d개", len(a.state.allInstalled), updCnt, catCnt)
		}
		a.state.mu.Unlock()
	})
}

func (a *App) updateLoadStage(phase string, st int, detail, logMsg string) {
	ts := time.Now().Format("15:04:05")
	a.state.mu.Lock()
	for i := range a.state.loadingProgress.Stages {
		if a.state.loadingProgress.Stages[i].Phase == phase {
			a.state.loadingProgress.Stages[i].State = st
			if detail != "" {
				a.state.loadingProgress.Stages[i].Detail = detail
			}
			break
		}
	}
	if logMsg != "" {
		a.state.loadingProgress.CurrentLabel = logMsg
		a.state.busyMessage = logMsg
		a.state.loadingProgress.Logs = append(a.state.loadingProgress.Logs, fmt.Sprintf("[%s] %s", ts, logMsg))
		if len(a.state.loadingProgress.Logs) > 200 {
			a.state.loadingProgress.Logs = a.state.loadingProgress.Logs[len(a.state.loadingProgress.Logs)-200:]
		}
	}
	a.state.mu.Unlock()
	a.notifyRedraw()
}

func (a *App) loadInstalledAsync(ctx context.Context, checkRemote bool) {
	a.spawnAsync(ctx, "설치 항목 및 원격 버전 조회 중...", func(c context.Context) {
		if checkRemote {
			a.engine.Source().ResetRemoteCacheToken()
			a.engine.ReleaseClient().ClearCache()
		}
		a.engine.SyncLegacyManifests(c)
		recs := a.engine.Store().ListInstalled("all")
		a.state.mu.Lock()
		a.state.allInstalled = recs
		if checkRemote && len(recs) > 0 {
			a.beginVersionCheckLocked(recs)
		}
		a.state.mu.Unlock()
		a.notifyRedraw()

		if !checkRemote || len(recs) == 0 {
			return
		}
		updCnt, upToDateCnt, unknownCnt, elapsed := a.runVersionCheckStreaming(c, recs, false, false)
		a.state.mu.Lock()
		a.state.statusIsError = false
		a.state.statusIsWarn = false
		if unknownCnt > 0 {
			a.state.statusMessage = fmt.Sprintf("✅ 원격 최신 버전 확인 완료: %d개 (⬆ 업데이트 %d · ✓ 최신 %d · ? 실패 %d · %.1fs)", len(recs), updCnt, upToDateCnt, unknownCnt, elapsed.Seconds())
		} else {
			a.state.statusMessage = fmt.Sprintf("✅ 원격 최신 버전 확인 완료: %d개 (⬆ 업데이트 가능 %d개 · ✓ 최신 %d개 · %.1fs)", len(recs), updCnt, upToDateCnt, elapsed.Seconds())
		}
		a.state.mu.Unlock()
	})
}

func (a *App) beginVersionCheckLocked(recs []manifest.InstalledRecord) {
	workers := tx.DefaultVersionCheckWorkers
	if len(recs) < workers {
		workers = len(recs)
	}
	if workers < 1 {
		workers = 1
	}
	a.state.checkingVersions = true
	a.state.updateStatuses = make(map[string]tx.UpdateCheckResult, len(recs))
	a.state.versionCheck = ui.VersionCheckProgressState{
		Active:    true,
		StartedAt: time.Now(),
		Completed: 0,
		Total:     len(recs),
		Workers:   workers,
		Logs:      make([]ui.VersionCheckLogLine, 0, len(recs)),
	}
}

func (a *App) runVersionCheckStreaming(ctx context.Context, recs []manifest.InstalledRecord, updateInitStage, resetState bool) (updCnt, upToDateCnt, unknownCnt int, elapsed time.Duration) {
	if len(recs) == 0 {
		return 0, 0, 0, 0
	}
	a.state.mu.Lock()
	if resetState || !a.state.versionCheck.Active {
		a.beginVersionCheckLocked(recs)
	}
	startedAt := a.state.versionCheck.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now()
		a.state.versionCheck.StartedAt = startedAt
	}
	a.state.mu.Unlock()
	a.notifyRedraw()

	defer func() {
		a.state.mu.Lock()
		a.state.checkingVersions = false
		a.state.versionCheck.Active = false
		a.state.versionCheck.CurrentItem = ""
		a.state.mu.Unlock()
		a.notifyRedraw()
	}()

	onStart := func(rec manifest.InstalledRecord) {
		a.state.mu.Lock()
		a.state.versionCheck.CurrentItem = rec.RecID
		a.state.busyMessage = fmt.Sprintf("원격 최신 버전 조회 중: %s (%d/%d)", rec.RecID, a.state.versionCheck.Completed, a.state.versionCheck.Total)
		if updateInitStage {
			a.state.loadingProgress.CurrentLabel = fmt.Sprintf("원격 최신 버전 조회 중: %s (%d/%d)", rec.RecID, a.state.versionCheck.Completed, a.state.versionCheck.Total)
		}
		a.state.mu.Unlock()
		a.notifyRedraw()
	}

	onEvent := func(ev tx.CheckRecordEvent) {
		logLine := formatVersionCheckLogLine(ev)
		a.state.mu.Lock()
		a.state.updateStatuses[ev.Record.MetaFile] = ev.Result
		a.state.versionCheck.Completed = ev.Completed
		a.state.versionCheck.Total = ev.Total
		a.state.versionCheck.CurrentItem = ev.Record.RecID
		switch ev.Result.Status {
		case "updatable":
			a.state.versionCheck.UpdatableCnt++
		case "up-to-date":
			a.state.versionCheck.UpToDateCnt++
		default:
			a.state.versionCheck.UnknownCnt++
		}
		a.state.versionCheck.Logs = append(a.state.versionCheck.Logs, logLine)
		if len(a.state.versionCheck.Logs) > 200 {
			a.state.versionCheck.Logs = a.state.versionCheck.Logs[len(a.state.versionCheck.Logs)-200:]
		}
		a.state.busyMessage = fmt.Sprintf("원격 최신 버전 확인 중... (%d/%d) │ %s", ev.Completed, ev.Total, ev.Record.RecID)
		if updateInitStage {
			a.state.loadingProgress.Completed = ev.Completed
			a.state.loadingProgress.Total = ev.Total
			a.state.loadingProgress.CurrentLabel = fmt.Sprintf("원격 최신 버전 확인 중... (%d/%d)", ev.Completed, ev.Total)
			for i := range a.state.loadingProgress.Stages {
				if a.state.loadingProgress.Stages[i].Phase == "versions" {
					a.state.loadingProgress.Stages[i].Detail = fmt.Sprintf("%d/%d", ev.Completed, ev.Total)
				}
			}
		}
		a.state.mu.Unlock()
		a.notifyRedraw()
	}

	_, statusMap := a.engine.CheckRecordsUpdateStatusStream(ctx, recs, onStart, onEvent)

	for _, res := range statusMap {
		switch res.Status {
		case "updatable":
			updCnt++
		case "up-to-date":
			upToDateCnt++
		default:
			unknownCnt++
		}
	}
	a.state.mu.Lock()
	a.state.updateStatuses = statusMap
	a.state.mu.Unlock()
	return updCnt, upToDateCnt, unknownCnt, time.Since(startedAt)
}

func formatVersionCheckLogLine(ev tx.CheckRecordEvent) ui.VersionCheckLogLine {
	ts := time.Now().Format("15:04:05")
	switch ev.Result.Status {
	case "updatable":
		return ui.VersionCheckLogLine{
			Timestamp: ts,
			Status:    "updatable",
			Icon:      "⬆",
			Text:      fmt.Sprintf("%s (%s -> %s)", ev.Record.RecID, ev.Record.Version, ev.Result.RemoteVer),
		}
	case "up-to-date":
		return ui.VersionCheckLogLine{
			Timestamp: ts,
			Status:    "up-to-date",
			Icon:      "✓",
			Text:      fmt.Sprintf("%s (%s)", ev.Record.RecID, ev.Record.Version),
		}
	default:
		reason := strings.TrimSpace(ev.Result.FailReason)
		if reason == "" {
			reason = "확인 실패"
		}
		return ui.VersionCheckLogLine{
			Timestamp: ts,
			Status:    "unknown",
			Icon:      "?",
			Text:      fmt.Sprintf("%s (%s)", ev.Record.RecID, reason),
		}
	}
}

// syncInstalledState reloads local installed manifests and immediately re-verifies remote status
// for changed/new records while pruning removed records and clearing completed selection marks.
func (a *App) syncInstalledState(ctx context.Context, changedMetaFiles []string, clearChecked bool) {
	if ctx.Err() != nil {
		return
	}
	a.engine.SyncLegacyManifests(ctx)
	recs := a.engine.Store().ListInstalled("all")

	changedSet := make(map[string]bool, len(changedMetaFiles))
	for _, mf := range changedMetaFiles {
		if mf != "" {
			changedSet[mf] = true
		}
	}
	presentSet := make(map[string]bool, len(recs))
	for _, r := range recs {
		presentSet[r.MetaFile] = true
	}

	a.state.mu.Lock()
	prevByMeta := make(map[string]manifest.InstalledRecord, len(a.state.allInstalled))
	for _, oldRec := range a.state.allInstalled {
		prevByMeta[oldRec.MetaFile] = oldRec
	}

	targetRecs := make([]manifest.InstalledRecord, 0, len(changedSet)+4)
	for _, r := range recs {
		oldRec, existed := prevByMeta[r.MetaFile]
		_, hasStatus := a.state.updateStatuses[r.MetaFile]
		if changedSet[r.MetaFile] || !existed || !hasStatus ||
			oldRec.Version != r.Version ||
			oldRec.BinSHA256 != r.BinSHA256 ||
			oldRec.UpdatedAt != r.UpdatedAt ||
			oldRec.KeyBody != r.KeyBody ||
			oldRec.SourceType != r.SourceType {
			targetRecs = append(targetRecs, r)
		}
	}

	for mf := range a.state.updateStatuses {
		if !presentSet[mf] {
			delete(a.state.updateStatuses, mf)
		}
	}
	for mf := range a.state.installedChecked {
		if !presentSet[mf] || (clearChecked && changedSet[mf]) {
			delete(a.state.installedChecked, mf)
		}
	}
	a.state.allInstalled = recs
	a.state.mu.Unlock()
	a.notifyRedraw()

	if len(targetRecs) == 0 || ctx.Err() != nil {
		return
	}

	_, refreshed := a.engine.CheckRecordsUpdateStatus(ctx, targetRecs, nil)
	a.state.mu.Lock()
	for mf, res := range refreshed {
		if presentSet[mf] {
			a.state.updateStatuses[mf] = res
		}
	}
	a.state.mu.Unlock()
	a.notifyRedraw()
}

func (a *App) loadCatalogsAsync(ctx context.Context) {
	a.spawnAsync(ctx, "카탈로그 인덱스(catalogs.ini) 로드 중...", func(c context.Context) {
		idx, err := catalog.LoadIndex(c, a.engine.Source())
		if err != nil {
			a.setStatusError(fmt.Sprintf("카탈로그 로드 실패: %v", err))
			return
		}
		a.state.mu.Lock()
		a.state.catalogIndex = idx
		a.state.statusIsError = false
		a.state.statusIsWarn = false
		a.state.statusMessage = fmt.Sprintf("✅ 카탈로그 %d개 로드 완료", len(idx.Order))
		a.state.mu.Unlock()
		a.notifyRedraw()

		if len(idx.Order) > 0 {
			a.loadCatalogPreviewAsync(c, idx.Order[0])
		}
	})
}

func (a *App) loadCatalogPreviewAsync(ctx context.Context, catID string) {
	a.state.mu.RLock()
	if _, exists := a.state.catalogPreviews[catID]; exists {
		a.state.mu.RUnlock()
		return
	}
	idx := a.state.catalogIndex
	a.state.mu.RUnlock()
	if idx == nil {
		return
	}

	a.spawnAsync(ctx, fmt.Sprintf("카탈로그 '%s' 상속 병합 분석 중...", catID), func(c context.Context) {
		plan := catalog.NewTransactionPlan()
		if err := catalog.Resolve(c, a.engine.Source(), idx, plan, catID); err != nil {
			return
		}
		a.state.mu.Lock()
		a.state.catalogPreviews[catID] = plan
		a.state.mu.Unlock()
	})
}

func (a *App) loadComponentsAsync(ctx context.Context) {
	a.spawnAsync(ctx, "Canonical 컴포넌트 스캔 중...", func(c context.Context) {
		a.engine.Source().ResetComponentCache()
		idx, err := a.engine.Source().DiscoverComponents(c)
		if err != nil && idx == nil {
			a.setStatusError(fmt.Sprintf("컴포넌트 조회 실패: %v", err))
			return
		}
		a.state.mu.Lock()
		a.state.compIndex = idx
		if err != nil || idx.FromFallback {
			a.state.statusIsError = false
			a.state.statusIsWarn = true
			a.state.statusMessage = formatComponentFallbackWarning(idx, err)
		} else {
			a.state.statusIsError = false
			a.state.statusIsWarn = false
			a.state.statusMessage = fmt.Sprintf("✅ 컴포넌트 %d개 갱신 완료 (%s)", idx.Total(), idx.SourceLabel())
		}
		a.state.mu.Unlock()
		a.notifyRedraw()
	})
}

func formatComponentFallbackWarning(idx *registry.ComponentIndex, err error) string {
	reason := "원인 불명"
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		reason = strings.TrimSpace(err.Error())
	}
	return fmt.Sprintf("⚠ 컴포넌트 폴백 사용 [%s, %d개] — %s", idx.SourceLabel(), idx.Total(), reason)
}

func (a *App) loadComponentDetailAsync(ctx context.Context, kind, id string) {
	key := kind + ":" + id
	a.state.mu.RLock()
	if _, ok := a.state.compDetails[key]; ok {
		a.state.mu.RUnlock()
		return
	}
	a.state.mu.RUnlock()

	a.spawnAsync(ctx, fmt.Sprintf("'%s' 상세 정보 조회 중...", id), func(c context.Context) {
		src := a.engine.Source()
		det := ui.ComponentItem{Kind: kind, ID: id}
		if kind == "tool" {
			if spec, ok := a.engine.ReleaseClient().FetchSpec(c, id); ok && spec != nil {
				det.Release = spec
				det.Summary = spec.Description
				if det.Summary == "" {
					det.Summary = spec.Title
				}
				det.DocsURL = spec.DocsURL
			}
		}
		if det.Summary == "" {
			rel := src.ResolveComponentReadmeRel(c, kind, id)
			det.Summary = src.ExtractReadmeSummary(c, rel)
			det.DocsURL = a.cfg.RepoWebBaseURL + "/" + rel
		}
		a.state.mu.Lock()
		a.state.compDetails[key] = det
		a.state.mu.Unlock()
	})
}

func (a *App) runMaintenanceRefreshAsync(ctx context.Context) {
	a.spawnAsync(ctx, "자동완성 캐시 최신화 및 Diff 계산 중...", func(c context.Context) {
		summary, diffs, err := RefreshCacheWithDiff(c, a.cfg, a.engine)
		a.state.mu.Lock()
		if err != nil {
			a.state.maint.RefreshSummary = fmt.Sprintf("캐시 갱신 오류: %v", err)
			a.state.statusMessage = a.state.maint.RefreshSummary
			a.state.statusIsError = true
			a.state.statusIsWarn = false
		} else {
			a.state.maint.RefreshSummary = summary
			a.state.maint.DiffEntries = diffs
			a.state.statusMessage = "✅ " + summary
			a.state.statusIsError = false
			a.state.statusIsWarn = false
		}
		a.state.previewScroll = 0
		a.state.mu.Unlock()
	})
}

func (a *App) runMaintenanceRebuildDryRunAsync(ctx context.Context) {
	a.spawnAsync(ctx, "--rebuild --dry-run 보정 대상 분석 중...", func(c context.Context) {
		var buf bytes.Buffer
		runner := rebuild.NewRunner(a.engine, &buf)
		res := runner.RunAll(c, true)
		a.state.mu.Lock()
		a.state.maint.RebuildPreview = res.Logs
		a.state.previewScroll = 0
		a.state.statusMessage = fmt.Sprintf("✅ Rebuild Dry-Run 완료 (예정 보정: %d건)", res.TotalChanges())
		a.state.statusIsError = false
		a.state.statusIsWarn = false
		a.state.mu.Unlock()
	})
}

func (a *App) runMaintenanceSelfCheckAsync(ctx context.Context) {
	if a.selfUpdater == nil {
		return
	}
	a.spawnAsync(ctx, "GitHub Releases 최신 sciectl 버전 확인 중...", func(c context.Context) {
		info, err := a.selfUpdater.CheckLatest(c)
		a.state.mu.Lock()
		if err != nil {
			a.state.maint.SelfCheckStatus = fmt.Sprintf("최신 릴리스 확인 실패: %v", err)
			a.state.statusIsError = true
			a.state.statusIsWarn = false
		} else {
			a.state.maint.LatestVersion = info.LatestTag
			a.state.maint.SelfUpdatable = info.Updatable
			a.state.statusIsError = false
			a.state.statusIsWarn = false
			if info.Updatable {
				a.state.maint.SelfCheckStatus = fmt.Sprintf("⬆ 새 릴리스 사용 가능: %s -> %s", info.CurrentVersion, info.LatestTag)
			} else {
				a.state.maint.SelfCheckStatus = fmt.Sprintf("✓ 최신 버전 사용 중 (%s)", info.CurrentVersion)
			}
		}
		a.state.statusMessage = a.state.maint.SelfCheckStatus
		a.state.mu.Unlock()
	})
}

// modalLogWriter streams stdout/stderr bytes line-by-line into State.progressModal.Logs.
type modalLogWriter struct {
	app *App
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *modalLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	for {
		data := w.buf.Bytes()
		idx := bytes.IndexAny(data, "\n\r")
		if idx < 0 {
			break
		}
		line := strings.TrimRight(string(data[:idx]), "\r\n")
		w.buf.Next(idx + 1)
		w.pushLine(line)
	}
	return n, err
}

func (w *modalLogWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf.Len() > 0 {
		line := strings.TrimRight(w.buf.String(), "\r\n")
		w.buf.Reset()
		w.pushLine(line)
	}
}

func (w *modalLogWriter) pushLine(raw string) {
	clean := strings.TrimSpace(ansiEscapeRe.ReplaceAllString(raw, ""))
	if clean == "" {
		return
	}
	w.app.state.mu.Lock()
	w.app.state.progressModal.Logs = append(w.app.state.progressModal.Logs, clean)
	if len(w.app.state.progressModal.Logs) > 1000 {
		w.app.state.progressModal.Logs = w.app.state.progressModal.Logs[len(w.app.state.progressModal.Logs)-1000:]
	}
	w.app.state.progressModal.CurrentLabel = clean
	w.app.state.busyMessage = clean
	w.app.state.mu.Unlock()
	w.app.notifyRedraw()
}

// executePendingInModal runs install/update/remove/rebuild/self-update inside the TUI ModalProgress dialog.
// If sudo authentication is required and not currently cached, it opens ModalSudoPrompt first.
func (a *App) executePendingInModal(ctx context.Context) {
	a.state.mu.Lock()
	kind := a.state.pendingKind
	plan := a.state.pendingPlan
	recs := append([]manifest.InstalledRecord(nil), a.state.pendingRecs...)
	modal := a.state.txModal
	latest := a.state.maint.LatestVersion
	purgeData := a.state.confirmModal.ToggleEnabled && a.state.confirmModal.ToggleChecked
	a.state.mu.Unlock()

	isDryRun := isEffectiveDryRun(kind, modal.DryRun)
	title, _ := describePendingJob(kind, plan, recs, isDryRun)

	// If sudo password is genuinely required (non-dry-run privileged step & sudo -n true fails),
	// prompt for the password inside the TUI ModalSudoPrompt dialog before executing.
	if a.needsInteractiveSudo(ctx, kind, plan, recs, modal) {
		a.state.mu.Lock()
		zeroRunes(a.state.sudoPassword)
		a.state.sudoPassword = nil
		a.state.pendingPurgeData = purgeData
		a.state.confirmModal = ui.ConfirmModalState{}
		a.state.sudoModal = ui.SudoModalState{
			JobTitle: title,
		}
		a.state.activeModal = ui.ModalSudoPrompt
		a.state.mu.Unlock()
		a.notifyRedraw()
		return
	}

	a.state.mu.Lock()
	a.state.pendingKind = pendingNone
	a.state.pendingPurgeData = false
	a.state.confirmModal = ui.ConfirmModalState{}
	a.state.sudoModal = ui.SudoModalState{}
	a.state.mu.Unlock()

	a.launchPendingProgressModal(ctx, kind, plan, recs, modal, latest, purgeData)
}

func (a *App) cancelSudoPrompt() {
	a.state.mu.Lock()
	cancelFn := a.state.activeExecCancel
	verifying := a.state.sudoModal.Verifying
	zeroRunes(a.state.sudoPassword)
	a.state.sudoPassword = nil
	a.state.sudoModal = ui.SudoModalState{}
	a.state.confirmModal = ui.ConfirmModalState{}
	a.state.pendingKind = pendingNone
	a.state.pendingPurgeData = false
	a.state.activeExecCancel = nil
	a.state.activeModal = ui.ModalNone
	a.state.statusMessage = "sudo 인증이 취소되었습니다."
	a.state.statusIsError = false
	a.state.statusIsWarn = true
	a.state.mu.Unlock()
	if verifying && cancelFn != nil {
		cancelFn()
	}
	a.notifyRedraw()
}

func (a *App) submitSudoPassword(ctx context.Context) {
	a.state.mu.Lock()
	if a.state.sudoModal.Verifying {
		a.state.mu.Unlock()
		return
	}
	if len(a.state.sudoPassword) == 0 {
		a.state.sudoModal.ErrMessage = "비밀번호를 입력해 주세요."
		a.state.mu.Unlock()
		a.notifyRedraw()
		return
	}
	pwBytes := runesToNewlineBytes(a.state.sudoPassword)
	zeroRunes(a.state.sudoPassword)
	a.state.sudoPassword = nil

	authCtx, authCancel := context.WithTimeout(ctx, 15*time.Second)
	a.state.activeExecCancel = authCancel
	a.state.sudoModal.Verifying = true
	a.state.sudoModal.ErrMessage = ""
	a.state.mu.Unlock()
	a.notifyRedraw()

	authFn := a.sudoAuthFn
	if authFn == nil {
		authFn = verifySudoPassword
	}

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer authCancel()
		defer zeroBytes(pwBytes)

		err := authFn(authCtx, pwBytes)

		a.state.mu.Lock()
		// Ignore late result if user already cancelled/closed ModalSudoPrompt.
		if a.state.activeModal != ui.ModalSudoPrompt {
			a.state.mu.Unlock()
			return
		}
		a.state.activeExecCancel = nil
		a.state.sudoModal.Verifying = false
		if err != nil {
			a.state.sudoModal.ErrMessage = err.Error()
			a.state.mu.Unlock()
			a.notifyRedraw()
			return
		}

		kind := a.state.pendingKind
		plan := a.state.pendingPlan
		recs := append([]manifest.InstalledRecord(nil), a.state.pendingRecs...)
		modal := a.state.txModal
		latest := a.state.maint.LatestVersion
		purgeData := a.state.pendingPurgeData

		a.state.pendingKind = pendingNone
		a.state.pendingPurgeData = false
		a.state.confirmModal = ui.ConfirmModalState{}
		a.state.sudoModal = ui.SudoModalState{}
		a.state.mu.Unlock()

		a.launchPendingProgressModal(ctx, kind, plan, recs, modal, latest, purgeData)
	}()
}

func (a *App) launchPendingProgressModal(
	ctx context.Context,
	kind pendingExecKind,
	plan *catalog.TransactionPlan,
	recs []manifest.InstalledRecord,
	modal ui.TxModalState,
	latest string,
	purgeData bool,
) {
	isDryRun := isEffectiveDryRun(kind, modal.DryRun)
	title, totalItems := describePendingJob(kind, plan, recs, isDryRun)
	// Always enforce non-interactive sudo ("sudo -n") inside the TUI worker goroutine
	// so subprocesses never open /dev/tty or corrupt tcell rendering.
	execCtx, execCancel := context.WithCancel(manifest.WithNonInteractiveSudo(ctx))
	now := time.Now()

	a.state.mu.Lock()
	a.state.activeExecCancel = execCancel
	a.state.activeModal = ui.ModalProgress
	a.state.busyMessage = title + " 진행 중..."
	startLog := fmt.Sprintf("[%s] %s 시작", now.Format("15:04:05"), title)
	if kind == pendingInstalledRemove && purgeData {
		startLog = fmt.Sprintf("[%s] %s 시작 (--purge 데이터 삭제 포함)", now.Format("15:04:05"), title)
	}
	a.state.progressModal = ui.ProgressModalState{
		Title:        title,
		Active:       true,
		StartedAt:    now,
		CurrentLabel: "작업 준비 중...",
		Completed:    0,
		Total:        totalItems,
		Logs:         []string{startLog},
		AutoScroll:   true,
	}
	a.state.mu.Unlock()
	a.notifyRedraw()

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer execCancel()

		logW := &modalLogWriter{app: a}
		notices := tx.NewNoticeCollector()
		defer notices.Cleanup()

		execEng := tx.NewEngine(a.cfg, a.engine.Source(), a.engine.Store(), a.engine.ReleaseClient(), notices)
		execEng.Stdin = strings.NewReader("")
		execEng.Stdout = logW
		execEng.Stderr = logW

		var runErr error
		warnCount := 0
		switch kind {
		case pendingCatalogInstall, pendingComponentInstall:
			if plan != nil {
				only := make([]string, 0, 8)
				for i, stepName := range tx.AllSteps {
					if modal.StepEnabled[i] {
						only = append(only, stepName)
					}
				}
				runErr = execEng.ExecutePipeline(execCtx, plan, tx.PipelineOptions{
					TargetScope:        modal.TargetScope,
					TargetUser:         modal.TargetUser,
					OnlySteps:          only,
					IncludeDefaultOpts: modal.StepEnabled[3],
					ForceOverwrite:     modal.ForceOverwrite,
					AutoYes:            true,
					DryRun:             modal.DryRun,
				})
			}
		case pendingInstalledUpdate:
			for i, rec := range recs {
				if execCtx.Err() != nil {
					runErr = execCtx.Err()
					break
				}
				a.setProgressStep(i, len(recs), fmt.Sprintf("[%d/%d] %s 업데이트 중...", i+1, len(recs), rec.RecID))
				if err := execEng.UpdateRecords(execCtx, []manifest.InstalledRecord{rec}, modal.ForceOverwrite, true, modal.DryRun); err != nil && runErr == nil {
					runErr = err
				}
				if !modal.DryRun {
					a.syncInstalledState(execCtx, []string{rec.MetaFile}, true)
				}
				a.setProgressStep(i+1, len(recs), fmt.Sprintf("[%d/%d] %s 처리 완료", i+1, len(recs), rec.RecID))
			}
		case pendingInstalledRemove:
			for i, rec := range recs {
				if execCtx.Err() != nil {
					runErr = execCtx.Err()
					break
				}
				a.setProgressStep(i, len(recs), fmt.Sprintf("[%d/%d] %s 제거 중...", i+1, len(recs), rec.RecID))
				if err := execEng.RemoveRecordsWithOptions(execCtx, []manifest.InstalledRecord{rec}, tx.RemoveOptions{DryRun: modal.DryRun, Purge: purgeData}); err != nil && runErr == nil {
					runErr = err
				}
				if !modal.DryRun {
					a.syncInstalledState(execCtx, []string{rec.MetaFile}, true)
				}
				a.setProgressStep(i+1, len(recs), fmt.Sprintf("[%d/%d] %s 처리 완료", i+1, len(recs), rec.RecID))
			}
		case pendingRebuildApply:
			runner := rebuild.NewRunner(execEng, logW)
			res := runner.RunAllWithProgress(execCtx, false, func(completed, total int, label string) {
				a.setProgressStep(completed, total, label)
			})
			warnCount = res.WarningCount
			if execCtx.Err() != nil {
				runErr = execCtx.Err()
			} else if res.ErrorCount > 0 {
				runErr = fmt.Errorf("보정 체인 실행 중 오류 %d건, 경고 %d건이 발생했습니다", res.ErrorCount, res.WarningCount)
			}
		case pendingSelfUpdate:
			if latest != "" {
				updater := selfupdate.NewUpdater(a.cfg, a.engine.ReleaseClient(), a.engine.Store(), execEng, logW)
				runErr = updater.ApplyTag(execCtx, latest)
			}
		}

		notices.Announce(logW)
		logW.Flush()

		if !isDryRun && execCtx.Err() == nil {
			a.syncInstalledState(execCtx, nil, false)
		}

		finTS := time.Now()
		a.state.mu.Lock()
		a.state.activeExecCancel = nil
		a.state.progressModal.Active = false
		a.state.progressModal.FinishedAt = finTS
		a.state.progressModal.WarningCount = warnCount
		if runErr != nil {
			a.state.progressModal.Success = false
			a.state.progressModal.ErrMessage = runErr.Error()
			a.state.progressModal.CurrentLabel = fmt.Sprintf("실패: %v", runErr)
			a.state.statusMessage = fmt.Sprintf("❌ %s 오류: %v", title, runErr)
			a.state.statusIsError = true
			a.state.statusIsWarn = false
		} else if warnCount > 0 {
			a.state.progressModal.Success = true
			a.state.progressModal.CurrentLabel = fmt.Sprintf("경고 %d건과 함께 완료되었습니다. 로그를 확인해 주세요.", warnCount)
			a.state.statusMessage = fmt.Sprintf("⚠️ %s 완료 (경고 %d건)", title, warnCount)
			a.state.statusIsError = false
			a.state.statusIsWarn = true
		} else {
			a.state.progressModal.Success = true
			a.state.progressModal.CurrentLabel = "모든 작업이 정상 완료되었습니다."
			a.state.statusMessage = fmt.Sprintf("✅ %s 완료", title)
			a.state.statusIsError = false
			a.state.statusIsWarn = false
		}
		if a.state.loadingCount == 0 {
			a.state.busyMessage = ""
		}
		a.state.mu.Unlock()
		a.notifyRedraw()

		// Persist scope preference
		a.saveSettingsScope(modal.TargetScope)
	}()
}

func (a *App) setProgressStep(completed, total int, label string) {
	a.state.mu.Lock()
	a.state.progressModal.Completed = completed
	a.state.progressModal.Total = total
	a.state.progressModal.CurrentLabel = label
	a.state.busyMessage = label
	a.state.mu.Unlock()
	a.notifyRedraw()
}

func describePendingJob(kind pendingExecKind, plan *catalog.TransactionPlan, recs []manifest.InstalledRecord, dryRun bool) (string, int) {
	suffix := ""
	if dryRun {
		suffix = " (Dry-Run)"
	}
	switch kind {
	case pendingCatalogInstall:
		n := 0
		if plan != nil {
			n = len(plan.Tools) + len(plan.Installers) + len(plan.Commands) + len(plan.SSHKeys)
		}
		return "카탈로그 설치" + suffix, n
	case pendingComponentInstall:
		n := 0
		if plan != nil {
			n = len(plan.Tools) + len(plan.Installers) + len(plan.Commands) + len(plan.SSHKeys)
		}
		return "컴포넌트 설치" + suffix, n
	case pendingInstalledUpdate:
		return fmt.Sprintf("설치 항목 업데이트 (%d개)%s", len(recs), suffix), len(recs)
	case pendingInstalledRemove:
		return fmt.Sprintf("설치 항목 제거 (%d개)%s", len(recs), suffix), len(recs)
	case pendingRebuildApply:
		return "환경 보정 체인 (--rebuild)", 3
	case pendingSelfUpdate:
		return "sciectl 자가 업데이트", 0
	default:
		return "트랜잭션 실행" + suffix, 0
	}
}

func isEffectiveDryRun(kind pendingExecKind, dryRun bool) bool {
	if kind == pendingRebuildApply || kind == pendingSelfUpdate {
		return false
	}
	return dryRun
}

func (a *App) needsInteractiveSudo(ctx context.Context, kind pendingExecKind, plan *catalog.TransactionPlan, recs []manifest.InstalledRecord, modal ui.TxModalState) bool {
	if isEffectiveDryRun(kind, modal.DryRun) || a.cfg.TargetOS == "darwin" || os.Geteuid() == 0 {
		return false
	}
	need := false
	switch kind {
	case pendingCatalogInstall, pendingComponentInstall:
		if modal.TargetScope == "global" {
			need = true
		} else if plan != nil {
			if (modal.StepEnabled[0] && len(plan.SudoersCmds) > 0) ||
				(modal.StepEnabled[1] && len(plan.RemovePkgs) > 0) ||
				(modal.StepEnabled[2] && len(plan.InstallPkgs) > 0) {
				need = true
			}
		}
	case pendingInstalledUpdate, pendingInstalledRemove:
		for _, r := range recs {
			if r.Scope == "global" {
				need = true
				break
			}
		}
	case pendingRebuildApply:
		need = rebuild.NeedsSudo(ctx, a.engine)
	case pendingSelfUpdate:
		if a.selfUpdater != nil && a.selfUpdater.NeedsSudo() {
			need = true
		}
	}
	if !need {
		return false
	}
	if a.sudoCheckFn != nil {
		return a.sudoCheckFn(ctx)
	}
	if _, err := exec.LookPath("sudo"); err != nil {
		return false
	}
	// If passwordless sudo or cached timestamp is already valid, stay inside TUI without prompting.
	return exec.CommandContext(ctx, "sudo", "-n", "true").Run() != nil
}

func verifySudoPassword(ctx context.Context, pwWithNewline []byte) error {
	if _, err := exec.LookPath("sudo"); err != nil {
		return fmt.Errorf("sudo 명령을 찾을 수 없습니다: %w", err)
	}
	cmd := exec.CommandContext(ctx, "sudo", "-S", "-p", "", "-v")
	cmd.Stdin = bytes.NewReader(pwWithNewline)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("인증 시간이 초과되었거나 취소되었습니다")
		}
		detail := strings.TrimSpace(errBuf.String())
		if detail != "" {
			if lines := strings.Split(detail, "\n"); len(lines) > 0 {
				return fmt.Errorf("비밀번호가 올바르지 않습니다 (%s)", strings.TrimSpace(lines[len(lines)-1]))
			}
		}
		return fmt.Errorf("비밀번호가 올바르지 않거나 권한이 없습니다")
	}
	return nil
}

func runesToNewlineBytes(runes []rune) []byte {
	size := 1 // trailing '\n'
	for _, r := range runes {
		size += utf8.RuneLen(r)
	}
	out := make([]byte, 0, size)
	var tmp [utf8.UTFMax]byte
	for _, r := range runes {
		n := utf8.EncodeRune(tmp[:], r)
		out = append(out, tmp[:n]...)
	}
	out = append(out, '\n')
	return out
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func zeroRunes(r []rune) {
	for i := range r {
		r[i] = 0
	}
}

func (a *App) setStatus(msg string) {
	a.state.mu.Lock()
	a.state.statusMessage = msg
	a.state.statusIsError = false
	a.state.statusIsWarn = false
	a.state.mu.Unlock()
}

func (a *App) setStatusError(msg string) {
	a.state.mu.Lock()
	a.state.statusMessage = msg
	a.state.statusIsError = true
	a.state.statusIsWarn = false
	a.state.mu.Unlock()
}

func (a *App) saveSettingsScope(scope string) {
	if strings.TrimSpace(a.cfg.SettingsFilePath()) == "" {
		return
	}
	a.state.mu.RLock()
	ratio := a.state.splitRatio
	a.state.mu.RUnlock()
	a.cfg.Settings.DefaultScope = scope
	a.cfg.Settings.SplitRatio = ratio
	if saveErr := config.SaveSettings(a.cfg.SettingsFilePath(), a.cfg.Settings); saveErr != nil {
		a.setStatusError(fmt.Sprintf("설정 저장 경고: %v", saveErr))
	}
}

func (a *App) collectSelectedInstalled() []manifest.InstalledRecord {
	a.state.mu.RLock()
	defer a.state.mu.RUnlock()
	items := a.state.filteredInstalledLocked()
	out := make([]manifest.InstalledRecord, 0)
	for _, it := range items {
		if it.Checked {
			out = append(out, it.Record)
		}
	}
	if len(out) == 0 && len(items) > 0 {
		cur := clampCursor(a.state.installedCursor, len(items))
		out = append(out, items[cur].Record)
	}
	return out
}
