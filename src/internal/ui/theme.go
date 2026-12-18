package ui

import "github.com/gdamore/tcell/v2"

// Theme defines the TrueColor palette shared across all sciectl TUI components.
type Theme struct {
	Base              tcell.Style
	Header            tcell.Style
	HeaderAccent      tcell.Style
	HeaderHost        tcell.Style
	HeaderBusyBadge   tcell.Style
	HeaderIssues      tcell.Style
	HeaderClock       tcell.Style
	TabActive         tcell.Style
	TabInactive       tcell.Style
	Border            tcell.Style
	BorderActive      tcell.Style
	BorderDrag        tcell.Style
	RowNormal         tcell.Style
	RowSelected       tcell.Style
	RowChecked        tcell.Style
	Muted             tcell.Style
	BadgeOK           tcell.Style
	BadgeUpdate       tcell.Style
	BadgeChecking     tcell.Style
	BadgeWarn         tcell.Style
	BadgeError        tcell.Style
	SectionTitle      tcell.Style
	KeyHint           tcell.Style
	StatusBar         tcell.Style
	StatusBarBadge    tcell.Style
	StatusBarProgress tcell.Style
	StatusBarDetail   tcell.Style
	ProgressBannerBg  tcell.Style
	ProgressBannerBar tcell.Style
	ProgressBannerSub tcell.Style
	Footer            tcell.Style
	FooterAuthor      tcell.Style
	ModalBg           tcell.Style
	ModalTitle        tcell.Style
	DiffAdd           tcell.Style
	DiffDel           tcell.Style
	DiffHunk          tcell.Style
	DiffMeta          tcell.Style
	SearchPrompt      tcell.Style
}

// DefaultTheme constructs the high-contrast TrueColor theme aligned with dockmon/secaudit conventions.
func DefaultTheme() Theme {
	bg := tcell.NewRGBColor(18, 22, 30)
	panelBg := tcell.NewRGBColor(24, 29, 40)
	headerBg := tcell.NewRGBColor(26, 27, 38)
	statusBg := tcell.NewRGBColor(36, 40, 59)
	selBg := tcell.NewRGBColor(37, 99, 235)
	modalBg := tcell.NewRGBColor(26, 30, 42)

	fg := tcell.NewRGBColor(226, 232, 240)
	darkFg := tcell.NewRGBColor(21, 22, 30)
	muted := tcell.NewRGBColor(148, 163, 184)
	cyan := tcell.NewRGBColor(125, 207, 255)
	green := tcell.NewRGBColor(158, 206, 106)
	yellow := tcell.NewRGBColor(224, 175, 104)
	red := tcell.NewRGBColor(247, 118, 142)
	border := tcell.NewRGBColor(65, 72, 104)

	base := tcell.StyleDefault.Foreground(fg).Background(bg)
	return Theme{
		Base:              base,
		Header:            tcell.StyleDefault.Foreground(fg).Background(headerBg).Bold(true),
		HeaderAccent:      tcell.StyleDefault.Foreground(cyan).Background(headerBg).Bold(true),
		HeaderHost:        tcell.StyleDefault.Foreground(darkFg).Background(cyan).Bold(true),
		HeaderBusyBadge:   tcell.StyleDefault.Foreground(darkFg).Background(yellow).Bold(true),
		HeaderIssues:      tcell.StyleDefault.Foreground(tcell.ColorWhite).Background(red).Bold(true),
		HeaderClock:       tcell.StyleDefault.Foreground(fg).Background(headerBg).Bold(true),
		TabActive:         tcell.StyleDefault.Foreground(darkFg).Background(cyan).Bold(true),
		TabInactive:       tcell.StyleDefault.Foreground(muted).Background(panelBg),
		Border:            tcell.StyleDefault.Foreground(border).Background(bg),
		BorderActive:      tcell.StyleDefault.Foreground(cyan).Background(bg).Bold(true),
		BorderDrag:        tcell.StyleDefault.Foreground(yellow).Background(bg).Bold(true),
		RowNormal:         base,
		RowSelected:       tcell.StyleDefault.Foreground(tcell.ColorWhite).Background(selBg).Bold(true),
		RowChecked:        tcell.StyleDefault.Foreground(green).Background(bg).Bold(true),
		Muted:             tcell.StyleDefault.Foreground(muted).Background(bg),
		BadgeOK:           tcell.StyleDefault.Foreground(green).Background(bg).Bold(true),
		BadgeUpdate:       tcell.StyleDefault.Foreground(yellow).Background(bg).Bold(true),
		BadgeChecking:     tcell.StyleDefault.Foreground(cyan).Background(bg).Bold(true),
		BadgeWarn:         tcell.StyleDefault.Foreground(yellow).Background(bg),
		BadgeError:        tcell.StyleDefault.Foreground(red).Background(bg).Bold(true),
		SectionTitle:      tcell.StyleDefault.Foreground(cyan).Background(bg).Bold(true),
		KeyHint:           tcell.StyleDefault.Foreground(cyan).Background(headerBg).Bold(true),
		StatusBar:         tcell.StyleDefault.Foreground(fg).Background(statusBg),
		StatusBarBadge:    tcell.StyleDefault.Foreground(darkFg).Background(yellow).Bold(true),
		StatusBarProgress: tcell.StyleDefault.Foreground(cyan).Background(statusBg).Bold(true),
		StatusBarDetail:   tcell.StyleDefault.Foreground(fg).Background(statusBg).Bold(true),
		ProgressBannerBg:  tcell.StyleDefault.Foreground(yellow).Background(panelBg).Bold(true),
		ProgressBannerBar: tcell.StyleDefault.Foreground(cyan).Background(panelBg).Bold(true),
		ProgressBannerSub: tcell.StyleDefault.Foreground(fg).Background(panelBg),
		Footer:            tcell.StyleDefault.Foreground(fg).Background(headerBg),
		FooterAuthor:      tcell.StyleDefault.Foreground(darkFg).Background(yellow).Bold(true),
		ModalBg:           tcell.StyleDefault.Foreground(fg).Background(modalBg),
		ModalTitle:        tcell.StyleDefault.Foreground(cyan).Background(modalBg).Bold(true),
		DiffAdd:           tcell.StyleDefault.Foreground(green).Background(bg),
		DiffDel:           tcell.StyleDefault.Foreground(red).Background(bg),
		DiffHunk:          tcell.StyleDefault.Foreground(cyan).Background(bg).Bold(true),
		DiffMeta:          tcell.StyleDefault.Foreground(fg).Background(bg).Bold(true),
		SearchPrompt:      tcell.StyleDefault.Foreground(yellow).Background(panelBg).Bold(true),
	}
}
