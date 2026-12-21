package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/tx"
)

func runUpdateCommand(ctx context.Context, eng *tx.Engine, inv *Invocation) error {
	eng.SyncLegacyManifests(ctx)
	targets, err := resolveManageTargets(ctx, eng, inv, "update")
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		writeOutLine(" - [💡] 업데이트할 대상이 없습니다.")
		return nil
	}
	return eng.UpdateRecords(ctx, targets, inv.Force, inv.Yes, inv.DryRun)
}

func runRemoveCommand(ctx context.Context, eng *tx.Engine, inv *Invocation) error {
	eng.SyncLegacyManifests(ctx)
	targets, err := resolveManageTargets(ctx, eng, inv, "remove")
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		writeOutLine(" - [💡] 제거할 대상이 없습니다.")
		return nil
	}
	purge := inv.Purge
	purgeTargets := make([]manifest.InstalledRecord, 0)
	for _, r := range targets {
		if r.RecType == "tool" && r.PurgeSupported {
			purgeTargets = append(purgeTargets, r)
		}
	}
	if !inv.DryRun && !inv.Yes {
		writeOutLine("")
		writeOutLine(fmt.Sprintf("다음 %d개 항목을 제거합니다:", len(targets)))
		for _, r := range targets {
			writeOutLine(fmt.Sprintf(" - [%s] %s (%s, %s)", r.RecType, r.RecID, r.Scope, r.PrimaryPath))
		}
		if !eng.PromptYesNo("정말 제거하시겠습니까? (y/N): ") {
			writeOutLine(" - 제거를 취소했습니다.")
			return nil
		}
		if !purge && len(purgeTargets) > 0 {
			writeOutLine("")
			writeOutLine("다음 도구는 자체 생성한 데이터/설정 정리(--purge)를 지원합니다:")
			for _, r := range purgeTargets {
				if r.PurgeSummary != "" {
					writeOutLine(fmt.Sprintf(" - %s: %s", r.RecID, r.PurgeSummary))
				} else {
					writeOutLine(fmt.Sprintf(" - %s", r.RecID))
				}
			}
			purge = eng.PromptYesNo("도구가 생성한 데이터/설정도 함께 삭제(--purge)하시겠습니까? (y/N): ")
		}
	}
	return eng.RemoveRecordsWithOptions(ctx, targets, tx.RemoveOptions{DryRun: inv.DryRun, Purge: purge})
}

func resolveManageTargets(ctx context.Context, eng *tx.Engine, inv *Invocation, mode string) ([]manifest.InstalledRecord, error) {
	scopeFilter := inv.Target
	if scopeFilter == "" {
		scopeFilter = "all"
	}
	installed := eng.Store().ListInstalled(scopeFilter)
	if len(installed) == 0 {
		return nil, nil
	}

	hasFilter := len(inv.Catalogs) > 0 || len(inv.Tools) > 0 || len(inv.SSHKeys) > 0
	if !hasFilter {
		if inv.DryRun {
			return manifest.SortInstalledRecords("id", installed)
		}
		return interactiveSelectInstalled(ctx, eng, installed, mode)
	}

	reqTools := make(map[string]bool)
	reqKeys := make(map[string]bool)
	if len(inv.Catalogs) > 0 {
		idx, err := catalog.LoadIndex(ctx, eng.Source())
		if err != nil {
			return nil, err
		}
		plan := catalog.NewTransactionPlan()
		for _, cid := range inv.Catalogs {
			if err := catalog.Resolve(ctx, eng.Source(), idx, plan, cid); err != nil {
				return nil, err
			}
		}
		for _, t := range plan.Tools {
			reqTools[t] = true
			reqTools[path.Base(t)] = true
		}
		for _, k := range plan.SSHKeys {
			reqKeys[strings.TrimSuffix(k, ".pub")] = true
		}
	}
	for _, t := range inv.Tools {
		reqTools[t] = true
		reqTools[path.Base(t)] = true
	}
	for _, k := range inv.SSHKeys {
		reqKeys[strings.TrimSuffix(k, ".pub")] = true
	}

	matched := make([]manifest.InstalledRecord, 0)
	for _, rec := range installed {
		if rec.RecType == "tool" && (reqTools[rec.RecID] || reqTools[rec.Name]) {
			matched = append(matched, rec)
		} else if rec.RecType == "ssh-key" && reqKeys[rec.RecID] {
			matched = append(matched, rec)
		}
	}
	return manifest.SortInstalledRecords("id", matched)
}

