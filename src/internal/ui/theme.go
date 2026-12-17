package ui

import "github.com/gdamore/tcell/v2"

// Theme defines the TrueColor palette shared across all sciectl TUI components.
type Theme struct {
	Base         tcell.Style
	Header       tcell.Style
	HeaderAccent tcell.Style
	TabActive    tcell.Style
	TabInactive  tcell.Style
	Border       tcell.Style
	BorderActive tcell.Style
	RowNormal    tcell.Style
	RowSelected  tcell.Style
	RowChecked   tcell.Style
	Muted        tcell.Style
	BadgeOK      tcell.Style
	BadgeUpdate  tcell.Style
	BadgeWarn    tcell.Style
	BadgeError   tcell.Style
	SectionTitle tcell.Style
	KeyHint      tcell.Style
	Footer       tcell.Style
	ModalBg      tcell.Style
	ModalTitle   tcell.Style
	DiffAdd      tcell.Style
	DiffDel      tcell.Style
	DiffHunk     tcell.Style
	DiffMeta     tcell.Style
	SearchPrompt tcell.Style
}

// DefaultTheme constructs the high-contrast TrueColor theme aligned with dockmon conventions.
func DefaultTheme() Theme {
	bg := tcell.NewRGBColor(18, 22, 30)
	panelBg := tcell.NewRGBColor(24, 29, 40)
	headerBg := tcell.NewRGBColor(30, 41, 59)
	selBg := tcell.NewRGBColor(37, 99, 235)
	modalBg := tcell.NewRGBColor(28, 34, 46)

	fg := tcell.NewRGBColor(226, 232, 240)
	muted := tcell.NewRGBColor(148, 163, 184)
	cyan := tcell.NewRGBColor(56, 189, 248)
	green := tcell.NewRGBColor(74, 222, 128)
	yellow := tcell.NewRGBColor(250, 204, 21)
	red := tcell.NewRGBColor(248, 113, 113)
	border := tcell.NewRGBColor(71, 85, 105)

	base := tcell.StyleDefault.Foreground(fg).Background(bg)
	return Theme{
		Base:         base,
		Header:       tcell.StyleDefault.Foreground(fg).Background(headerBg).Bold(true),
		HeaderAccent: tcell.StyleDefault.Foreground(cyan).Background(headerBg).Bold(true),
		TabActive:    tcell.StyleDefault.Foreground(tcell.NewRGBColor(15, 23, 42)).Background(cyan).Bold(true),
		TabInactive:  tcell.StyleDefault.Foreground(muted).Background(panelBg),
		Border:       tcell.StyleDefault.Foreground(border).Background(bg),
		BorderActive: tcell.StyleDefault.Foreground(cyan).Background(bg).Bold(true),
		RowNormal:    base,
		RowSelected:  tcell.StyleDefault.Foreground(tcell.ColorWhite).Background(selBg).Bold(true),
		RowChecked:   tcell.StyleDefault.Foreground(green).Background(bg).Bold(true),
		Muted:        tcell.StyleDefault.Foreground(muted).Background(bg),
		BadgeOK:      tcell.StyleDefault.Foreground(green).Background(bg).Bold(true),
		BadgeUpdate:  tcell.StyleDefault.Foreground(yellow).Background(bg).Bold(true),
		BadgeWarn:    tcell.StyleDefault.Foreground(yellow).Background(bg),
		BadgeError:   tcell.StyleDefault.Foreground(red).Background(bg).Bold(true),
		SectionTitle: tcell.StyleDefault.Foreground(cyan).Background(bg).Bold(true),
		KeyHint:      tcell.StyleDefault.Foreground(cyan).Background(headerBg).Bold(true),
		Footer:       tcell.StyleDefault.Foreground(fg).Background(headerBg),
		ModalBg:      tcell.StyleDefault.Foreground(fg).Background(modalBg),
		ModalTitle:   tcell.StyleDefault.Foreground(cyan).Background(modalBg).Bold(true),
		DiffAdd:      tcell.StyleDefault.Foreground(green).Background(bg),
		DiffDel:      tcell.StyleDefault.Foreground(red).Background(bg),
		DiffHunk:     tcell.StyleDefault.Foreground(cyan).Background(bg).Bold(true),
		DiffMeta:     tcell.StyleDefault.Foreground(fg).Background(bg).Bold(true),
		SearchPrompt: tcell.StyleDefault.Foreground(yellow).Background(panelBg).Bold(true),
	}
}
