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
		{'ㅊ', ActionCopy},
		{'ｑ', ActionQuit},
		{'１', ActionTab1},
		// Precomposed Hangul syllables fall back via leading choseong
		{'뵤', ActionQuit},
		{'가', ActionRefresh},
		{'나', ActionCycleSort},
	}
	for _, tc := range cases {
		ev := tcell.NewEventKey(tcell.KeyRune, tc.in, tcell.ModNone)
		got := MapKey(ev)
		if got.Action != tc.want {
			t.Errorf("MapKey(%q) = %v, want %v", tc.in, got.Action, tc.want)
		}
	}
}

func TestShiftArrowResizeKeys(t *testing.T) {
	left := MapKey(tcell.NewEventKey(tcell.KeyLeft, 0, tcell.ModShift))
	if left.Action != ActionResizeLeft {
		t.Fatalf("expected ActionResizeLeft for Shift+Left, got %v", left.Action)
	}
	right := MapKey(tcell.NewEventKey(tcell.KeyRight, 0, tcell.ModShift))
	if right.Action != ActionResizeRight {
		t.Fatalf("expected ActionResizeRight for Shift+Right, got %v", right.Action)
	}
}

func TestMouseHitTestTabsIssuesSplitBorderAndWheel(t *testing.T) {
	zones := HitZones{
		IssuesRect:   Rect{X: 70, Y: 0, W: 10, H: 1},
		SplitArea:    Rect{X: 0, Y: 2, W: 100, H: 20},
		SplitBorderX: 52,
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

	clickIssues := tcell.NewEventMouse(74, 0, tcell.Button1, tcell.ModNone)
	if hit := HitTest(clickIssues, zones); hit.Target != MouseTargetIssues {
		t.Fatalf("expected MouseTargetIssues, got %+v", hit)
	}

	clickBorder := tcell.NewEventMouse(52, 10, tcell.Button1, tcell.ModNone)
	if hit := HitTest(clickBorder, zones); hit.Target != MouseTargetSplitBorder {
		t.Fatalf("expected MouseTargetSplitBorder, got %+v", hit)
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

func TestNormalizeShortcutRunesAndMapKeySequence(t *testing.T) {
	// Precomposed Hangul syllable '뵤' -> 'q', 'y' (ActionQuit, ActionConfirm)
	seqQuitYes := MapKeySequence(tcell.NewEventKey(tcell.KeyRune, '뵤', tcell.ModNone))
	if len(seqQuitYes) != 2 || seqQuitYes[0].Action != ActionQuit || seqQuitYes[1].Action != ActionConfirm {
		t.Fatalf("expected '뵤' -> [ActionQuit, ActionConfirm], got %+v", seqQuitYes)
	}

	// Compound jamo 'ㅄ' -> 'q', 't' (ActionQuit, ActionToggleScope)
	seqComp := MapKeySequence(tcell.NewEventKey(tcell.KeyRune, 'ㅄ', tcell.ModNone))
	if len(seqComp) != 2 || seqComp[0].Action != ActionQuit || seqComp[1].Action != ActionToggleScope {
		t.Fatalf("expected 'ㅄ' -> [ActionQuit, ActionToggleScope], got %+v", seqComp)
	}

	// Syllable with jongseong '각' -> 'r', 'k', 'r'
	got := string(NormalizeShortcutRunes('각'))
	if got != "rkr" {
		t.Fatalf("expected NormalizeShortcutRunes('각') = 'rkr', got %q", got)
	}

	// Fullwidth space normalizes to ASCII space
	if gotSpace := string(NormalizeShortcutRunes('\u3000')); gotSpace != " " {
		t.Fatalf("expected fullwidth space -> ' ', got %q", gotSpace)
	}
}
