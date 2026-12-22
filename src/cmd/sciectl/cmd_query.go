package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/tx"
	"github.com/parkjunhong/sciectl/src/internal/ui"
)

func runListCommand(ctx context.Context, eng *tx.Engine, inv *Invocation) error {
	if inv.Installed {
		return runListInstalled(ctx, eng, inv)
	}

	listType := inv.ListType
	if listType == "" {
		listType = "catalogs"
	}
	switch listType {
	case "all", "catalogs", "tools", "tool", "installers", "commands", "keys":
	default:
		return fmt.Errorf("알 수 없는 '--type' 값입니다: '%s' (허용값: all, catalogs, tools, installers, commands, keys)", listType)
	}

	if listType == "catalogs" || listType == "all" {
		idx, err := catalog.LoadIndex(ctx, eng.Source())
		if err != nil {
			return err
		}
		writeOutLine("📦 [카탈로그(Catalog) 목록]")
		printCatalogTable(os.Stdout, idx)
	}

	var compIdxLoaded bool
	var compIdxErr error
	compIdx, compIdxErr := eng.Source().DiscoverComponents(ctx)
	if compIdx != nil {
		compIdxLoaded = true
	}
	if listType != "catalogs" && compIdxLoaded && (compIdx.FromFallback || compIdxErr != nil) {
		reason := "원인 불명"
		if compIdxErr != nil && strings.TrimSpace(compIdxErr.Error()) != "" {
			reason = strings.TrimSpace(compIdxErr.Error())
		}
		fmt.Fprintf(os.Stderr, "[경고] 컴포넌트 폴백 목록 사용 [%s, %d개]: %s\n", compIdx.SourceLabel(), compIdx.Total(), reason)
	}

	if listType == "tools" || listType == "tool" || listType == "all" {
		writeOutLine("🛠️  [커스텀 CLI 도구(Tools) 목록]")
		if compIdxLoaded {
			for _, tid := range compIdx.Tools {
				parts := strings.SplitN(tid, "/", 2)
				disp := tid + "/" + path.Base(tid)
				if len(parts) == 2 && compIdx.ExternalTools[tid] {
					disp = fmt.Sprintf("%s/%s/%s.release [external]", parts[0], parts[1], parts[1])
				}
				writeOutLine(fmt.Sprintf("  - %-32s (%s)", tid, disp))
			}
		} else if compIdxErr != nil {
			return compIdxErr
		}
		writeOutLine("")
	}

	if listType == "installers" || listType == "all" {
		writeOutLine("🛠️  [소프트웨어 인스톨러(Installers) 목록]")
		if compIdxLoaded {
			for _, inst := range compIdx.Installers {
				writeOutLine(fmt.Sprintf("  - %-28s (%s)", inst, eng.Source().ResolveInstallerPath(inst)))
			}
		}
		writeOutLine("")
	}

	if listType == "commands" || listType == "all" {
		writeOutLine("⚡ [사후 실행 명령어(Commands) 목록]")
		if compIdxLoaded {
			for _, cmd := range compIdx.Commands {
				writeOutLine(fmt.Sprintf("  - %-28s (%s)", cmd, eng.Source().ResolveCommandPath(cmd)))
			}
		}
		writeOutLine("")
	}

	if listType == "keys" || listType == "all" {
		writeOutLine("🔑 [SSH RSA 공개키(Keys) 목록]")
		for _, k := range eng.Source().ListKnownKeys(ctx) {
			writeOutLine(fmt.Sprintf("  - %-24s (env/keys/%s/%s.pub)", k, k, k))
		}
		writeOutLine("")
	}
	return nil
}

