package ui

// Box represents a layout rectangle in terminal coordinates.
type Box struct {
	X int
	Y int
	W int
	H int
}

// Layout holds computed screen regions for the responsive 4-tab split-pane dashboard.
type Layout struct {
	Width     int
	Height    int
	Header    Box
	TabBar    Box
	LeftPane  Box
	RightPane Box
	Footer    Box
	TabBoxes  [4]Box
	IsStacked bool
}

// ComputeLayout computes responsive split panes (side-by-side when width >= 88, stacked when narrow).
func ComputeLayout(width, height int) Layout {
	if width < 20 {
		width = 20
	}
	if height < 10 {
		height = 10
	}
	l := Layout{
		Width:  width,
		Height: height,
		Header: Box{X: 0, Y: 0, W: width, H: 1},
		TabBar: Box{X: 0, Y: 1, W: width, H: 1},
		Footer: Box{X: 0, Y: height - 1, W: width, H: 1},
	}

	bodyY := 2
	bodyH := height - 3
	if bodyH < 4 {
		bodyH = 4
	}

	if width >= 88 {
		leftW := width * 52 / 100
		if leftW < 38 {
			leftW = 38
		}
		if leftW > width-34 {
			leftW = width - 34
		}
		l.LeftPane = Box{X: 0, Y: bodyY, W: leftW, H: bodyH}
		l.RightPane = Box{X: leftW, Y: bodyY, W: width - leftW, H: bodyH}
		l.IsStacked = false
	} else {
		topH := bodyH * 55 / 100
		if topH < 4 {
			topH = 4
		}
		l.LeftPane = Box{X: 0, Y: bodyY, W: width, H: topH}
		l.RightPane = Box{X: 0, Y: bodyY + topH, W: width, H: bodyH - topH}
		l.IsStacked = true
	}

	tabW := width / 4
	for i := 0; i < 4; i++ {
		w := tabW
		if i == 3 {
			w = width - tabW*3
		}
		l.TabBoxes[i] = Box{X: i * tabW, Y: 1, W: w, H: 1}
	}
	return l
}
