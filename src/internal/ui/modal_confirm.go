package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/parkjunhong/sciectl/src/internal/config"
)

func renderConfirmModal(screen tcell.Screen, screenW, screenH int, vm *ViewModel, theme Theme) {
	mw := 72
	if mw > screenW-4 {
		mw = screenW - 4
	}
	extraRows := 0
	if vm.ConfirmModal.ToggleEnabled {
		extraRows = 3
	}
	mh := len(vm.ConfirmModal.Lines) + 6 + extraRows
	if mh < 10 {
		mh = 10
	}
	if mh > screenH-2 {
		mh = screenH - 2
	}
	if mw < 24 || mh < 6 {
		return
	}
	mx := (screenW - mw) / 2
	my := (screenH - mh) / 2

	title := vm.ConfirmModal.Title
	if title == "" {
		title = "Transaction Summary 최종 확인"
	}
	FillRect(screen, mx, my, mw, mh, theme.ModalBg)
	DrawBox(screen, mx, my, mw, mh, title, theme.BorderActive, theme.ModalTitle)

	innerX := mx + 2
	innerW := mw - 4
	maxLines := mh - 4 - extraRows
	if maxLines < 1 {
		maxLines = 1
	}
	for i := 0; i < maxLines && i < len(vm.ConfirmModal.Lines); i++ {
		DrawText(screen, innerX, my+2+i, innerW, vm.ConfirmModal.Lines[i], theme.ModalBg)
	}

	footerY := my + mh - 2
	if vm.ConfirmModal.ToggleEnabled {
		mark := "[ ]"
		st := theme.SectionTitle
		if vm.ConfirmModal.ToggleChecked {
			mark = "[x]"
			if vm.ConfirmModal.ToggleIsDestructive {
				st = theme.BadgeError
			} else {
				st = theme.BadgeUpdate
			}
		}
		toggleY := footerY - 3
		DrawText(screen, innerX, toggleY, innerW, strings.Repeat("─", innerW), theme.Border)
		DrawText(screen, innerX, toggleY+1, innerW, fmt.Sprintf(" %s %s", mark, vm.ConfirmModal.ToggleLabel), st)
		if vm.ConfirmModal.ToggleHint != "" {
			DrawText(screen, innerX, toggleY+2, innerW, "     "+vm.ConfirmModal.ToggleHint, theme.Muted)
		}
		DrawText(screen, innerX, footerY, innerW, " [Space] 옵션 토글    [Enter / y] 실행 확정    [Esc / n] 취소", theme.BadgeUpdate)
		return
	}

	DrawText(screen, innerX, footerY, innerW, " [Enter / y] 실행 확정    [Esc / n] 취소", theme.BadgeUpdate)
}

func renderQuitModal(screen tcell.Screen, screenW, screenH int, theme Theme) {
	mw := 48
	if mw > screenW-4 {
		mw = screenW - 4
	}
	mh := 7
	if mw < 24 || screenH < 8 {
		return
	}
	mx := (screenW - mw) / 2
	my := (screenH - mh) / 2

	FillRect(screen, mx, my, mw, mh, theme.ModalBg)
	DrawBox(screen, mx, my, mw, mh, "종료 확인", theme.BadgeUpdate, theme.BadgeUpdate)
	DrawText(screen, mx+3, my+2, mw-6, "sciectl TUI 대시보드를 종료하시겠습니까?", theme.ModalBg)
	DrawText(screen, mx+3, my+4, mw-6, "[y / Enter] 종료     [n / Esc] 취소", theme.SectionTitle)
}

func renderIssuesModal(screen tcell.Screen, screenW, screenH int, theme Theme) {
	mw := 74
	if mw > screenW-4 {
		mw = screenW - 4
	}
	mh := 11
	if mw < 28 || screenH < 10 {
		return
	}
	mx := (screenW - mw) / 2
	my := (screenH - mh) / 2

	FillRect(screen, mx, my, mw, mh, theme.ModalBg)
	DrawBox(screen, mx, my, mw, mh, "🐛 이슈 제보 및 개선 요청 (Issues)", theme.BadgeError, theme.BadgeError)

	lines := []string{
		"sciectl 버그 제보 및 기능 제안은 아래 GitHub 저장소 Issues에 등록해 주세요.",
		"",
		"GitHub Issues : https://github.com/parkjunhong/sciectl/issues",
		"Documentation : https://github.com/parkjunhong/sciectl#readme",
		"Maintainer    : " + config.AuthorEmail,
	}
	for i, l := range lines {
		DrawText(screen, mx+2, my+2+i, mw-4, l, theme.ModalBg)
	}
	DrawText(screen, mx+2, my+mh-2, mw-4, "[c] Issues URL 복사   [Esc / Enter] 닫기", theme.Muted)
}

