package ui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
)

func renderInstalledPanel(screen tcell.Screen, layout Layout, vm *ViewModel, theme Theme) int {
	left := layout.LeftPane
	right := layout.RightPane

	title := fmt.Sprintf("Installed [scope:%s | sort:%s]", vm.InstalledScope, vm.InstalledSort)
	if vm.UpdatableOnly {
		title += " [업데이트 가능만]"
	}
	leftBorder, rightBorder := paneBorders(vm, theme)
	leftTitleStyle := theme.SectionTitle
	rightTitle := "상세 정보 (Preview Pane)"
	if vm.VersionCheck.Active {
		frame := uiSpinnerFrames[vm.SpinnerFrame%len(uiSpinnerFrames)]
		elapsed := elapsedSeconds(vm.VersionCheck.StartedAt, vm.Now)
		pct := versionCheckPercent(vm.VersionCheck)
		if pct >= 0 {
			title = fmt.Sprintf("%s Installed [원격 버전 조회 %d%% · %d/%d · %.1fs]", frame, pct, vm.VersionCheck.Completed, vm.VersionCheck.Total, elapsed)
		} else {
			title = fmt.Sprintf("%s Installed [원격 버전 조회 중 · %.1fs]", frame, elapsed)
		}
		if !vm.DraggingSplit {
			leftBorder = theme.BadgeUpdate
			rightBorder = theme.BorderActive
		}
		leftTitleStyle = theme.BadgeUpdate
		rightTitle = "상세 정보 · 실시간 버전 조회 현황"
	}
	DrawBox(screen, left.X, left.Y, left.W, left.H, title, leftBorder, leftTitleStyle)
	DrawBox(screen, right.X, right.Y, right.W, right.H, rightTitle, rightBorder, theme.SectionTitle)

	innerX := left.X + 1
	innerW := left.W - 2
	baseHeaderH := 2
	if innerW < 4 || left.H < 4 {
		return baseHeaderH
	}

	// Filter bar inside left pane
	filterText := fmt.Sprintf(" Filter: /%s", vm.SearchQuery)
	if vm.SearchActive {
		filterText += "_"
	}
	filterText += "   [U] Updatable"
	fStyle := theme.Muted
	if vm.SearchActive {
		fStyle = theme.SearchPrompt
	}
	FillRect(screen, innerX, left.Y+1, innerW, 1, fStyle)
	DrawText(screen, innerX, left.Y+1, innerW, filterText, fStyle)

	// Inline 2-row live progress banner during active remote version checks.
	if vm.VersionCheck.Active && left.H >= 8 && innerW >= 24 {
		renderVersionCheckBanner(screen, innerX, left.Y+2, innerW, vm, theme)
		baseHeaderH = 4
	}

	// Table column header row: Type | ID | Scope | Version
	baseVerW := computeInstalledBaseVerWidth(vm.InstalledItems)
	headerY := left.Y + baseHeaderH
	listHeaderH := baseHeaderH + 1
	if headerY < left.Y+left.H-1 {
		FillRect(screen, innerX, headerY, innerW, 1, theme.StatusBar)
		headerLine := formatInstalledHeaderLine(innerW, baseVerW)
		DrawText(screen, innerX, headerY, innerW, headerLine, theme.StatusBarDetail)
	}

	listTop := left.Y + listHeaderH
	visibleRows := left.H - listHeaderH - 1
	if visibleRows < 1 {
		renderInstalledPreview(screen, right, vm, theme)
		return listHeaderH
	}

	if len(vm.InstalledItems) == 0 {
		DrawText(screen, innerX+1, listTop+1, innerW-2, "표시할 설치 항목이 없습니다.", theme.Muted)
	} else {
		start := computeScrollWindow(vm.InstalledCursor, len(vm.InstalledItems), visibleRows)
		for row := 0; row < visibleRows; row++ {
			idx := start + row
			if idx >= len(vm.InstalledItems) {
				break
			}
			item := vm.InstalledItems[idx]
			y := listTop + row
			head, verCell := formatInstalledRowParts(item, innerW, baseVerW, vm.SpinnerFrame)

			style := theme.RowNormal
			if idx == vm.InstalledCursor {
				style = theme.RowSelected
			} else if item.Status == "updatable" {
				style = theme.BadgeUpdate
			} else if item.Checked {
				style = theme.RowChecked
			}
			FillRect(screen, innerX, y, innerW, 1, style)
			if idx != vm.InstalledCursor && item.Status == "checking" {
				headW := DisplayWidth(head)
				DrawText(screen, innerX, y, minInt(headW, innerW), head, style)
				if headW < innerW {
					DrawText(screen, innerX+headW, y, innerW-headW, verCell, theme.BadgeChecking)
				}
			} else {
				DrawText(screen, innerX, y, innerW, head+verCell, style)
			}
		}
	}

	renderInstalledPreview(screen, right, vm, theme)
	return listHeaderH
}

