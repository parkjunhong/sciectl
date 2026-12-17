package ui

import "github.com/gdamore/tcell/v2"

func renderConfirmModal(screen tcell.Screen, screenW, screenH int, vm *ViewModel, theme Theme) {
	mw := 72
	if mw > screenW-4 {
		mw = screenW - 4
	}
	mh := len(vm.ConfirmModal.Lines) + 6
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
	maxLines := mh - 4
	for i := 0; i < maxLines && i < len(vm.ConfirmModal.Lines); i++ {
		DrawText(screen, innerX, my+2+i, innerW, vm.ConfirmModal.Lines[i], theme.ModalBg)
	}

	footerY := my + mh - 2
	DrawText(screen, innerX, footerY, innerW, " [Enter / y] 실행 확정    [Esc / n] 취소", theme.BadgeUpdate)
}