func renderProgressModal(screen tcell.Screen, screenW, screenH int, vm *ViewModel, theme Theme) {
	mw := minInt(screenW-6, 94)
	mh := minInt(screenH-4, 26)
	if mw < 34 {
		mw = maxInt(20, screenW-2)
	}
	if mh < 12 {
		mh = maxInt(8, screenH-2)
	}
	mx := (screenW - mw) / 2
	my := (screenH - mh) / 2

	pm := vm.ProgressModal
	frame := uiSpinnerFrames[vm.SpinnerFrame%len(uiSpinnerFrames)]

	elapsed := 0.0
	if !pm.StartedAt.IsZero() {
		endTS := vm.Now
		if !pm.Active && !pm.FinishedAt.IsZero() {
			endTS = pm.FinishedAt
		}
		if endTS.IsZero() {
			endTS = time.Now()
		}
		elapsed = endTS.Sub(pm.StartedAt).Seconds()
		if elapsed < 0 {
			elapsed = 0
		}
	}

	baseTitle := pm.Title
	if baseTitle == "" {
		baseTitle = "작업 실행"
	}
	var boxTitle string
	borderStyle := theme.BorderActive
	titleStyle := theme.ModalTitle
	switch {
	case pm.Active:
		boxTitle = fmt.Sprintf("%s %s 진행 중... (%.1fs)", frame, baseTitle, elapsed)
		borderStyle = theme.BadgeUpdate
		titleStyle = theme.BadgeUpdate
	case pm.Success && pm.WarningCount > 0:
		boxTitle = fmt.Sprintf("⚠️ %s 완료 (경고 %d건 · %.1fs)", baseTitle, pm.WarningCount, elapsed)
		borderStyle = theme.BadgeUpdate
		titleStyle = theme.BadgeUpdate
	case pm.Success:
		boxTitle = fmt.Sprintf("✅ %s 완료 (%.1fs)", baseTitle, elapsed)
		borderStyle = theme.BadgeOK
		titleStyle = theme.BadgeOK
	default:
		boxTitle = fmt.Sprintf("❌ %s 오류 (%.1fs)", baseTitle, elapsed)
		borderStyle = theme.BadgeError
		titleStyle = theme.BadgeError
	}

	FillRect(screen, mx, my, mw, mh, theme.ModalBg)
	DrawBox(screen, mx, my, mw, mh, boxTitle, borderStyle, titleStyle)

	innerX := mx + 2
	innerW := mw - 4
	if innerW < 10 {
		return
	}

	// Progress bar + current item label
	barW := minInt(34, maxInt(12, innerW-24))
	barText := BuildProgressBar(barW, pm.Completed, pm.Total, vm.SpinnerFrame)
	if !pm.Active {
		if pm.Success {
			if pm.Total > 0 {
				barText = BuildProgressBar(barW, pm.Total, pm.Total, vm.SpinnerFrame)
			} else if pm.WarningCount > 0 {
				barText = fmt.Sprintf("[%s] 100%% 완료 (경고 %d건)", strings.Repeat("█", barW), pm.WarningCount)
			} else {
				barText = fmt.Sprintf("[%s] 100%% 완료", strings.Repeat("█", barW))
			}
		} else if pm.ErrMessage != "" {
			barText = "오류: " + pm.ErrMessage
		}
	}
	DrawText(screen, innerX, my+2, innerW, barText, titleStyle)
	if pm.CurrentLabel != "" {
		DrawText(screen, innerX, my+3, innerW, "현재: "+pm.CurrentLabel, theme.ModalBg)
	}

	// Separator line
	sepLine := strings.Repeat("─", innerW)
	DrawText(screen, innerX, my+4, innerW, sepLine, theme.Border)

	// Scrollable live log viewport
	logTop := my + 5
	logRows := mh - 7
	if logRows < 1 {
		logRows = 1
	}
	logs := pm.Logs
	maxStart := len(logs) - logRows
	if maxStart < 0 {
		maxStart = 0
	}
	start := pm.ScrollOffset
	if pm.AutoScroll {
		start = maxStart
	}
	if start < 0 {
		start = 0
	}
	if start > maxStart {
		start = maxStart
	}

	if len(logs) == 0 {
		DrawText(screen, innerX, logTop, innerW, "실행 로그를 기다리는 중...", theme.Muted)
	} else {
		for row := 0; row < logRows && start+row < len(logs); row++ {
			ln := logs[start+row]
			st := classifyLogLineStyle(ln, theme)
			DrawText(screen, innerX, logTop+row, innerW, ln, st)
		}
	}

	// Footer hint
	footerY := my + mh - 2
	if pm.Active {
		DrawText(screen, innerX, footerY, innerW, "[↑↓/PgUp/PgDn] 로그 스크롤   [Esc] 작업 취소", theme.BadgeUpdate)
	} else {
		DrawText(screen, innerX, footerY, innerW, "[↑↓/PgUp/PgDn] 로그 스크롤   [Enter / Esc] 닫기 및 상태 새로고침", theme.SectionTitle)
	}
}

