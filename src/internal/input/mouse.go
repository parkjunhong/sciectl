package input

import "github.com/gdamore/tcell/v2"

// Rect represents a screen hit-test rectangle.
type Rect struct {
	X int
	Y int
	W int
	H int
}

// Contains reports whether (px, py) lies inside the rectangle.
func (r Rect) Contains(px, py int) bool {
	return px >= r.X && px < r.X+r.W && py >= r.Y && py < r.Y+r.H
}

// MouseTarget identifies which UI region received a mouse event.
type MouseTarget int

const (
	MouseTargetNone MouseTarget = iota
	MouseTargetIssues
	MouseTargetSplitBorder
	MouseTargetTab
	MouseTargetListRow
	MouseTargetPreview
)

// MouseHit represents the decoded result of a mouse click or wheel event.
type MouseHit struct {
	Target   MouseTarget
	TabIndex int
	RowIndex int
	Action   Action
}

// HitZones holds screen coordinates populated during layout for mouse hit-testing.
type HitZones struct {
	IssuesRect   Rect
	SplitArea    Rect
	SplitBorderX int
	TabRects     [4]Rect
	ListRect     Rect
	ListHeaderH  int
	PreviewRect  Rect
}

// HitTest resolves a tcell.EventMouse against the active screen layout HitZones.
func HitTest(ev *tcell.EventMouse, zones HitZones) MouseHit {
	if ev == nil {
		return MouseHit{Target: MouseTargetNone}
	}
	x, y := ev.Position()
	btns := ev.Buttons()

	if btns&tcell.WheelUp != 0 {
		if zones.PreviewRect.Contains(x, y) {
			return MouseHit{Target: MouseTargetPreview, Action: ActionScrollPreviewUp}
		}
		return MouseHit{Target: MouseTargetListRow, Action: ActionMoveUp}
	}
	if btns&tcell.WheelDown != 0 {
		if zones.PreviewRect.Contains(x, y) {
			return MouseHit{Target: MouseTargetPreview, Action: ActionScrollPreviewDown}
		}
		return MouseHit{Target: MouseTargetListRow, Action: ActionMoveDown}
	}

	if btns&tcell.Button1 == 0 {
		return MouseHit{Target: MouseTargetNone}
	}

	if zones.IssuesRect.W > 0 && zones.IssuesRect.Contains(x, y) {
		return MouseHit{Target: MouseTargetIssues}
	}

	if zones.SplitBorderX > 0 &&
		zones.SplitArea.Contains(x, y) &&
		x >= zones.SplitBorderX-1 && x <= zones.SplitBorderX+1 {
		return MouseHit{Target: MouseTargetSplitBorder}
	}

	for i := 0; i < 4; i++ {
		if zones.TabRects[i].Contains(x, y) {
			return MouseHit{
				Target:   MouseTargetTab,
				TabIndex: i,
				Action:   ActionTab1 + Action(i),
			}
		}
	}

	if zones.ListRect.Contains(x, y) {
		rowOffset := y - (zones.ListRect.Y + zones.ListHeaderH)
		if rowOffset >= 0 {
			return MouseHit{
				Target:   MouseTargetListRow,
				RowIndex: rowOffset,
				Action:   ActionNone,
			}
		}
	}

	if zones.PreviewRect.Contains(x, y) {
		return MouseHit{Target: MouseTargetPreview}
	}

	return MouseHit{Target: MouseTargetNone}
}