func interactiveSelectInstalled(ctx context.Context, eng *tx.Engine, raw []manifest.InstalledRecord, mode string) ([]manifest.InstalledRecord, error) {
	sorted, err := manifest.SortInstalledRecords("id", raw)
	if err != nil {
		return nil, err
	}

	selectable := make([]manifest.InstalledRecord, 0, len(sorted))
	displayRows := make([][7]string, 0, len(sorted))

	if mode == "update" {
		spinner := NewStepSpinner()
		spinner.Start(fmt.Sprintf("원격 저장소 최신 버전 확인 중 (총 %d개)", len(sorted)))
		ok, statusMap := eng.CheckRecordsUpdateStatus(ctx, sorted, func(done, total int) {
			spinner.UpdateProgress(fmt.Sprintf("%d/%d, %d%%", done, total, done*100/total))
		})
		spinner.StopClear()
		if !ok {
			return nil, fmt.Errorf("원격 저장소에 연결할 수 없어 업데이트 여부를 확인할 수 없습니다")
		}

		upToDate := make([][7]string, 0)
		unknown := make([][7]string, 0)
		idx := 1
		for _, rec := range sorted {
			st := statusMap[rec.MetaFile]
			switch st.Status {
			case "updatable":
				rem := st.RemoteVer
				if rem == "" {
					rem = "latest"
				}
				displayRows = append(displayRows, [7]string{
					fmt.Sprintf("%3d)", idx), rec.RecType, rec.RecID, rec.Scope,
					fmt.Sprintf("%s -> %s", rec.Version, rem), rec.UpdatedAt, rec.PrimaryPath,
				})
				selectable = append(selectable, rec)
				idx++
			case "up-to-date":
				upToDate = append(upToDate, [7]string{"  - ", rec.RecType, rec.RecID, rec.Scope, rec.Version, rec.UpdatedAt, rec.PrimaryPath})
			default:
				v := rec.Version
				if st.FailReason != "" {
					v = fmt.Sprintf("%s (%s)", rec.Version, st.FailReason)
				}
				unknown = append(unknown, [7]string{"  ? ", rec.RecType, rec.RecID, rec.Scope, v, rec.UpdatedAt, rec.PrimaryPath})
			}
		}
		if len(upToDate) > 0 {
			printDynamicInstalledTable(os.Stderr, fmt.Sprintf("✅ 최신 버전 (%d개)", len(upToDate)), upToDate)
		}
		if len(unknown) > 0 {
			printDynamicInstalledTable(os.Stderr, fmt.Sprintf("⚠️  버전 확인 실패 (%d개)", len(unknown)), unknown)
		}
		if len(selectable) == 0 {
			writeErrLine(fmt.Sprintf(" - [💡] 모든 설치 항목(%d개)이 이미 최신 버전입니다.", len(sorted)))
			return nil, nil
		}
		printDynamicInstalledTable(os.Stderr, fmt.Sprintf("🔄 업데이트 가능 목록 (%d개) - [업데이트 대상 선택]", len(selectable)), displayRows)
	} else {
		for idx, rec := range sorted {
			selectable = append(selectable, rec)
			displayRows = append(displayRows, [7]string{
				fmt.Sprintf("%3d)", idx+1), rec.RecType, rec.RecID, rec.Scope, rec.Version, rec.UpdatedAt, rec.PrimaryPath,
			})
		}
		printDynamicInstalledTable(os.Stderr, fmt.Sprintf("📦 현재 설치된 관리 대상 목록 (%d개) - [제거 대상 선택]", len(selectable)), displayRows)
	}

	actionLabel := "업데이트"
	if mode == "remove" {
		actionLabel = "제거"
	}
	writeOut(fmt.Sprintf("%s할 항목 번호를 입력하세요 (예: 1,3 / 1-4 / all / q:취소): ", actionLabel))
	reader := bufio.NewReader(os.Stdin)
	line, readErr := reader.ReadString('\n')
	if readErr != nil && len(line) == 0 {
		return nil, nil
	}
	ans := strings.TrimSpace(line)
	if ans == "" || strings.EqualFold(ans, "q") {
		return nil, nil
	}
	indices, parseErr := parseNumberSelection(ans, len(selectable))
	if parseErr != nil {
		return nil, parseErr
	}
	chosen := make([]manifest.InstalledRecord, 0, len(indices))
	for _, i := range indices {
		chosen = append(chosen, selectable[i])
	}
	return chosen, nil
}
