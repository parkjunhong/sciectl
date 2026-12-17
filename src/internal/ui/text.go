package ui

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

// SanitizeText replaces newlines/tabs with spaces and strips control characters.
func SanitizeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if r < 32 || r == 127 {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// DisplayWidth calculates terminal cell width using Unicode grapheme clusters (CJK/emoji safe).
func DisplayWidth(s string) int {
	return uniseg.StringWidth(s)
}

// TruncateDisplay truncates s so its terminal cell width does not exceed maxW.
func TruncateDisplay(s string, maxW int, ellipsis string) string {
	if maxW <= 0 {
		return ""
	}
	if DisplayWidth(s) <= maxW {
		return s
	}
	ellW := DisplayWidth(ellipsis)
	if ellipsis == "" || ellW >= maxW {
		return takeDisplayWidth(s, maxW)
	}
	return takeDisplayWidth(s, maxW-ellW) + ellipsis
}

// PadDisplay fits s to exactly width terminal cells (padding right or truncating with ellipsis).
func PadDisplay(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = SanitizeText(s)
	w := DisplayWidth(s)
	if w == width {
		return s
	}
	if w < width {
		return s + strings.Repeat(" ", width-w)
	}
	trunc := TruncateDisplay(s, width, "…")
	tw := DisplayWidth(trunc)
	if tw < width {
		return trunc + strings.Repeat(" ", width-tw)
	}
	return trunc
}

func takeDisplayWidth(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	var out strings.Builder
	used := 0
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		cw := g.Width()
		if used+cw > maxW {
			break
		}
		out.WriteString(g.Str())
		used += cw
	}
	return out.String()
}

// DrawText renders s at (x, y) within maxW cells without overflowing into adjacent columns.
func DrawText(screen tcell.Screen, x, y, maxW int, s string, style tcell.Style) {
	if maxW <= 0 {
		return
	}
	clean := TruncateDisplay(SanitizeText(s), maxW, "…")
	col := x
	g := uniseg.NewGraphemes(clean)
	for g.Next() {
		cw := g.Width()
		if cw <= 0 {
			continue
		}
		if col+cw > x+maxW {
			break
		}
		runes := []rune(g.Str())
		if len(runes) > 0 {
			screen.SetContent(col, y, runes[0], runes[1:], style)
		}
		col += cw
	}
}

// FillRect fills a rectangular area with spaces using style.
func FillRect(screen tcell.Screen, x, y, w, h int, style tcell.Style) {
	for row := y; row < y+h; row++ {
		for col := x; col < x+w; col++ {
			screen.SetContent(col, row, ' ', nil, style)
		}
	}
}

// DrawBox draws a Unicode single-line box with an optional title.
func DrawBox(screen tcell.Screen, x, y, w, h int, title string, borderStyle, titleStyle tcell.Style) {
	if w < 2 || h < 2 {
		return
	}
	screen.SetContent(x, y, '┌', nil, borderStyle)
	screen.SetContent(x+w-1, y, '┐', nil, borderStyle)
	screen.SetContent(x, y+h-1, '└', nil, borderStyle)
	screen.SetContent(x+w-1, y+h-1, '┘', nil, borderStyle)
	for col := x + 1; col < x+w-1; col++ {
		screen.SetContent(col, y, '─', nil, borderStyle)
		screen.SetContent(col, y+h-1, '─', nil, borderStyle)
	}
	for row := y + 1; row < y+h-1; row++ {
		screen.SetContent(x, row, '│', nil, borderStyle)
		screen.SetContent(x+w-1, row, '│', nil, borderStyle)
	}
	if title != "" && w > 4 {
		DrawText(screen, x+2, y, w-4, " "+title+" ", titleStyle)
	}
}
