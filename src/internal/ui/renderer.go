package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/release"
)

// TabID identifies one of the 4 TUI dashboard tabs.
type TabID int

const (
	TabInstalled TabID = iota
	TabCatalogs
	TabComponents
	TabMaintenance
)

// ModalKind identifies the active overlay modal (if any).
type ModalKind int

const (
	ModalNone ModalKind = iota
	ModalTxOptions
	ModalConfirm
	ModalHelp
	ModalQuit
	ModalIssues
	ModalProgress
	ModalSudoPrompt
)

var uiSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// LoadStageItem represents one checklist step in the initial/background loading view.
type LoadStageItem struct {
	Phase  string
	Label  string
	Detail string
	State  int // 0: pending (○), 1: running (⠋), 2: done (✓)
}

// LoadingProgressState holds real-time progress information shown during initial loading.
type LoadingProgressState struct {
	Active       bool
	Title        string
	StartedAt    time.Time
	CurrentLabel string
	Completed    int
	Total        int
	Stages       []LoadStageItem
	Logs         []string
}

// VersionCheckLogLine represents a single timestamped check completion entry displayed in real time.
type VersionCheckLogLine struct {
	Timestamp string
	Status    string // "updatable" | "up-to-date" | "unknown"
	Icon      string
	Text      string
}

// VersionCheckProgressState holds real-time progress state for remote version checking in [1] Installed.
type VersionCheckProgressState struct {
	Active       bool
	StartedAt    time.Time
	Completed    int
	Total        int
	Workers      int
	CurrentItem  string
	UpdatableCnt int
	UpToDateCnt  int
	UnknownCnt   int
	Logs         []VersionCheckLogLine
}

// ProgressModalState holds live state for the in-tool Install/Update/Remove/Rebuild/SelfUpdate dialog.
type ProgressModalState struct {
	Title        string
	Active       bool
	Success      bool
	WarningCount int
	ErrMessage   string
	StartedAt    time.Time
	FinishedAt   time.Time
	CurrentLabel string
	Completed    int
	Total        int
	Logs         []string
	ScrollOffset int
	AutoScroll   bool
}

// SudoModalState holds display state for the in-tool sudo password prompt dialog.
// Raw passwords are never placed in ViewModel; only MaskedLength is exposed for rendering.
type SudoModalState struct {
	JobTitle     string
	MaskedLength int
	Verifying    bool
	ErrMessage   string
}

// InstalledItem represents a single row in [Tab 1] Installed.
type InstalledItem struct {
	Record     manifest.InstalledRecord
	Checked    bool
	Status     string // "checking" | "updatable" | "up-to-date" | "unknown" | ""
	RemoteVer  string
	FailReason string
	CompPath   string
	ManPaths   string
}

// CatalogItem represents a single row in [Tab 2] Catalogs.
type CatalogItem struct {
	Meta    *catalog.Meta
	Checked bool
}

// ComponentItem represents a single row in [Tab 3] Components.
type ComponentItem struct {
	Kind      string // "tool" | "installer" | "command" | "ssh-key"
	ID        string
	Name      string
	External  bool
	Installed bool
	Checked   bool
	Summary   string
	Release   *release.Spec
	DocsURL   string
}

// DiffFileEntry holds unified diff lines for a single refreshed cache file in [Tab 4].
type DiffFileEntry struct {
	Path  string
	Lines []string
}

// MaintenanceState holds [Tab 4] Maintenance data.
type MaintenanceState struct {
	SelectedAction  int // 0=Refresh Cache, 1=Rebuild Dry-Run, 2=Rebuild Apply, 3=Self-Update Check/Apply
	RefreshSummary  string
	DiffEntries     []DiffFileEntry
	RebuildPreview  []string
	CurrentVersion  string
	LatestVersion   string
	SelfUpdatable   bool
	SelfCheckStatus string
}

// TxModalState holds editable transaction options for ModalTxOptions.
type TxModalState struct {
	FocusRow       int
	StepEnabled    [8]bool
	TargetScope    string
	TargetUser     string
	DryRun         bool
	ForceOverwrite bool
	EditingUser    bool
}

