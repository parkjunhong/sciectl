package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/tx"
)

func runInstallCommand(ctx context.Context, eng *tx.Engine, inv *Invocation) error {
	plan := catalog.NewTransactionPlan()

	hasTargets := len(inv.Catalogs) > 0 || len(inv.Tools) > 0 || len(inv.Installers) > 0 || len(inv.Commands) > 0 || len(inv.SSHKeys) > 0
	if !hasTargets {
		// Legacy numbered interactive fallback (--no-tui)
		idx, err := catalog.LoadIndex(ctx, eng.Source())
		if err != nil {
			return err
		}
		ok, err := interactiveSelectCatalogs(ctx, eng, idx, plan)
		if err != nil {
			return err
		}
		if !ok {
			writeOutLine(" - 설치를 취소했습니다.")
			return nil
		}
	} else {
		if len(inv.Catalogs) > 0 {
			idx, err := catalog.LoadIndex(ctx, eng.Source())
			if err != nil {
				return err
			}
			for _, cid := range inv.Catalogs {
				if err := catalog.Resolve(ctx, eng.Source(), idx, plan, cid); err != nil {
					return err
				}
			}
		}
		for _, t := range inv.Tools {
			plan.AddItems("tool", t)
		}
		for _, inst := range inv.Installers {
			plan.AddItems("installer", inst)
		}
		for _, c := range inv.Commands {
			plan.AddItems("command", c)
		}
		for _, k := range inv.SSHKeys {
			plan.AddItems("ssh_key", k)
		}
	}

	includeDefaultOpts := inv.All || (!inv.NoDefaultOpts && len(plan.Catalogs) > 0)
	targetScope := inv.Target
	if targetScope == "" {
		targetScope = "local"
	}
	targetUser := inv.User
	if targetUser == "" {
		targetUser = tx.DefaultUser()
	}

	return eng.ExecutePipeline(ctx, plan, tx.PipelineOptions{
		TargetScope:        targetScope,
		TargetUser:         targetUser,
		OnlySteps:          inv.OnlySteps,
		SkipSteps:          inv.SkipSteps,
		IncludeDefaultOpts: includeDefaultOpts,
		ForceOverwrite:     inv.Force,
		AutoYes:            inv.Yes,
		DryRun:             inv.DryRun,
	})
}

func interactiveSelectCatalogs(ctx context.Context, eng *tx.Engine, idx *catalog.Index, plan *catalog.TransactionPlan) (bool, error) {
	list := idx.List()
	if len(list) == 0 {
		return false, fmt.Errorf("사용 가능한 카탈로그가 없습니다")
	}
	printCatalogTable(os.Stdout, idx)
	writeOut("설치할 카탈로그 번호를 입력하세요 (콤마/범위 예: 1,3 또는 1-3, q:취소): ")
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false, nil
	}
	ans := strings.TrimSpace(line)
	if ans == "" || strings.EqualFold(ans, "q") {
		return false, nil
	}
	indices, parseErr := parseNumberSelection(ans, len(list))
	if parseErr != nil {
		return false, parseErr
	}
	if len(indices) == 0 {
		return false, nil
	}
	for _, i := range indices {
		if err := catalog.Resolve(ctx, eng.Source(), idx, plan, list[i].ID); err != nil {
			return false, err
		}
	}
	return true, nil
}

func parseNumberSelection(raw string, maxN int) ([]int, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.EqualFold(trimmed, "all") {
		all := make([]int, maxN)
		for i := 0; i < maxN; i++ {
			all[i] = i
		}
		return all, nil
	}
	seen := make(map[int]bool)
	out := make([]int, 0)
	for _, part := range strings.Split(trimmed, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if strings.Contains(p, "-") {
			bounds := strings.SplitN(p, "-", 2)
			s, err1 := strconv.Atoi(strings.TrimSpace(bounds[0]))
			e, err2 := strconv.Atoi(strings.TrimSpace(bounds[1]))
			if err1 != nil || err2 != nil || s < 1 || e < s || e > maxN {
				return nil, fmt.Errorf("잘못된 범위 선택입니다: '%s' (1-%d)", p, maxN)
			}
			for n := s; n <= e; n++ {
				if !seen[n-1] {
					seen[n-1] = true
					out = append(out, n-1)
				}
			}
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > maxN {
			return nil, fmt.Errorf("잘못된 번호 선택입니다: '%s' (1-%d)", p, maxN)
		}
		if !seen[n-1] {
			seen[n-1] = true
			out = append(out, n-1)
		}
	}
	return out, nil
}

func writeOut(s string) {
	if _, err := fmt.Fprint(os.Stdout, s); err != nil {
		return
	}
}

func writeOutLine(s string) {
	if _, err := fmt.Fprintln(os.Stdout, s); err != nil {
		return
	}
}

func writeErrLine(s string) {
	if _, err := fmt.Fprintln(os.Stderr, s); err != nil {
		return
	}
}
