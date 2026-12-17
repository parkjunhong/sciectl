package ui

import (
	"fmt"

	"github.com/gdamore/tcell/v2"
)

var txStepLabels = [8]string{
	"1. sudoers (NOPASSWD 권한 병합)",
	"2. remove-packages (충돌 OS 패키지 제거)",
	"3. install-packages (필수 OS 패키지 설치)",
	"4. default-opts (PATH · git 프롬프트 · vimrc)",
	"5. installers (서드파티 인스톨러)",
	"6. tools (CLI 도구 · completion · man)",
	"7. commands (사후 구성 명령어)",
	"8. ssh-key (SSH 공개키 등록)",
}

func renderTxOptionsModal(screen tcell.Screen, screenW, screenH int, vm *ViewModel, theme Theme) {
	mw := 66
	if mw > screenW-4 {
		mw = screenW - 4
	}
	mh := 18
	if mh > screenH-2 {
		mh = screenH - 2
	}
	if mw < 24 || mh < 10 {
		return
	}
	mx := (screenW - mw) / 2
	my := (screenH - mh) / 2

	FillRect(screen, mx, my, mw, mh, theme.ModalBg)
	DrawBox(screen, mx, my, mw, mh, "트랜잭션 옵션 설정 (Space:토글  Enter:요약확인  Esc:취소)", theme.BorderActive, theme.ModalTitle)

	m := vm.TxModal
	innerX := mx + 2
	innerW := mw - 4
	y := my + 2

	for i := 0; i < 8 && y < my+mh-5; i++ {
		mark := "[ ]"
		if m.StepEnabled[i] {
			mark = "[x]"
		}
		st := theme.ModalBg
		if m.FocusRow == i {
			st = theme.RowSelected
		}
		FillRect(screen, innerX, y, innerW, 1, st)
		DrawText(screen, innerX, y, innerW, fmt.Sprintf(" %s %s", mark, txStepLabels[i]), st)
		y++
	}

	y++
	optionRows := []struct {
		rowIdx int
		label  string
	}{
		{8, fmt.Sprintf(" --target : %s (Space로 local/global 전환)", m.TargetScope)},
		{9, fmt.Sprintf(" --user   : %s%s", m.TargetUser, editCursor(m.EditingUser))},
		{10, fmt.Sprintf(" --dry-run: %v (Space로 토글)", m.DryRun)},
		{11, fmt.Sprintf(" --force  : %v (Space로 토글)", m.ForceOverwrite)},
	}
	for _, opt := range optionRows {
		if y >= my+mh-1 {
			break
		}
		st := theme.ModalBg
		if m.FocusRow == opt.rowIdx {
			st = theme.RowSelected
		}
		FillRect(screen, innerX, y, innerW, 1, st)
		DrawText(screen, innerX, y, innerW, opt.label, st)
		y++
	}
}

func editCursor(editing bool) string {
	if editing {
		return "_"
	}
	return ""
}