// ConfirmToggleOption represents one toggleable boolean option displayed inside ModalConfirm.
type ConfirmToggleOption struct {
	Key           string
	Checked       bool
	IsDestructive bool
	Label         string
	Hint          string
}

// ConfirmModalState holds the Transaction Summary confirmation modal data.
type ConfirmModalState struct {
	Title               string
	Lines               []string
	ToggleEnabled       bool
	ToggleChecked       bool
	ToggleIsDestructive bool
	ToggleLabel         string
	ToggleHint          string
	Toggles             []ConfirmToggleOption
	FocusedToggle       int
	ScrollOffset        int
}

// ViewModel is the read-only snapshot rendered by ui.Render without mutating application state.
type ViewModel struct {
	Version         string
	Hostname        string
	Now             time.Time
	SpinnerFrame    int
	SplitRatio      float64
	DraggingSplit   bool
	SourceMode      config.SourceMode
	SourceLabel     string
	ScopeLabel      string
	ActiveTab       TabID
	StatusMessage   string
	StatusIsError   bool
	StatusIsWarn    bool
	Busy            bool
	BusyMessage     string
	Loading         bool
	LoadingProgress LoadingProgressState
	VersionCheck    VersionCheckProgressState
	SearchActive    bool
	SearchQuery     string
	PreviewScroll   int

	// Tab 1: Installed
	InstalledItems  []InstalledItem
	InstalledCursor int
	InstalledScope  string // "all" | "local" | "global"
	InstalledSort   string // "id" | "time"
	UpdatableOnly   bool
	InstalledTotal  int

	// Tab 2: Catalogs
	CatalogItems   []CatalogItem
	CatalogCursor  int
	CatalogPreview *catalog.TransactionPlan
	CatalogCount   int

	// Tab 3: Components
	ComponentItems  []ComponentItem
	ComponentCursor int
	ComponentFilter string // "all" | "tool" | "installer" | "command" | "ssh-key"
	ComponentCount  int

	// Tab 4: Maintenance
	Maintenance MaintenanceState

	// Modals
	ActiveModal   ModalKind
	TxModal       TxModalState
	ConfirmModal  ConfirmModalState
	ProgressModal ProgressModalState
	SudoModal     SudoModalState
}

// Render draws the complete TUI frame onto screen and returns the computed Layout.
func Render(screen tcell.Screen, vm *ViewModel, theme Theme) Layout {
	w, h := screen.Size()
	layout := ComputeLayout(w, h, vm.SplitRatio)
	screen.Clear()
	FillRect(screen, 0, 0, w, h, theme.Base)

	layout.IssuesBox = renderHeader(screen, layout.Header, vm, theme)
	renderTabBar(screen, layout, vm, theme)

	if vm.LoadingProgress.Active && shouldShowLoadingView(vm) {
		renderLoadingPanel(screen, layout, vm, theme)
	} else {
		switch vm.ActiveTab {
		case TabInstalled:
			layout.ListHeaderH = renderInstalledPanel(screen, layout, vm, theme)
		case TabCatalogs:
			renderCatalogsPanel(screen, layout, vm, theme)
		case TabComponents:
			renderComponentsPanel(screen, layout, vm, theme)
		case TabMaintenance:
			renderMaintenancePanel(screen, layout, vm, theme)
		}
	}

	renderStatusBar(screen, layout.StatusBar, vm, theme)
	renderFooter(screen, layout.Footer, vm, theme)

	switch vm.ActiveModal {
	case ModalTxOptions:
		renderTxOptionsModal(screen, w, h, vm, theme)
	case ModalConfirm:
		renderConfirmModal(screen, w, h, vm, theme)
	case ModalHelp:
		renderHelpModal(screen, w, h, theme)
	case ModalQuit:
		renderQuitModal(screen, w, h, theme)
	case ModalIssues:
		renderIssuesModal(screen, w, h, theme)
	case ModalProgress:
		renderProgressModal(screen, w, h, vm, theme)
	case ModalSudoPrompt:
		renderSudoPromptModal(screen, w, h, vm, theme)
	}

	return layout
}

