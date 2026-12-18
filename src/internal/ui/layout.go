package ui

import "github.com/parkjunhong/sciectl/src/internal/config"

// Box represents a layout rectangle in terminal coordinates.
type Box struct {
	X int
	Y int
	W int
	H int
}

// Layout holds computed screen regions for the responsive 4-tab split-pane dashboard.
type Layout struct {
	Width        int
	Height       int
	Header       Box
	IssuesBox    Box
	TabBar       Box
	SplitArea    Box
	SplitBorderX int
	LeftPane     Box
	RightPane    Box
	ListHeaderH  int
	StatusBar    Box
	Footer       Box
	TabBoxes     [4]Box
	IsStacked    bool
}

// ComputeLayout computes responsive split panes using splitRatio (side-by-side when width >= 88, stacked when narrow).
func ComputeLayout(width, height int, splitRatio float64) Layout {
	if width < 20 {
		width = 20
	}
	if height < 10 {
		height = 10
	}
	if splitRatio <= 0 {
		splitRatio = config.DefaultSplitRatio
	}
	if splitRatio < config.MinSplitRatio {
		splitRatio = config.MinSplitRatio
	}
	if splitRatio > config.MaxSplitRatio {
		splitRatio = config.MaxSplitRatio
	}

	l := Layout{
		Width:        width,
		Height:       height,
		Header:       Box{X: 0, Y: 0, W: width, H: 1},
		TabBar:       Box{X: 0, Y: 1, W: width, H: 1},
		StatusBar:    Box{X: 0, Y: height - 2, W: width, H: 1},
		Footer:       Box{X: 0, Y: height - 1, W: width, H: 1},
		SplitBorderX: -1,
		ListHeaderH:  2,
	}

	bodyY := 2
	bodyH := height - 4
	if bodyH < 4 {
		bodyH = 4
	}
	l.SplitArea = Box{X: 0, Y: bodyY, W: width, H: bodyH}

	if width >= 88 {
		leftW := int(float64(width) * splitRatio)
		minLeft := 28
		minRight := 26
		if leftW < minLeft {
			leftW = minLeft
		}
		if leftW > width-minRight {
			leftW = width - minRight
		}
		l.LeftPane = Box{X: 0, Y: bodyY, W: leftW, H: bodyH}
		l.RightPane = Box{X: leftW, Y: bodyY, W: width - leftW, H: bodyH}
		l.SplitBorderX = leftW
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
