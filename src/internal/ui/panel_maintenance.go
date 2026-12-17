package ui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
)

func renderMaintenancePanel(screen tcell.Screen, layout Layout, vm *ViewModel, theme Theme) {
	left := layout.LeftPane
	right := layout.RightPane

	leftBorder, rightBorder := paneBorders(vm, theme)
	DrawBox(screen, left.X, left.Y, left.W, left.H, "Maintenance Operations", leftBorder, theme.SectionTitle)
	DrawBox(screen, right.X, right.Y, right.W, right.H, "결과 및 Unified Diff 뷰어", rightBorder, theme.SectionTitle)

	innerX := left.X + 1
	innerW := left.W - 2
	if innerW < 4 || left.H < 6 {
		return
	}

	actions := []struct {
		key   string
		title string
		desc  string
	}{
		{"r", "Refresh Completion Cache", "카탈로그·컴포넌트 캐시 최신화 및 Unified Diff 확인"},
		{"p", "Rebuild Dry-Run Preview", "completion·~/bin 보정 체인 사전 미리보기"},
		{"b", "Rebuild Apply (--rebuild)", "설치 환경 asis -> tobe 보정 체인 실제 적용"},
		{"m", "Self-Update (GitHub Releases)", fmt.Sprintf("현재 %s / 최신 %s", vm.Maintenance.CurrentVersion, nonEmpty(vm.Maintenance.LatestVersion, "미확인"))},
	}

	y := left.Y + 2
	for idx, act := range actions {
		if y+1 >= left.Y+left.H-1 {
			break
		}
		style := theme.RowNormal
		descStyle := theme.Muted
		if idx == vm.Maintenance.SelectedAction {
			style = theme.RowSelected
			descStyle = theme.RowSelected
		}
		FillRect(screen, innerX, y, innerW, 1, style)
		DrawText(screen, innerX, y, innerW, fmt.Sprintf(" [%s] %s", act.key, act.title), style)
		FillRect(screen, innerX, y+1, innerW, 1, descStyle)
		DrawText(screen, innerX, y+1, innerW, "     "+act.desc, descStyle)
		y += 3
	}

	if vm.Maintenance.SelfCheckStatus != "" && y < left.Y+left.H-1 {
		sStyle := theme.Muted
		if vm.Maintenance.SelfUpdatable {
			sStyle = theme.BadgeUpdate
		}
		DrawText(screen, innerX+1, y, innerW-2, vm.Maintenance.SelfCheckStatus, sStyle)
	}

	renderMaintenancePreview(screen, right, vm, theme)
}

func renderMaintenancePreview(screen tcell.Screen, right Box, vm *ViewModel, theme Theme) {
	px := right.X + 2
	pw := right.W - 4
	maxLines := right.H - 2
	if pw < 6 || maxLines < 1 {
		return
	}

	type styledLine struct {
		text  string
		style tcell.Style
	}
	lines := make([]styledLine, 0, 64)

	switch vm.Maintenance.SelectedAction {
	case 0:
		if vm.Maintenance.RefreshSummary != "" {
			lines = append(lines, styledLine{vm.Maintenance.RefreshSummary, theme.SectionTitle}, styledLine{"", theme.Base})
		}
		if len(vm.Maintenance.DiffEntries) == 0 {
			lines = append(lines, styledLine{"[r] 또는 Enter를 눌러 캐시를 최신화하면 변경된 파일의 Unified Diff가 표시됩니다.", theme.Muted})
		} else {
			for _, entry := range vm.Maintenance.DiffEntries {
				lines = append(lines, styledLine{fmt.Sprintf("diff --git a/%s b/%s", entry.Path, entry.Path), theme.DiffMeta})
				for _, dl := range entry.Lines {
					st := theme.RowNormal
					switch {
					case strings.HasPrefix(dl, "--- "), strings.HasPrefix(dl, "+++ "):
						st = theme.DiffMeta
					case strings.HasPrefix(dl, "@@ "):
						st = theme.DiffHunk
					case strings.HasPrefix(dl, "+"):
						st = theme.DiffAdd
					case strings.HasPrefix(dl, "-"):
						st = theme.DiffDel
					}
					lines = append(lines, styledLine{dl, st})
				}
				lines = append(lines, styledLine{"", theme.Base})
			}
		}
	case 1, 2:
		if len(vm.Maintenance.RebuildPreview) == 0 {
			lines = append(lines, styledLine{"[p] 또는 Enter를 눌러 --rebuild --dry-run 보정 대상을 미리 확인하세요.", theme.Muted})
		} else {
			for _, ln := range vm.Maintenance.RebuildPreview {
				st := theme.RowNormal
				if strings.Contains(ln, "[DRY-RUN]") {
					st = theme.BadgeUpdate
				} else if strings.Contains(ln, "###") {
					st = theme.SectionTitle
				}
				lines = append(lines, styledLine{ln, st})
			}
		}
	case 3:
		lines = append(lines,
			styledLine{"sciectl Self-Update (parkjunhong/sciectl)", theme.SectionTitle},
			styledLine{fmt.Sprintf("현재 버전 : %s", vm.Maintenance.CurrentVersion), theme.RowNormal},
			styledLine{fmt.Sprintf("최신 릴리스: %s", nonEmpty(vm.Maintenance.LatestVersion, "(Enter/m으로 확인)")), theme.RowNormal},
			styledLine{"", theme.Base},
		)
		if vm.Maintenance.SelfCheckStatus != "" {
			st := theme.BadgeOK
			if vm.Maintenance.SelfUpdatable {
				st = theme.BadgeUpdate
			}
			lines = append(lines, styledLine{vm.Maintenance.SelfCheckStatus, st})
		}
		lines = append(lines, styledLine{"Enter 또는 [m] 키로 최신 릴리스 확인 및 자가 업데이트를 실행할 수 있습니다.", theme.Muted})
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

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
