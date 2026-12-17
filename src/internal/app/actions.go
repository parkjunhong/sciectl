package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/rebuild"
	"github.com/parkjunhong/sciectl/src/internal/tx"
	"github.com/parkjunhong/sciectl/src/internal/ui"
)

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

	// Refresh canonical 4 component cache files
	if compIdx, compErr := src.DiscoverComponents(ctx); compErr == nil && compIdx != nil {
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

	// Compute LCS-based line diff for clean git-style unified diff output.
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

func (a *App) spawnAsync(ctx context.Context, fn func(context.Context)) {
	a.state.mu.Lock()
	a.state.loadingCount++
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
			a.state.mu.Unlock()
			a.notifyRedraw()
		}()
		fn(ctx)
	}()
}

func (a *App) loadInstalledAsync(ctx context.Context, checkRemote bool) {
	a.spawnAsync(ctx, func(c context.Context) {
		a.engine.SyncLegacyManifests(c)
		recs := a.engine.Store().ListInstalled("all")
		a.state.mu.Lock()
		a.state.allInstalled = recs
		if checkRemote {
			a.state.checkingVersions = true
		}
		a.state.mu.Unlock()
		a.notifyRedraw()

		if !checkRemote || len(recs) == 0 {
			return
		}
		_, statusMap := a.engine.CheckRecordsUpdateStatus(c, recs, nil)
		a.state.mu.Lock()
		a.state.updateStatuses = statusMap
		a.state.checkingVersions = false
		a.state.statusMessage = fmt.Sprintf("설치 항목 %d개 원격 버전 확인 완료", len(recs))
		a.state.mu.Unlock()
	})
}

func (a *App) loadCatalogsAsync(ctx context.Context) {
	a.spawnAsync(ctx, func(c context.Context) {
		idx, err := catalog.LoadIndex(c, a.engine.Source())
		if err != nil {
			a.setStatus(fmt.Sprintf("카탈로그 로드 실패: %v", err))
			return
		}
		a.state.mu.Lock()
		a.state.catalogIndex = idx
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

	a.spawnAsync(ctx, func(c context.Context) {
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
	a.spawnAsync(ctx, func(c context.Context) {
		idx, err := a.engine.Source().DiscoverComponents(c)
		if err != nil && idx == nil {
			a.setStatus(fmt.Sprintf("컴포넌트 조회 실패: %v", err))
			return
		}
		a.state.mu.Lock()
		a.state.compIndex = idx
		a.state.mu.Unlock()
		a.notifyRedraw()
	})
}

func (a *App) loadComponentDetailAsync(ctx context.Context, kind, id string) {
	key := kind + ":" + id
	a.state.mu.RLock()
	if _, ok := a.state.compDetails[key]; ok {
		a.state.mu.RUnlock()
		return
	}
	a.state.mu.RUnlock()

	a.spawnAsync(ctx, func(c context.Context) {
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
	a.spawnAsync(ctx, func(c context.Context) {
		summary, diffs, err := RefreshCacheWithDiff(c, a.cfg, a.engine)
		a.state.mu.Lock()
		if err != nil {
			a.state.maint.RefreshSummary = fmt.Sprintf("캐시 갱신 오류: %v", err)
			a.state.statusMessage = a.state.maint.RefreshSummary
		} else {
			a.state.maint.RefreshSummary = summary
			a.state.maint.DiffEntries = diffs
			a.state.statusMessage = summary
		}
		a.state.previewScroll = 0
		a.state.mu.Unlock()
	})
}

func (a *App) runMaintenanceRebuildDryRunAsync(ctx context.Context) {
	a.spawnAsync(ctx, func(c context.Context) {
		var buf bytes.Buffer
		runner := rebuild.NewRunner(a.engine, &buf)
		res := runner.RunAll(c, true)
		a.state.mu.Lock()
		a.state.maint.RebuildPreview = res.Logs
		a.state.previewScroll = 0
		a.state.statusMessage = fmt.Sprintf("Rebuild Dry-Run 완료 (예정 보정: %d건)", res.TotalChanges())
		a.state.mu.Unlock()
	})
}

func (a *App) runMaintenanceSelfCheckAsync(ctx context.Context) {
	if a.selfUpdater == nil {
		return
	}
	a.spawnAsync(ctx, func(c context.Context) {
		info, err := a.selfUpdater.CheckLatest(c)
		a.state.mu.Lock()
		if err != nil {
			a.state.maint.SelfCheckStatus = fmt.Sprintf("최신 릴리스 확인 실패: %v", err)
		} else {
			a.state.maint.LatestVersion = info.LatestTag
			a.state.maint.SelfUpdatable = info.Updatable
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

func (a *App) setStatus(msg string) {
	a.state.mu.Lock()
	a.state.statusMessage = msg
	a.state.mu.Unlock()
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