func renderVersionCheckBanner(screen tcell.Screen, x, y, w int, vm *ViewModel, theme Theme) {
	vc := vm.VersionCheck
	frame := uiSpinnerFrames[vm.SpinnerFrame%len(uiSpinnerFrames)]
	elapsed := elapsedSeconds(vc.StartedAt, vm.Now)

	// Row 1: Spinner + determinate progress bar + elapsed time
	FillRect(screen, x, y, w, 1, theme.ProgressBannerBg)
	prefix := fmt.Sprintf(" %s 원격 조회 ", frame)
	prefixW := DisplayWidth(prefix)
	DrawText(screen, x, y, minInt(prefixW, w), prefix, theme.ProgressBannerBg)
	if prefixW < w {
		barW := minInt(18, maxInt(6, w-prefixW-22))
		barText := fmt.Sprintf("%s · %.1fs", BuildProgressBar(barW, vc.Completed, vc.Total, vm.SpinnerFrame), elapsed)
		DrawText(screen, x+prefixW, y, w-prefixW, barText, theme.ProgressBannerBar)
	}

	// Row 2: Active target + live status counters
	FillRect(screen, x, y+1, w, 1, theme.ProgressBannerSub)
	curItem := strings.TrimSpace(vc.CurrentItem)
	if curItem == "" {
		curItem = "원격 저장소 조회 중..."
	}
	sub := fmt.Sprintf("   현재: %s │ ⬆%d · ✓%d · ?%d", curItem, vc.UpdatableCnt, vc.UpToDateCnt, vc.UnknownCnt)
	DrawText(screen, x, y+1, w, sub, theme.ProgressBannerSub)
}

func computeInstalledBaseVerWidth(items []InstalledItem) int {
	baseW := 13
	for _, it := range items {
		if it.Record.RecType == "ssh-key" {
			continue
		}
		if w := DisplayWidth(SanitizeText(it.Record.Version)); w > baseW {
			baseW = w
		}
	}
	if baseW > 16 {
		baseW = 16
	}
	return baseW
}

func formatInstalledVersionBadge(item InstalledItem, spinnerFrame int) string {
	verBadge := SanitizeText(item.Record.Version)
	switch item.Status {
	case "updatable":
		verBadge = fmt.Sprintf("%s -> %s", verBadge, SanitizeText(item.RemoteVer))
	case "checking":
		frame := uiSpinnerFrames[spinnerFrame%len(uiSpinnerFrames)]
		verBadge = fmt.Sprintf("%s %s 확인중", verBadge, frame)
	case "unknown":
		if item.FailReason != "" {
			verBadge = fmt.Sprintf("%s (? %s)", verBadge, SanitizeText(item.FailReason))
		}
	}
	return verBadge
}

const installedScopeColW = 6

type installedColLayout struct {
	idW      int
	scopeW   int
	verW     int
	gap      int
	rightPad int
}

func computeInstalledColumns(innerW, baseVerW, curVerW int) installedColLayout {
	const prefixW = 13 // " [ ] tool    "
	needVerW := baseVerW
	if curVerW > needVerW {
		needVerW = curVerW
	}

	for _, cfg := range []struct {
		scopeW   int
		gap      int
		rightPad int
	}{
		{installedScopeColW, 2, 1},
		{installedScopeColW, 1, 1},
		{installedScopeColW, 1, 0},
	} {
		idW := innerW - prefixW - cfg.gap - cfg.scopeW - cfg.gap - needVerW - cfg.rightPad
		if idW >= 6 {
			return installedColLayout{
				idW:      idW,
				scopeW:   cfg.scopeW,
				verW:     needVerW,
				gap:      cfg.gap,
				rightPad: cfg.rightPad,
			}
		}
	}

	// Narrow fallback: keep Scope when possible, or gracefully omit Scope on tiny panes.
	scopeW := installedScopeColW
	gap := 1
	idW := innerW - prefixW - gap - scopeW - gap - needVerW
	if idW < 4 {
		scopeW = 0
		idW = innerW - prefixW - gap - needVerW
	}
	if idW < 4 {
		idW = 4
		maxVerW := innerW - prefixW - gap - idW
		if maxVerW < 0 {
			maxVerW = 0
		}
		needVerW = maxVerW
	}
	return installedColLayout{
		idW:    idW,
		scopeW: scopeW,
		verW:   needVerW,
		gap:    gap,
	}
}