func shouldShowLoadingView(vm *ViewModel) bool {
	switch vm.ActiveTab {
	case TabInstalled:
		return vm.InstalledTotal == 0
	case TabCatalogs:
		return vm.CatalogCount == 0
	case TabComponents:
		return len(vm.ComponentItems) == 0
	default:
		return false
	}
}

func renderHeader(screen tcell.Screen, box Box, vm *ViewModel, theme Theme) Box {
	FillRect(screen, box.X, box.Y, box.W, box.H, theme.Header)

	now := vm.Now
	if now.IsZero() {
		now = time.Now()
	}
	// Far right: clock (YYYY-MM-DD HH:MM)
	clockTxt := fmt.Sprintf(" %s ", now.Format("2006-01-02 15:04"))
	clockW := DisplayWidth(clockTxt)
	clockX := box.W - clockW
	if clockX < 0 {
		clockX = 0
	}

	// Immediately left of clock: [Issues] clickable badge
	issuesTxt := " [Issues] "
	issuesW := DisplayWidth(issuesTxt)
	issuesX := clockX - issuesW - 1
	issuesBox := Box{}
	if issuesX >= 12 {
		DrawText(screen, issuesX, box.Y, issuesW, issuesTxt, theme.HeaderIssues)
		issuesBox = Box{X: issuesX, Y: box.Y, W: issuesW, H: 1}
	} else {
		issuesX = clockX
	}

	DrawText(screen, clockX, box.Y, clockW, clockTxt, theme.HeaderClock)

	rightLimit := issuesX - 1
	if rightLimit < 4 {
		return issuesBox
	}

	curX := 0
	appPart := fmt.Sprintf(" 🛠️ sciectl %s ", vm.Version)
	appW := DisplayWidth(appPart)
	if curX < rightLimit {
		drawW := minInt(appW, rightLimit-curX)
		DrawText(screen, curX, box.Y, drawW, appPart, theme.Header)
		curX += drawW
	}

	if host := strings.TrimSpace(vm.Hostname); host != "" && curX < rightLimit {
		hostBadge := fmt.Sprintf(" @%s ", host)
		hostW := DisplayWidth(hostBadge)
		if curX+hostW <= rightLimit {
			DrawText(screen, curX, box.Y, hostW, hostBadge, theme.HeaderHost)
			curX += hostW
		}
	}

	if curX < rightLimit {
		frame := uiSpinnerFrames[vm.SpinnerFrame%len(uiSpinnerFrames)]
		switch {
		case vm.VersionCheck.Active:
			pct := versionCheckPercent(vm.VersionCheck)
			badge := " [조회중] "
			if pct >= 0 {
				badge = fmt.Sprintf(" [조회중 %d%%] ", pct)
			}
			badgeW := DisplayWidth(badge)
			if curX+1+badgeW <= rightLimit {
				curX++
				DrawText(screen, curX, box.Y, badgeW, badge, theme.HeaderBusyBadge)
				curX += badgeW
			}
			if curX < rightLimit {
				var detail string
				if cur := strings.TrimSpace(vm.VersionCheck.CurrentItem); cur != "" {
					detail = fmt.Sprintf(" %s (%d/%d) %s", frame, vm.VersionCheck.Completed, vm.VersionCheck.Total, cur)
				} else {
					detail = fmt.Sprintf(" %s 원격 버전 조회 (%d/%d)", frame, vm.VersionCheck.Completed, vm.VersionCheck.Total)
				}
				DrawText(screen, curX, box.Y, rightLimit-curX, detail, theme.HeaderAccent)
			}
		case vm.Busy || vm.Loading:
			badge := " [작업중] "
			badgeW := DisplayWidth(badge)
			if curX+1+badgeW <= rightLimit {
				curX++
				DrawText(screen, curX, box.Y, badgeW, badge, theme.HeaderBusyBadge)
				curX += badgeW
			}
			if curX < rightLimit {
				busyText := vm.BusyMessage
				if busyText == "" {
					busyText = "데이터를 불러오는 중..."
				}
				DrawText(screen, curX, box.Y, rightLimit-curX, fmt.Sprintf(" %s %s", frame, busyText), theme.HeaderAccent)
			}
		default:
			modeTag := fmt.Sprintf("Remote: %s", vm.SourceLabel)
			if vm.SourceMode == config.SourceLocal {
				modeTag = fmt.Sprintf("Local: %s", vm.SourceLabel)
			}
			meta := fmt.Sprintf(" │ %s │ Scope: %s", modeTag, vm.ScopeLabel)
			DrawText(screen, curX, box.Y, rightLimit-curX, meta, theme.Header)
		}
	}

	return issuesBox
}