func runListInstalled(ctx context.Context, eng *tx.Engine, inv *Invocation) error {
	eng.SyncLegacyManifests(ctx)

	listType := inv.ListType
	if listType == "" {
		listType = "all"
	}
	switch listType {
	case "all", "tools", "tool", "keys", "key":
	default:
		return fmt.Errorf("'--installed'와 함께 사용할 수 없는 '--type' 값입니다: '%s' (허용값: all, tools, keys)", listType)
	}

	scopeFilter := inv.Target
	if scopeFilter == "" {
		scopeFilter = "all"
	}
	orderBy := inv.OrderBy
	if orderBy == "" {
		orderBy = "id"
	}

	hasFilter := len(inv.Tools) > 0 || len(inv.SSHKeys) > 0
	matched := make([]manifest.InstalledRecord, 0)
	for _, rec := range eng.Store().ListInstalled(scopeFilter) {
		if (listType == "tools" || listType == "tool") && rec.RecType != "tool" {
			continue
		}
		if (listType == "keys" || listType == "key") && rec.RecType != "ssh-key" {
			continue
		}
		if hasFilter {
			if rec.RecType == "tool" {
				found := false
				for _, rt := range inv.Tools {
					if rec.RecID == rt || rec.Name == path.Base(rt) {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			} else if rec.RecType == "ssh-key" {
				found := false
				for _, rk := range inv.SSHKeys {
					if rec.RecID == rk {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			}
		}
		matched = append(matched, rec)
	}

	if len(matched) == 0 {
		writeOutLine(" - [💡] 조건에 해당하는 설치된 도구 또는 등록된 SSH 공개키가 없습니다.")
		return nil
	}

	sorted, err := manifest.SortInstalledRecords(orderBy, matched)
	if err != nil {
		return err
	}
	rows := make([][7]string, 0, len(sorted))
	for i, r := range sorted {
		rows = append(rows, [7]string{
			fmt.Sprintf("%3d)", i+1), r.RecType, r.RecID, r.Scope, r.Version, r.UpdatedAt, r.PrimaryPath,
		})
	}
	printDynamicInstalledTable(os.Stdout, fmt.Sprintf("📦 [설치된 관리 대상 현황 (총 %d개)]", len(rows)), rows)
	return nil
}

func runInfoCommand(ctx context.Context, eng *tx.Engine, inv *Invocation) error {
	src := eng.Source()
	cfg := eng.Config()

	if len(inv.Catalogs) > 0 {
		idx, err := catalog.LoadIndex(ctx, src)
		if err != nil {
			return err
		}
		plan := catalog.NewTransactionPlan()
		for _, cid := range inv.Catalogs {
			if err := catalog.Resolve(ctx, src, idx, plan, cid); err != nil {
				return err
			}
		}

		sep := strings.Repeat("=", 80)
		writeOutLine("")
		writeOutLine(sep)
		writeOutLine(fmt.Sprintf("📦 카탈로그 상세 정보 (적용 순서: %s)", strings.Join(plan.Catalogs, " ")))
		for _, cid := range plan.Catalogs {
			if m, ok := idx.Items[cid]; ok && m.Title != "" {
				writeOutLine(fmt.Sprintf("   - %-34s : %s", cid, m.Description))
			}
		}
		writeOutLine(sep)
		writeOutLine(fmt.Sprintf(" 🗑️  [삭제할 OS 패키지 (%d)]      : %s", len(plan.RemovePkgs), joinOrNoneCLI(plan.RemovePkgs)))
		writeOutLine(fmt.Sprintf(" 📥 [설치할 OS 패키지 (%d)]      : %s", len(plan.InstallPkgs), joinOrNoneCLI(plan.InstallPkgs)))
		writeOutLine(fmt.Sprintf(" 🔐 [Sudoers NOPASSWD (%d)]     : %s", len(plan.SudoersCmds), joinOrNoneCLI(plan.SudoersCmds)))

		writeOutLine(fmt.Sprintf(" 🚀 [소프트웨어 인스톨러 (%d)]   :", len(plan.Installers)))
		if len(plan.Installers) == 0 {
			writeOutLine("      - 없음")
		} else {
			for _, inst := range plan.Installers {
				writeOutLine(fmt.Sprintf("      - %-32s (-> %s/%s)", inst, cfg.RepoWebBaseURL, src.ResolveComponentReadmeRel(ctx, "installer", inst)))
			}
		}

		writeOutLine(fmt.Sprintf(" 🛠️  [CLI 도구 (%d)]             :", len(plan.Tools)))
		if len(plan.Tools) == 0 {
			writeOutLine("      - 없음")
		} else {
			for _, t := range plan.Tools {
				writeOutLine(fmt.Sprintf("      - %-32s (-> %s)", t, resolveToolDocsURL(ctx, eng, t)))
			}
		}

		writeOutLine(fmt.Sprintf(" ⚡ [사후 구성 명령어 (%d)]      :", len(plan.Commands)))
		if len(plan.Commands) == 0 {
			writeOutLine("      - 없음")
		} else {
			for _, c := range plan.Commands {
				writeOutLine(fmt.Sprintf("      - %-32s (-> %s/%s)", c, cfg.RepoWebBaseURL, src.ResolveComponentReadmeRel(ctx, "command", c)))
			}
		}

		writeOutLine(fmt.Sprintf(" 🔑 [SSH RSA 공개키 (%d)]        :", len(plan.SSHKeys)))
		if len(plan.SSHKeys) == 0 {
			writeOutLine("      - 없음")
		} else {
			for _, k := range plan.SSHKeys {
				base := strings.TrimSuffix(k, ".pub")
				writeOutLine(fmt.Sprintf("      - %-32s (-> %s/%s)", base, cfg.RepoWebBaseURL, src.ResolveComponentReadmeRel(ctx, "ssh-key", base)))
			}
		}
		writeOutLine(sep)
		writeOutLine("")
	}

	hasComp := len(inv.Tools) > 0 || len(inv.Installers) > 0 || len(inv.Commands) > 0 || len(inv.SSHKeys) > 0
	if hasComp {
		eng.SyncLegacyManifests(ctx)
		if len(inv.Catalogs) == 0 {
			writeOutLine("")
		}
		for _, t := range inv.Tools {
			printComponentInfo(ctx, eng, "tool", t)
		}
		for _, inst := range inv.Installers {
			printComponentInfo(ctx, eng, "installer", inst)
		}
		for _, c := range inv.Commands {
			printComponentInfo(ctx, eng, "command", c)
		}
		for _, k := range inv.SSHKeys {
			printComponentInfo(ctx, eng, "ssh-key", k)
		}
		writeOutLine("")
	}
	return nil
}

func resolveToolDocsURL(ctx context.Context, eng *tx.Engine, item string) string {
	canon := eng.Source().ResolveToolCanonicalID(ctx, item)
	if spec, ok := eng.ReleaseClient().FetchSpec(ctx, canon); ok && spec != nil {
		if spec.DocsURL != "" {
			return spec.DocsURL
		}
		if spec.Homepage != "" {
			return spec.Homepage
		}
	}
	return eng.Config().RepoWebBaseURL + "/" + eng.Source().ResolveComponentReadmeRel(ctx, "tool", canon)
}

func printComponentInfo(ctx context.Context, eng *tx.Engine, compType, item string) {
	src := eng.Source()
	cfg := eng.Config()

	var emoji, canonItem, dispName string
	switch compType {
	case "tool":
		emoji = "🚀"
		canonItem = src.ResolveToolCanonicalID(ctx, item)
		dispName = path.Base(canonItem)
	case "installer":
		emoji = "🚀"
		canonItem = item
		dispName = path.Base(path.Dir(src.ResolveInstallerPath(item)))
	case "command":
		emoji = "⚡"
		canonItem = item
		dispName = path.Base(path.Dir(src.ResolveCommandPath(item)))
	case "ssh-key":
		emoji = "🔑"
		canonItem = item
		dispName = strings.TrimSuffix(item, ".pub")
	default:
		return
	}

	if compType == "tool" {
		if spec, ok := eng.ReleaseClient().FetchSpec(ctx, canonItem); ok && spec != nil {
			summary := spec.Description
			if summary == "" {
				summary = spec.Title
			}
			if summary == "" {
				summary = "설명이 제공되지 않습니다."
			}
			readmeURL := spec.DocsURL
			if readmeURL == "" {
				readmeURL = spec.Homepage
			}
			writeOutLine(fmt.Sprintf("- [%s %s] (외부 릴리스: %s)", emoji, dispName, spec.Repo))
			writeOutLine(fmt.Sprintf("  - 설명 : %s", summary))
			writeOutLine(fmt.Sprintf("  - 문서 : %s", readmeURL))
			if spec.Repo != "" {
				writeOutLine(fmt.Sprintf("  - 배포 : %s/%s/releases", cfg.GitHubWebBaseURL, spec.Repo))
			}
			printInstallStatusLines(eng, compType, item, canonItem, dispName)
			return
		}
	}

	readmeRel := src.ResolveComponentReadmeRel(ctx, compType, canonItem)
	readmeURL := cfg.RepoWebBaseURL + "/" + readmeRel
	summary := src.ExtractReadmeSummary(ctx, readmeRel)
	writeOutLine(fmt.Sprintf("- [%s %s]", emoji, dispName))
	writeOutLine(fmt.Sprintf("  - 설명 : %s", summary))
	writeOutLine(fmt.Sprintf("  - 문서 : %s", readmeURL))
	if compType == "tool" || compType == "ssh-key" {
		printInstallStatusLines(eng, compType, item, canonItem, dispName)
	}
}

func printInstallStatusLines(eng *tx.Engine, compType, item, canonItem, dispName string) {
	matches := make([]string, 0)
	for _, rec := range eng.Store().ListInstalled("all") {
		if compType == "tool" && rec.RecType == "tool" {
			if rec.RecID == item || rec.RecID == canonItem || rec.Name == dispName {
				ver := rec.Version
				if ver == "" {
					ver = "unknown"
				}
				if !strings.HasPrefix(ver, "v") && !strings.HasPrefix(ver, "V") {
					ver = "v" + ver
				}
				matches = append(matches, fmt.Sprintf("%s, %s, %s", rec.Scope, ver, rec.PrimaryPath))
			}
		} else if compType == "ssh-key" && rec.RecType == "ssh-key" && rec.RecID == dispName {
			matches = append(matches, fmt.Sprintf("%s, %s", rec.Scope, rec.PrimaryPath))
		}
	}
	if len(matches) == 0 {
		writeOutLine("  - 설치 : ❌ 미설치")
		return
	}
	for _, m := range matches {
		writeOutLine(fmt.Sprintf("  - 설치 : ✅ 설치됨 (%s)", m))
	}
}

func printCatalogTable(w io.Writer, idx *catalog.Index) {
	list := idx.List()
	maxID := 10
	maxTitle := 4
	maxDesc := 4
	for _, m := range list {
		if dw := ui.DisplayWidth(m.ID); dw > maxID {
			maxID = dw
		}
		if dw := ui.DisplayWidth(m.Title); dw > maxTitle {
			maxTitle = dw
		}
		if dw := ui.DisplayWidth(m.Description); dw > maxDesc {
			maxDesc = dw
		}
	}
	border := strings.Repeat("-", 16+maxID+maxTitle+maxDesc)
	writef := func(format string, args ...any) {
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return
		}
	}
	writef("\n%s\n", border)
	writef("|  #  | %s | %s | %s |\n", padRightDisplay("카탈로그 ID", maxID), padRightDisplay("제목", maxTitle), padRightDisplay("설명", maxDesc))
	writef("%s\n", border)
	for i, m := range list {
		writef("| %3d | %s | %s | %s |\n", i+1, padRightDisplay(m.ID, maxID), padRightDisplay(m.Title, maxTitle), padRightDisplay(m.Description, maxDesc))
	}
	writef("%s\n\n", border)
}

func printDynamicInstalledTable(w io.Writer, title string, rows [][7]string) {
	widths := [7]int{4, 4, 10, 5, 15, 19, 4}
	for _, r := range rows {
		for i := 0; i < 7; i++ {
			if dw := ui.DisplayWidth(r[i]); dw > widths[i] {
				widths[i] = dw
			}
		}
	}
	totalW := 2 + widths[0] + 3 + widths[1] + 3 + widths[2] + 3 + widths[3] + 3 + widths[4] + 3 + widths[5] + 3 + widths[6] + 2
	if totalW < 80 {
		totalW = 80
	}
	eqLine := strings.Repeat("=", totalW)
	dashLine := strings.Repeat("-", totalW)

	writef := func(format string, args ...any) {
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return
		}
	}
	writef("\n%s\n%s\n%s\n", eqLine, title, dashLine)
	writef("  %s | %s | %s | %s | %s | %s | Path\n",
		padRightDisplay("No.", widths[0]),
		padRightDisplay("Type", widths[1]),
		padRightDisplay("Identifier", widths[2]),
		padRightDisplay("Scope", widths[3]),
		padRightDisplay("Version/Comment", widths[4]),
		padRightDisplay("Updated At", widths[5]),
	)
	writef("%s\n", dashLine)
	for _, r := range rows {
		writef("  %s | %s | %s | %s | %s | %s | %s\n",
			padRightDisplay(r[0], widths[0]),
			padRightDisplay(r[1], widths[1]),
			padRightDisplay(r[2], widths[2]),
			padRightDisplay(r[3], widths[3]),
			padRightDisplay(r[4], widths[4]),
			padRightDisplay(r[5], widths[5]),
			r[6],
		)
	}
	writef("%s\n", eqLine)
}

func padRightDisplay(s string, target int) string {
	w := ui.DisplayWidth(s)
	if w >= target {
		return s
	}
	return s + strings.Repeat(" ", target-w)
}

func joinOrNoneCLI(items []string) string {
	if len(items) == 0 {
		return "없음"
	}
	return strings.Join(items, " ")
}
