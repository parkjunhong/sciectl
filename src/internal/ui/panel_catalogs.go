package ui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
)

func renderCatalogsPanel(screen tcell.Screen, layout Layout, vm *ViewModel, theme Theme) {
	left := layout.LeftPane
	right := layout.RightPane

	leftBorder, rightBorder := paneBorders(vm, theme)
	DrawBox(screen, left.X, left.Y, left.W, left.H, fmt.Sprintf("Catalogs (%d)", len(vm.CatalogItems)), leftBorder, theme.SectionTitle)
	DrawBox(screen, right.X, right.Y, right.W, right.H, "카탈로그 상속 병합 프리뷰", rightBorder, theme.SectionTitle)

	innerX := left.X + 1
	innerW := left.W - 2
	if innerW < 4 || left.H < 4 {
		return
	}

	filterText := fmt.Sprintf(" Filter: /%s", vm.SearchQuery)
	if vm.SearchActive {
		filterText += "_"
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

	if len(vm.CatalogItems) == 0 {
		DrawText(screen, innerX+1, listTop+1, innerW-2, "카탈로그 목록을 불러오는 중이거나 결과가 없습니다.", theme.Muted)
	} else {
		idW := computeCatalogIDWidth(innerW)
		start := computeScrollWindow(vm.CatalogCursor, len(vm.CatalogItems), visibleRows)
		for row := 0; row < visibleRows; row++ {
			idx := start + row
			if idx >= len(vm.CatalogItems) {
				break
			}
			item := vm.CatalogItems[idx]
			y := listTop + row
			mark := "[ ]"
			if item.Checked {
				mark = "[x]"
			}
			line := fmt.Sprintf(" %s %s  %s", mark, PadDisplay(item.Meta.ID, idW), SanitizeText(item.Meta.Title))
			style := theme.RowNormal
			if idx == vm.CatalogCursor {
				style = theme.RowSelected
			} else if item.Checked {
				style = theme.RowChecked
			}
			FillRect(screen, innerX, y, innerW, 1, style)
			DrawText(screen, innerX, y, innerW, line, style)
		}
	}

	renderCatalogPreview(screen, right, vm, theme)
}

func computeCatalogIDWidth(innerW int) int {
	// Reserve prefix (" [ ] " = 5) and gap ("  " = 2) plus comfortable title column.
	idW := innerW * 36 / 100
	if idW < 14 {
		idW = 14
	}
	if idW > 20 {
		idW = 20
	}
	maxForTitle := innerW - 5 - 2 - 12
	if maxForTitle < 8 {
		maxForTitle = 8
	}
	if idW > maxForTitle {
		idW = maxForTitle
	}
	return idW
}

func renderCatalogPreview(screen tcell.Screen, right Box, vm *ViewModel, theme Theme) {
	px := right.X + 2
	pw := right.W - 4
	maxLines := right.H - 2
	if pw < 6 || maxLines < 1 {
		return
	}
	plan := vm.CatalogPreview
	if plan == nil {
		DrawText(screen, px, right.Y+2, pw, "카탈로그를 선택하면 INCLUDES 상속 병합 내역이 표시됩니다.", theme.Muted)
		return
	}

	type lineItem struct {
		text  string
		style tcell.Style
	}
	lines := make([]lineItem, 0, 32)
	if vm.CatalogCursor >= 0 && vm.CatalogCursor < len(vm.CatalogItems) {
		cur := vm.CatalogItems[vm.CatalogCursor].Meta
		lines = append(lines, lineItem{fmt.Sprintf("카탈로그 : %s", cur.ID), theme.SectionTitle})
		lines = append(lines, lineItem{fmt.Sprintf("적용 순서: %s", strings.Join(plan.Catalogs, " -> ")), theme.RowNormal})
		if cur.Description != "" {
			lines = append(lines, lineItem{cur.Description, theme.Muted})
		}
	} else {
		lines = append(lines, lineItem{fmt.Sprintf("적용 순서: %s", strings.Join(plan.Catalogs, " -> ")), theme.SectionTitle})
	}
	lines = append(lines, lineItem{"", theme.Base})

	appendSection := func(title string, items []string) {
		lines = append(lines, lineItem{fmt.Sprintf("%s (%d)", title, len(items)), theme.SectionTitle})
		if len(items) == 0 {
			lines = append(lines, lineItem{"  - 없음", theme.Muted})
			return
		}
		for _, it := range items {
			lines = append(lines, lineItem{"  - " + it, theme.RowNormal})
		}
	}

	appendSection("Sudoers NOPASSWD", plan.SudoersCmds)
	appendSection("OS 패키지 설치", plan.InstallPkgs)
	appendSection("OS 패키지 삭제", plan.RemovePkgs)
	appendSection("인스톨러", plan.Installers)
	appendSection("CLI 도구", plan.Tools)
	appendSection("사후 명령어", plan.Commands)
	appendSection("SSH 공개키", plan.SSHKeys)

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