func renderTabBar(screen tcell.Screen, layout Layout, vm *ViewModel, theme Theme) {
	frame := uiSpinnerFrames[vm.SpinnerFrame%len(uiSpinnerFrames)]
	instLabel := fmt.Sprintf(" [1] Installed (%d)", vm.InstalledTotal)
	if vm.LoadingProgress.Active && vm.InstalledTotal == 0 {
		instLabel = fmt.Sprintf(" [1] %s Loading...", frame)
	} else if vm.VersionCheck.Active {
		pct := versionCheckPercent(vm.VersionCheck)
		if pct >= 0 {
			full := fmt.Sprintf(" [1] %s Installed (%d/%d · %d%%)", frame, vm.VersionCheck.Completed, vm.VersionCheck.Total, pct)
			if DisplayWidth(full) <= layout.TabBoxes[0].W {
				instLabel = full
			} else {
				instLabel = fmt.Sprintf(" [1] %s Installed %d%%", frame, pct)
			}
		} else {
			instLabel = fmt.Sprintf(" [1] %s Installed...", frame)
		}
	}
	catLabel := fitTabLabel(
		layout.TabBoxes[1].W,
		fmt.Sprintf(" [2] Catalogs (%d)", vm.CatalogCount),
		fmt.Sprintf(" [2] Catalogs(%d)", vm.CatalogCount),
		fmt.Sprintf(" [2] Cat (%d)", vm.CatalogCount),
	)
	if vm.LoadingProgress.Active && vm.CatalogCount == 0 {
		catLabel = fitTabLabel(
			layout.TabBoxes[1].W,
			fmt.Sprintf(" [2] %s Catalogs", frame),
			fmt.Sprintf(" [2] %s Cat", frame),
		)
	}

	compCount := vm.ComponentCount
	if compCount == 0 && len(vm.ComponentItems) > 0 {
		compCount = len(vm.ComponentItems)
	}
	compLabel := fitTabLabel(
		layout.TabBoxes[2].W,
		fmt.Sprintf(" [3] Components (%d)", compCount),
		fmt.Sprintf(" [3] Components(%d)", compCount),
		fmt.Sprintf(" [3] Comp (%d)", compCount),
	)
	if vm.LoadingProgress.Active && compCount == 0 {
		compLabel = fitTabLabel(
			layout.TabBoxes[2].W,
			fmt.Sprintf(" [3] %s Components", frame),
			fmt.Sprintf(" [3] %s Comp", frame),
		)
	}

	labels := [4]string{
		instLabel,
		catLabel,
		compLabel,
		" [4] Maintenance",
	}
	for i := 0; i < 4; i++ {
		tb := layout.TabBoxes[i]
		style := theme.TabInactive
		if TabID(i) == vm.ActiveTab {
			style = theme.TabActive
		}
		FillRect(screen, tb.X, tb.Y, tb.W, tb.H, style)
		DrawText(screen, tb.X, tb.Y, tb.W, labels[i], style)
	}
}