func renderSudoPromptModal(screen tcell.Screen, screenW, screenH int, vm *ViewModel, theme Theme) {
	mw := 68
	if mw > screenW-4 {
		mw = screenW - 4
	}
	sm := vm.SudoModal
	mh := 11
	if sm.ErrMessage != "" {
		mh = 12
	}
	if mw < 28 || screenH < 10 {
		return
	}
	if mh > screenH-2 {
		mh = screenH - 2
	}
	mx := (screenW - mw) / 2
	my := (screenH - mh) / 2

	borderStyle := theme.BadgeUpdate
	titleStyle := theme.BadgeUpdate
	if sm.ErrMessage != "" && !sm.Verifying {
		borderStyle = theme.BadgeError
		titleStyle = theme.BadgeError
	}

	FillRect(screen, mx, my, mw, mh, theme.ModalBg)
	DrawBox(screen, mx, my, mw, mh, "🔐 관리자(sudo) 권한 인증", borderStyle, titleStyle)

	innerX := mx + 2
	innerW := mw - 4
	if innerW < 10 {
		return
	}

	y := my + 2
	if sm.JobTitle != "" && y < my+mh-2 {
		DrawText(screen, innerX, y, innerW, "실행 작업 : "+sm.JobTitle, theme.SectionTitle)
		y++
	}
	if y < my+mh-2 {
		DrawText(screen, innerX, y, innerW, "이 작업에는 sudo 권한이 필요합니다. 비밀번호를 입력해 주세요.", theme.ModalBg)
		y += 2
	}

	if y < my+mh-2 {
		if sm.Verifying {
			frame := uiSpinnerFrames[vm.SpinnerFrame%len(uiSpinnerFrames)]
			DrawText(screen, innerX, y, innerW, fmt.Sprintf("%s sudo 인증 확인 중...", frame), theme.BadgeUpdate)
		} else {
			maxStars := innerW - 22
			if maxStars < 4 {
				maxStars = 4
			}
			masked := strings.Repeat("*", sm.MaskedLength)
			if sm.MaskedLength > maxStars {
				masked = strings.Repeat("*", maxStars)
			}
			DrawText(screen, innerX, y, innerW, "Password : "+masked+"_", theme.RowSelected)
		}
		y++
	}

	if sm.ErrMessage != "" && !sm.Verifying && y < my+mh-2 {
		DrawText(screen, innerX, y+1, innerW, "오류: "+sm.ErrMessage, theme.BadgeError)
	}

	footerY := my + mh - 2
	if sm.Verifying {
		DrawText(screen, innerX, footerY, innerW, "인증이 완료될 때까지 잠시 기다려 주세요...    [Esc] 취소", theme.Muted)
	} else {
		DrawText(screen, innerX, footerY, innerW, "[Enter] 인증 및 실행    [Backspace] 삭제    [Esc] 취소", theme.BadgeUpdate)
	}
}

func classifyLogLineStyle(line string, theme Theme) tcell.Style {
	switch {
	case strings.Contains(line, "[❌]") || strings.Contains(line, "[ERROR]") || strings.Contains(line, "오류") || strings.Contains(line, "실패"):
		return theme.BadgeError
	case strings.Contains(line, "✅") || strings.Contains(line, "완료") || strings.Contains(line, "통과"):
		return theme.BadgeOK
	case strings.Contains(line, "[⚠️]") || strings.Contains(line, "[DRY-RUN]") || strings.Contains(line, "경고"):
		return theme.BadgeUpdate
	case strings.Contains(line, "###") || strings.Contains(line, "[⬇️") || strings.Contains(line, "[🔐]") || strings.Contains(line, "[🛠️]"):
		return theme.SectionTitle
	default:
		return theme.ModalBg
	}
}