func formatInstalledHeaderLine(innerW, baseVerW int) string {
	cols := computeInstalledColumns(innerW, baseVerW, baseVerW)
	prefix := "     " + PadDisplay("Type", 7) + " "
	sep := strings.Repeat(" ", cols.gap)
	if cols.scopeW > 0 {
		return prefix + PadDisplay("ID", cols.idW) + sep + PadDisplay("Scope", cols.scopeW) + sep + PadDisplay("Version", cols.verW)
	}
	return prefix + PadDisplay("ID", cols.idW) + sep + PadDisplay("Version", cols.verW)
}

func formatInstalledRowLine(item InstalledItem, innerW, baseVerW, spinnerFrame int) string {
	head, verCell := formatInstalledRowParts(item, innerW, baseVerW, spinnerFrame)
	return head + verCell
}

func formatInstalledRowParts(item InstalledItem, innerW, baseVerW, spinnerFrame int) (head, verCell string) {
	mark := "[ ]"
	if item.Checked {
		mark = "[x]"
	}
	recType := PadDisplay(item.Record.RecType, 7)
	prefix := fmt.Sprintf(" %s %s ", mark, recType)

	verBadge := formatInstalledVersionBadge(item, spinnerFrame)
	if item.Record.RecType == "ssh-key" && item.Status != "updatable" {
		verBadge = TruncateDisplay(verBadge, baseVerW, "…")
	}
	curVerW := DisplayWidth(verBadge)
	cols := computeInstalledColumns(innerW, baseVerW, curVerW)
	if curVerW > cols.verW {
		verBadge = TruncateDisplay(verBadge, cols.verW, "…")
		curVerW = DisplayWidth(verBadge)
	}

	verCell = verBadge
	if curVerW < cols.verW {
		verCell += strings.Repeat(" ", cols.verW-curVerW)
	}
	sep := strings.Repeat(" ", cols.gap)
	if cols.scopeW > 0 {
		scope := SanitizeText(item.Record.Scope)
		if scope == "" {
			scope = "-"
		}
		head = prefix + PadDisplay(item.Record.RecID, cols.idW) + sep + PadDisplay(scope, cols.scopeW) + sep
		return head, verCell
	}
	head = prefix + PadDisplay(item.Record.RecID, cols.idW) + sep
	return head, verCell
}

