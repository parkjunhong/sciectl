package ui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
)

func renderInstalledPanel(screen tcell.Screen, layout Layout, vm *ViewModel, theme Theme) {
	left := layout.LeftPane
	right := layout.RightPane

	title := fmt.Sprintf("Installed [scope:%s | sort:%s]", vm.InstalledScope, vm.InstalledSort)
	if vm.UpdatableOnly {
		title += " [업데이트 가능만]"
	}
	leftBorder, rightBorder := paneBorders(vm, theme)
	DrawBox(screen, left.X, left.Y, left.W, left.H, title, leftBorder, theme.SectionTitle)
	DrawBox(screen, right.X, right.Y, right.W, right.H, "상세 정보 (Preview Pane)", rightBorder, theme.SectionTitle)

	innerX := left.X + 1
	innerW := left.W - 2
	if innerW < 4 || left.H < 4 {
		return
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

	listTop := left.Y + 2
	visibleRows := left.H - 3
	if visibleRows < 1 {
		return
	}

	if len(vm.InstalledItems) == 0 {
		DrawText(screen, innerX+1, listTop+1, innerW-2, "표시할 설치 항목이 없습니다.", theme.Muted)
	} else {
		baseVerW := computeInstalledBaseVerWidth(vm.InstalledItems)
		start := computeScrollWindow(vm.InstalledCursor, len(vm.InstalledItems), visibleRows)
		for row := 0; row < visibleRows; row++ {
			idx := start + row
			if idx >= len(vm.InstalledItems) {
				break
			}
			item := vm.InstalledItems[idx]
			y := listTop + row
			line := formatInstalledRowLine(item, innerW, baseVerW)

			style := theme.RowNormal
			if idx == vm.InstalledCursor {
				style = theme.RowSelected
			} else if item.Status == "updatable" {
				style = theme.BadgeUpdate
			} else if item.Checked {
				style = theme.RowChecked
			}
			FillRect(screen, innerX, y, innerW, 1, style)
			DrawText(screen, innerX, y, innerW, line, style)
		}
	}

	renderInstalledPreview(screen, right, vm, theme)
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

func formatInstalledVersionBadge(item InstalledItem) string {
	verBadge := SanitizeText(item.Record.Version)
	switch item.Status {
	case "updatable":
		verBadge = fmt.Sprintf("%s -> %s", verBadge, SanitizeText(item.RemoteVer))
	case "checking":
		verBadge = verBadge + " (확인중)"
	case "unknown":
		if item.FailReason != "" {
			verBadge = fmt.Sprintf("%s (? %s)", verBadge, SanitizeText(item.FailReason))
		}
	}
	return verBadge
}

func formatInstalledRowLine(item InstalledItem, innerW, baseVerW int) string {
	mark := "[ ]"
	if item.Checked {
		mark = "[x]"
	}
	recType := PadDisplay(item.Record.RecType, 7)
	prefix := fmt.Sprintf(" %s %s ", mark, recType)
	prefixW := DisplayWidth(prefix) // 13 cells

	verBadge := formatInstalledVersionBadge(item)
	if item.Record.RecType == "ssh-key" && item.Status != "updatable" {
		verBadge = TruncateDisplay(verBadge, baseVerW, "…")
	}
	curVerW := DisplayWidth(verBadge)
	needVerW := baseVerW
	if curVerW > needVerW {
		needVerW = curVerW
	}

	gap := 2
	rightPad := 1
	idW := innerW - prefixW - gap - needVerW - rightPad
	if idW < 8 {
		gap = 1
		idW = innerW - prefixW - gap - needVerW - rightPad
	}
	if idW < 6 {
		rightPad = 0
		idW = innerW - prefixW - gap - needVerW
	}
	if idW < 4 {
		// Extremely narrow pane fallback: preserve version as much as possible.
		idW = 4
		maxVerW := innerW - prefixW - gap - idW
		if maxVerW < 0 {
			maxVerW = 0
		}
		if curVerW > maxVerW {
			verBadge = TruncateDisplay(verBadge, maxVerW, "…")
			curVerW = DisplayWidth(verBadge)
		}
		needVerW = curVerW
	}

	verCell := verBadge
	if curVerW < needVerW {
		verCell += strings.Repeat(" ", needVerW-curVerW)
	}
	return prefix + PadDisplay(item.Record.RecID, idW) + strings.Repeat(" ", gap) + verCell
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

	lines = append(lines, previewLine{"", theme.Base})
	switch item.Status {
	case "updatable":
		lines = append(lines, previewLine{fmt.Sprintf("Status : ⬆ 업데이트 가능 (%s)", item.RemoteVer), theme.BadgeUpdate})
	case "up-to-date":
		lines = append(lines, previewLine{"Status : ✓ 최신 버전", theme.BadgeOK})
	case "checking":
		lines = append(lines, previewLine{"Status : ⋯ 원격 최신 버전 조회 중", theme.Muted})
	case "unknown":
		lines = append(lines, previewLine{fmt.Sprintf("Status : ? 확인 실패 (%s)", item.FailReason), theme.BadgeWarn})
	default:
		lines = append(lines, previewLine{"Status : 로컬 상태 로드됨 (r: 원격 확인)", theme.Muted})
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