func fitTabLabel(maxW int, candidates ...string) string {
	for _, cand := range candidates {
		if DisplayWidth(cand) <= maxW {
			return cand
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	return candidates[len(candidates)-1]
}

func renderLoadingPanel(screen tcell.Screen, layout Layout, vm *ViewModel, theme Theme) {
	left := layout.LeftPane
	right := layout.RightPane

	frame := uiSpinnerFrames[vm.SpinnerFrame%len(uiSpinnerFrames)]
	lp := vm.LoadingProgress
	elapsed := 0.0
	if !lp.StartedAt.IsZero() {
		now := vm.Now
		if now.IsZero() {
			now = time.Now()
		}
		elapsed = now.Sub(lp.StartedAt).Seconds()
		if elapsed < 0 {
			elapsed = 0
		}
	}

	leftBorder := theme.BadgeUpdate
	rightBorder := theme.BorderActive
	if vm.DraggingSplit {
		leftBorder = theme.BorderDrag
		rightBorder = theme.BorderDrag
	}

	DrawBox(screen, left.X, left.Y, left.W, left.H, fmt.Sprintf("%s 초기 데이터 로딩 중... (%.1fs)", frame, elapsed), leftBorder, theme.BadgeUpdate)
	DrawBox(screen, right.X, right.Y, right.W, right.H, "실시간 로딩 작업 로그", rightBorder, theme.SectionTitle)

	// Left pane: title, progress bar, current task, 4-stage checklist
	x := left.X + 2
	innerW := left.W - 4
	y := left.Y + 2
	maxY := left.Y + left.H - 1
	if innerW >= 10 {
		title := lp.Title
		if title == "" {
			title = "sciectl 환경 및 레지스트리 초기화"
		}
		if y < maxY {
			DrawText(screen, x, y, innerW, fmt.Sprintf("%s %s", frame, title), theme.BadgeUpdate)
			y++
		}
		if y < maxY {
			barW := minInt(28, maxInt(10, innerW-20))
			bar := BuildProgressBar(barW, lp.Completed, lp.Total, vm.SpinnerFrame)
			DrawText(screen, x, y, innerW, bar, theme.SectionTitle)
			y++
		}
		if y < maxY && lp.CurrentLabel != "" {
			DrawText(screen, x, y, innerW, "현재 작업: "+lp.CurrentLabel, theme.RowNormal)
			y += 2
		}
		if y < maxY && len(lp.Stages) > 0 {
			DrawText(screen, x, y, innerW, "진행 단계:", theme.SectionTitle)
			y++
			for _, st := range lp.Stages {
				if y >= maxY {
					break
				}
				icon := "○"
				style := theme.Muted
				switch st.State {
				case 1:
					icon = frame
					style = theme.BadgeUpdate
				case 2:
					icon = "✓"
					style = theme.BadgeOK
				}
				line := fmt.Sprintf("  %s %s", icon, st.Label)
				if st.Detail != "" {
					line += "  (" + st.Detail + ")"
				}
				DrawText(screen, x, y, innerW, line, style)
				y++
			}
		}
	}

	// Right pane: real-time loading log stream
	rx := right.X + 2
	rW := right.W - 4
	rMaxLines := right.H - 2
	if rW >= 10 && rMaxLines >= 1 {
		logs := lp.Logs
		start := 0
		if len(logs) > rMaxLines {
			start = len(logs) - rMaxLines
		}
		for row := 0; row < rMaxLines && start+row < len(logs); row++ {
			ln := logs[start+row]
			st := theme.Muted
			if strings.Contains(ln, "✓") || strings.Contains(ln, "완료") {
				st = theme.BadgeOK
			} else if strings.Contains(ln, "실패") || strings.Contains(ln, "오류") {
				st = theme.BadgeError
			} else if strings.Contains(ln, "중...") {
				st = theme.RowNormal
			}
			DrawText(screen, rx, right.Y+1+row, rW, ln, st)
		}
	}
}

func renderStatusBar(screen tcell.Screen, box Box, vm *ViewModel, theme Theme) {
	FillRect(screen, box.X, box.Y, box.W, box.H, theme.StatusBar)
	if box.W < 4 {
		return
	}

	if vm.VersionCheck.Active {
		frame := uiSpinnerFrames[vm.SpinnerFrame%len(uiSpinnerFrames)]
		elapsed := elapsedSeconds(vm.VersionCheck.StartedAt, vm.Now)
		curX := box.X

		badge := fmt.Sprintf(" %s 조회중 ", frame)
		badgeW := DisplayWidth(badge)
		if badgeW < box.W {
			DrawText(screen, curX, box.Y, badgeW, badge, theme.StatusBarBadge)
			curX += badgeW
		}

		var progText string
		if box.W >= 72 {
			barW := 12
			if box.W < 96 {
				barW = 8
			}
			progText = fmt.Sprintf(" %s · %.1fs", BuildProgressBar(barW, vm.VersionCheck.Completed, vm.VersionCheck.Total, vm.SpinnerFrame), elapsed)
		} else if pct := versionCheckPercent(vm.VersionCheck); pct >= 0 {
			progText = fmt.Sprintf(" %d%% (%d/%d · %.1fs)", pct, vm.VersionCheck.Completed, vm.VersionCheck.Total, elapsed)
		} else {
			progText = fmt.Sprintf(" %.1fs", elapsed)
		}
		progW := DisplayWidth(progText)
		if curX < box.X+box.W {
			drawW := minInt(progW, box.X+box.W-curX)
			DrawText(screen, curX, box.Y, drawW, progText, theme.StatusBarProgress)
			curX += drawW
		}

		if curX < box.X+box.W-2 {
			curItem := strings.TrimSpace(vm.VersionCheck.CurrentItem)
			detail := " │ 설치 항목 원격 최신 버전 병렬 조회 중..."
			if curItem != "" {
				detail = fmt.Sprintf(" │ 현재: %s 원격 최신 버전 조회 중", curItem)
			}
			DrawText(screen, curX, box.Y, box.X+box.W-curX, detail, theme.StatusBarDetail)
		}
		return
	}

	if vm.Busy || vm.Loading {
		frame := uiSpinnerFrames[vm.SpinnerFrame%len(uiSpinnerFrames)]
		busyText := vm.BusyMessage
		if busyText == "" {
			busyText = "데이터를 불러오는 중..."
		}
		curX := box.X
		badge := fmt.Sprintf(" %s 작업중 ", frame)
		badgeW := DisplayWidth(badge)
		if badgeW < box.W {
			DrawText(screen, curX, box.Y, badgeW, badge, theme.StatusBarBadge)
			curX += badgeW
		}
		if box.W >= 80 && curX+12 < box.X+box.W {
			pulse := " " + buildPulseBar(6, vm.SpinnerFrame)
			pw := DisplayWidth(pulse)
			DrawText(screen, curX, box.Y, pw, pulse, theme.StatusBarProgress)
			curX += pw
		}
		if curX < box.X+box.W {
			DrawText(screen, curX, box.Y, box.X+box.W-curX, " "+busyText, theme.StatusBarDetail)
		}
		return
	}

	statusStyle := theme.StatusBar
	var msg string
	if vm.StatusMessage != "" {
		msg = " " + vm.StatusMessage
		if vm.StatusIsError {
			statusStyle = tcell.StyleDefault.Foreground(tcell.NewRGBColor(247, 118, 142)).Background(tcell.NewRGBColor(36, 40, 59)).Bold(true)
		} else if vm.StatusIsWarn {
			statusStyle = tcell.StyleDefault.Foreground(tcell.NewRGBColor(224, 175, 104)).Background(tcell.NewRGBColor(36, 40, 59)).Bold(true)
		} else {
			statusStyle = tcell.StyleDefault.Foreground(tcell.NewRGBColor(158, 206, 106)).Background(tcell.NewRGBColor(36, 40, 59))
		}
	} else {
		msg = fmt.Sprintf(" ✅ 준비 완료 │ 설치 항목 %d개 · 카탈로그 %d개 · [Shift+←→/경계드래그] 패널 폭 조절", vm.InstalledTotal, vm.CatalogCount)
	}
	DrawText(screen, box.X, box.Y, box.W, msg, statusStyle)
}

func versionCheckPercent(vc VersionCheckProgressState) int {
	if vc.Total <= 0 {
		return -1
	}
	pct := vc.Completed * 100 / vc.Total
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func elapsedSeconds(startedAt, now time.Time) float64 {
	if startedAt.IsZero() {
		return 0
	}
	if now.IsZero() {
		now = time.Now()
	}
	sec := now.Sub(startedAt).Seconds()
	if sec < 0 {
		return 0
	}
	return sec
}

func buildPulseBar(width, spinnerFrame int) string {
	if width < 4 {
		width = 4
	}
	pos := spinnerFrame % width
	var b strings.Builder
	b.WriteByte('[')
	for i := 0; i < width; i++ {
		if i == pos || i == (pos+1)%width {
			b.WriteRune('▓')
		} else {
			b.WriteRune('░')
		}
	}
	b.WriteByte(']')
	return b.String()
}

func renderFooter(screen tcell.Screen, box Box, vm *ViewModel, theme Theme) {
	FillRect(screen, box.X, box.Y, box.W, box.H, theme.Footer)

	var menu string
	switch vm.ActiveTab {
	case TabInstalled:
		menu = " [1-4]탭 [Space]선택 [u]업데이트 [d]제거 [r]갱신 [Shift+←→]폭 [?]도움말 [q]종료"
	case TabCatalogs:
		menu = " [Space]선택 [Enter]설치옵션 [a]전체 [/]검색 [r]갱신 [Shift+←→]폭 [?]도움말 [q]종료"
	case TabComponents:
		menu = " [f]유형 [/]검색 [Space]선택 [t]범위 [i]설치 [r]갱신 [Shift+←→]폭 [?]도움말 [q]종료"
	case TabMaintenance:
		menu = " [Enter]실행 [r]캐시 [p]미리보기 [b]보정 [m]업데이트 [Shift+←→]폭 [?]도움말 [q]종료"
	}

	authorBadge := " " + config.AuthorEmail + " "
	menuW := DisplayWidth(menu)
	authorW := DisplayWidth(authorBadge)

	// Narrow width policy: prioritize menu visibility over author email badge.
	if box.W >= menuW+authorW+1 {
		DrawText(screen, box.X, box.Y, box.W-authorW-1, menu, theme.Footer)
		DrawText(screen, box.X+box.W-authorW, box.Y, authorW, authorBadge, theme.FooterAuthor)
	} else {
		DrawText(screen, box.X, box.Y, box.W, menu, theme.Footer)
	}
}

// BuildProgressBar builds a Unicode block progress bar (determinate or indeterminate pulse).
func BuildProgressBar(width, completed, total, spinnerFrame int) string {
	if width < 6 {
		width = 6
	}
	if total > 0 {
		pct := completed * 100 / total
		if pct > 100 {
			pct = 100
		}
		filled := completed * width / total
		if filled > width {
			filled = width
		}
		if filled < 0 {
			filled = 0
		}
		return fmt.Sprintf("[%s%s] %3d%% (%d/%d)", strings.Repeat("█", filled), strings.Repeat("░", width-filled), pct, completed, total)
	}
	pos := spinnerFrame % width
	var b strings.Builder
	b.WriteByte('[')
	for i := 0; i < width; i++ {
		if i == pos || i == (pos+1)%width || i == (pos+2)%width {
			b.WriteRune('▓')
		} else {
			b.WriteRune('░')
		}
	}
	b.WriteString("] 진행 중...")
	return b.String()
}

func paneBorders(vm *ViewModel, theme Theme) (left, right tcell.Style) {
	if vm.DraggingSplit {
		return theme.BorderDrag, theme.BorderDrag
	}
	return theme.BorderActive, theme.Border
}

func computeScrollWindow(cursor, total, visibleRows int) int {
	if visibleRows <= 0 || total <= visibleRows {
		return 0
	}
	start := 0
	if cursor >= visibleRows {
		start = cursor - visibleRows + 1
	}
	if start+visibleRows > total {
		start = total - visibleRows
	}
	if start < 0 {
		start = 0
	}
	return start
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
