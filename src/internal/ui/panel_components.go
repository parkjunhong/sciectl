package ui

import (
	"fmt"

	"github.com/gdamore/tcell/v2"
)

func renderComponentsPanel(screen tcell.Screen, layout Layout, vm *ViewModel, theme Theme) {
	left := layout.LeftPane
	right := layout.RightPane

	sub := vm.ComponentFilter
	if sub == "" {
		sub = "all"
	}
	leftBorder, rightBorder := paneBorders(vm, theme)
	DrawBox(screen, left.X, left.Y, left.W, left.H, fmt.Sprintf("Components [type:%s | %d]", sub, len(vm.ComponentItems)), leftBorder, theme.SectionTitle)
	DrawBox(screen, right.X, right.Y, right.W, right.H, "컴포넌트 상세 (README / Release)", rightBorder, theme.SectionTitle)

	innerX := left.X + 1
	innerW := left.W - 2
	if innerW < 4 || left.H < 4 {
		return
	}

	filterText := fmt.Sprintf(" Filter: /%s   [f] all/tool/installer/command/ssh-key", vm.SearchQuery)
	if vm.SearchActive {
		filterText = fmt.Sprintf(" Filter: /%s_   [f] all/tool/installer/command/ssh-key", vm.SearchQuery)
	}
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

	if len(vm.ComponentItems) == 0 {
		DrawText(screen, innerX+1, listTop+1, innerW-2, "일치하는 컴포넌트가 없습니다.", theme.Muted)
	} else {
		start := computeScrollWindow(vm.ComponentCursor, len(vm.ComponentItems), visibleRows)
		for row := 0; row < visibleRows; row++ {
			idx := start + row
			if idx >= len(vm.ComponentItems) {
				break
			}
			item := vm.ComponentItems[idx]
			y := listTop + row
			mark := "[ ]"
			if item.Checked {
				mark = "[x]"
			}
			badges := ""
			if item.Installed {
				badges += " [설치됨]"
			}
			if item.External {
				badges += " [ext]"
			}
			line := fmt.Sprintf(" %s %-9s %s%s", mark, item.Kind, item.ID, badges)
			style := theme.RowNormal
			if idx == vm.ComponentCursor {
				style = theme.RowSelected
			} else if item.Checked {
				style = theme.RowChecked
			} else if item.Installed {
				style = theme.BadgeOK
			}
			FillRect(screen, innerX, y, innerW, 1, style)
			DrawText(screen, innerX, y, innerW, line, style)
		}
	}

	renderComponentPreview(screen, right, vm, theme)
}

func renderComponentPreview(screen tcell.Screen, right Box, vm *ViewModel, theme Theme) {
	px := right.X + 2
	pw := right.W - 4
	maxLines := right.H - 2
	if pw < 6 || maxLines < 1 {
		return
	}
	if len(vm.ComponentItems) == 0 || vm.ComponentCursor < 0 || vm.ComponentCursor >= len(vm.ComponentItems) {
		DrawText(screen, px, right.Y+2, pw, "컴포넌트를 선택하면 요약과 설치 상태가 표시됩니다.", theme.Muted)
		return
	}
	item := vm.ComponentItems[vm.ComponentCursor]
	type lineItem struct {
		text  string
		style tcell.Style
	}
	instStr := "미설치"
	instStyle := theme.Muted
	if item.Installed {
		instStr = "설치됨"
		instStyle = theme.BadgeOK
	}

	lines := []lineItem{
		{fmt.Sprintf("Kind   : %s", item.Kind), theme.SectionTitle},
		{fmt.Sprintf("ID     : %s", item.ID), theme.RowNormal},
		{fmt.Sprintf("Status : %s", instStr), instStyle},
	}
	if item.Release != nil {
		lines = append(lines,
			lineItem{fmt.Sprintf("Repo   : %s", item.Release.Repo), theme.RowNormal},
			lineItem{fmt.Sprintf("Pattern: %s", item.Release.AssetPattern), theme.Muted},
		)
	}
	if item.DocsURL != "" {
		lines = append(lines, lineItem{fmt.Sprintf("Docs   : %s", item.DocsURL), theme.Muted})
	}
	lines = append(lines, lineItem{"", theme.Base}, lineItem{"설명:", theme.SectionTitle})
	summary := item.Summary
	if summary == "" {
		summary = "상세 설명을 불러오는 중이거나 제공되지 않습니다."
	}
	for _, wrapped := range wrapDisplayLines(summary, pw) {
		lines = append(lines, lineItem{wrapped, theme.RowNormal})
	}

	start := vm.PreviewScroll
	if start < 0 {
		start = 0
	}
	if start >= len(lines) {
		start = len(lines) - 1
	}
	for row := 0; row < maxLines && start+row < len(lines); row++ {
		ln := lines[start+row]
		DrawText(screen, px, right.Y+1+row, pw, ln.text, ln.style)
	}
}

func wrapDisplayLines(text string, maxW int) []string {
	if maxW <= 4 {
		return []string{text}
	}
	clean := SanitizeText(text)
	out := make([]string, 0, 4)
	remaining := clean
	for len(remaining) > 0 {
		if DisplayWidth(remaining) <= maxW {
			out = append(out, remaining)
			break
		}
		chunk := takeDisplayWidth(remaining, maxW)
		if chunk == "" {
			break
		}
		out = append(out, chunk)
		remaining = remaining[len(chunk):]
	}
	return out
}