func renderInstalledPreview(screen tcell.Screen, right Box, vm *ViewModel, theme Theme) {
	px := right.X + 2
	pw := right.W - 4
	maxLines := right.H - 2
	if pw < 6 || maxLines < 1 {
		return
	}
	if len(vm.InstalledItems) == 0 || vm.InstalledCursor < 0 || vm.InstalledCursor >= len(vm.InstalledItems) {
		DrawText(screen, px, right.Y+2, pw, "항목을 선택하면 상세 정보가 표시됩니다.", theme.Muted)
		return
	}

	item := vm.InstalledItems[vm.InstalledCursor]
	rec := item.Record
	srcLabel := rec.SourceType
	if srcLabel == "release" {
		srcLabel = "external release"
	}

	type previewLine struct {
		text  string
		style tcell.Style
	}
	lines := []previewLine{
		{fmt.Sprintf("Type   : %s (%s)", rec.RecType, srcLabel), theme.SectionTitle},
		{fmt.Sprintf("ID     : %s", rec.RecID), theme.RowNormal},
		{fmt.Sprintf("Name   : %s", rec.Name), theme.RowNormal},
		{fmt.Sprintf("Scope  : %s (%s)", rec.Scope, rec.PrimaryPath), theme.RowNormal},
		{fmt.Sprintf("Version: %s", rec.Version), theme.RowNormal},
		{fmt.Sprintf("Updated: %s", rec.UpdatedAt), theme.Muted},
	}
	if rec.SourceRepo != "" {
		lines = append(lines, previewLine{fmt.Sprintf("Repo   : github.com/%s", rec.SourceRepo), theme.RowNormal})
	}
	if item.CompPath != "" {
		lines = append(lines, previewLine{fmt.Sprintf("Comp   : %s", item.CompPath), theme.Muted})
	}
	if item.ManPaths != "" {
		lines = append(lines, previewLine{fmt.Sprintf("Man    : %s", strings.ReplaceAll(item.ManPaths, ":", ", ")), theme.Muted})
	}
	if rec.BinSHA256 != "" {
		sha := rec.BinSHA256
		if len(sha) > 16 {
			sha = sha[:16] + "…"
		}
		lines = append(lines, previewLine{fmt.Sprintf("SHA256 : %s", sha), theme.Muted})
	}

	frame := uiSpinnerFrames[vm.SpinnerFrame%len(uiSpinnerFrames)]
	elapsed := elapsedSeconds(vm.VersionCheck.StartedAt, vm.Now)

	lines = append(lines, previewLine{"", theme.Base})
	switch item.Status {
	case "updatable":
		lines = append(lines, previewLine{fmt.Sprintf("Status : ⬆ 업데이트 가능 (%s)", item.RemoteVer), theme.BadgeUpdate})
	case "up-to-date":
		lines = append(lines, previewLine{"Status : ✓ 최신 버전", theme.BadgeOK})
	case "checking":
		statusTxt := fmt.Sprintf("Status : %s 원격 최신 버전 조회 중...", frame)
		if vm.VersionCheck.Active && !vm.VersionCheck.StartedAt.IsZero() {
			statusTxt = fmt.Sprintf("Status : %s 원격 최신 버전 조회 중... (%.1fs)", frame, elapsed)
		}
		lines = append(lines, previewLine{statusTxt, theme.BadgeUpdate})
	case "unknown":
		lines = append(lines, previewLine{fmt.Sprintf("Status : ? 확인 실패 (%s)", item.FailReason), theme.BadgeWarn})
	default:
		lines = append(lines, previewLine{"Status : 로컬 상태 로드됨 (r: 원격 확인)", theme.Muted})
	}

	// Render secaudit-style real-time version check progress & activity log while checking is active.
	if vm.VersionCheck.Active {
		vc := vm.VersionCheck
		workers := vc.Workers
		if workers <= 0 {
			workers = 8
		}
		curItem := strings.TrimSpace(vc.CurrentItem)
		if curItem == "" {
			curItem = "원격 저장소 연결 확인 중..."
		}
		barW := minInt(24, maxInt(10, pw-18))
		lines = append(lines,
			previewLine{"", theme.Base},
			previewLine{strings.Repeat("─", minInt(pw, 56)), theme.Muted},
			previewLine{fmt.Sprintf("%s 원격 최신 버전 조회 진행 중 (%.1fs)", frame, elapsed), theme.BadgeUpdate},
			previewLine{BuildProgressBar(barW, vc.Completed, vc.Total, vm.SpinnerFrame), theme.SectionTitle},
			previewLine{fmt.Sprintf("현재 작업 : %s (%d workers 병렬)", curItem, workers), theme.RowNormal},
			previewLine{fmt.Sprintf("진행 집계 : ⬆ 업데이트 가능 %d · ✓ 최신 %d · ? 실패 %d", vc.UpdatableCnt, vc.UpToDateCnt, vc.UnknownCnt), theme.BadgeChecking},
			previewLine{"", theme.Base},
			previewLine{fmt.Sprintf("실시간 조회 목록 (%d건 처리):", len(vc.Logs)), theme.SectionTitle},
		)

		availLogs := maxLines - len(lines)
		if availLogs < 4 {
			availLogs = 4
		}
		if len(vc.Logs) == 0 {
			lines = append(lines, previewLine{fmt.Sprintf("  %s 원격 저장소 최신 버전 응답 대기 중...", frame), theme.BadgeChecking})
		} else {
			startLog := 0
			if len(vc.Logs) > availLogs {
				startLog = len(vc.Logs) - availLogs
			}
			for i := startLog; i < len(vc.Logs); i++ {
				lg := vc.Logs[i]
				st := theme.RowNormal
				switch lg.Status {
				case "updatable":
					st = theme.BadgeUpdate
				case "up-to-date":
					st = theme.BadgeOK
				case "unknown":
					st = theme.BadgeWarn
				}
				lines = append(lines, previewLine{
					text:  fmt.Sprintf("  %s %s %s", lg.Timestamp, lg.Icon, lg.Text),
					style: st,
				})
			}
		}
	}

	start := vm.PreviewScroll
	if start < 0 {
		start = 0
	}
	if start >= len(lines) {
		start = len(lines) - 1
	}
	for row := 0; row < maxLines && start+row < len(lines); row++ {
		pl := lines[start+row]
		DrawText(screen, px, right.Y+1+row, pw, pl.text, pl.style)
	}
}
