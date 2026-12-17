package input

import (
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestKorean2BulsikAndFullwidthNormalization(t *testing.T) {
	cases := []struct {
		in   rune
		want Action
	}{
		{'ㅂ', ActionQuit},
		{'ㅕ', ActionUpdate},
		{'ㅇ', ActionDelete},
		{'ㅑ', ActionInstall},
		{'ㄱ', ActionRefresh},
		{'ㅅ', ActionToggleScope},
		{'ㄴ', ActionCycleSort},
		{'ㅁ', ActionSelectAll},
		{'ｑ', ActionQuit},
		{'１', ActionTab1},
	}
	for _, tc := range cases {
		ev := tcell.NewEventKey(tcell.KeyRune, tc.in, tcell.ModNone)
		got := MapKey(ev)
		if got.Action != tc.want {
			t.Errorf("MapKey(%q) = %v, want %v", tc.in, got.Action, tc.want)
		}
	}
}

func TestMouseHitTestTabsAndWheel(t *testing.T) {
	zones := HitZones{
		TabRects: [4]Rect{
			{X: 0, Y: 1, W: 18, H: 1},
			{X: 19, Y: 1, W: 18, H: 1},
			{X: 38, Y: 1, W: 18, H: 1},
			{X: 57, Y: 1, W: 18, H: 1},
		},
		ListRect:    Rect{X: 0, Y: 3, W: 40, H: 15},
		ListHeaderH: 2,
		PreviewRect: Rect{X: 41, Y: 3, W: 39, H: 15},
	}

	clickTab2 := tcell.NewEventMouse(22, 1, tcell.Button1, tcell.ModNone)
	hit := HitTest(clickTab2, zones)
	if hit.Target != MouseTargetTab || hit.TabIndex != 1 || hit.Action != ActionTab2 {
		t.Fatalf("unexpected tab2 hit: %+v", hit)
	}

	clickRow := tcell.NewEventMouse(5, 7, tcell.Button1, tcell.ModNone)
	rowHit := HitTest(clickRow, zones)
	if rowHit.Target != MouseTargetListRow || rowHit.RowIndex != 2 {
		t.Fatalf("unexpected list row hit: %+v", rowHit)
	}

	wheelPreview := tcell.NewEventMouse(50, 8, tcell.WheelDown, tcell.ModNone)
	wHit := HitTest(wheelPreview, zones)
	if wHit.Target != MouseTargetPreview || wHit.Action != ActionScrollPreviewDown {
		t.Fatalf("unexpected wheel hit: %+v", wHit)
	}
}
