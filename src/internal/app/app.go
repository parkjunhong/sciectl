package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/input"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/selfupdate"
	"github.com/parkjunhong/sciectl/src/internal/tx"
	"github.com/parkjunhong/sciectl/src/internal/ui"
)

const issuesURL = "https://github.com/parkjunhong/sciectl/issues"

// Options configures initial TUI startup behavior.
type Options struct {
	InitialTab   ui.TabID
	Screen       tcell.Screen // Optional injected screen (e.g. SimulationScreen in tests)
	WaitForEnter bool
	Stdin        io.Reader
	Stdout       io.Writer
}

// App manages the tcell/v2 TUI event loop, state, background goroutines, and in-tool progress dialogs.
type App struct {
	cfg         *config.RuntimeConfig
	engine      *tx.Engine
	selfUpdater *selfupdate.Updater
	opts        Options
	state       *State
	theme       ui.Theme
	screen      tcell.Screen
	layoutMu    sync.RWMutex
	lastLayout  ui.Layout
	redrawCh    chan struct{}
	wg          sync.WaitGroup

	// Optional test hooks overriding real sudo checks/authentication.
	sudoCheckFn func(ctx context.Context) bool
	sudoAuthFn  func(ctx context.Context, password []byte) error
}

// New constructs a new TUI App instance.
func New(cfg *config.RuntimeConfig, eng *tx.Engine, updater *selfupdate.Updater, opts Options) *App {
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	return &App{
		cfg:         cfg,
		engine:      eng,
		selfUpdater: updater,
		opts:        opts,
		state:       newState(cfg, opts.InitialTab),
		theme:       ui.DefaultTheme(),
		redrawCh:    make(chan struct{}, 1),
	}
}

func (a *App) notifyRedraw() {
	select {
	case a.redrawCh <- struct{}{}:
	default:
	}
}

// Run initializes tcell.Screen and runs the TUI event loop until exit or cancellation.
func (a *App) Run(parentCtx context.Context) error {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	var screen tcell.Screen
	if a.opts.Screen != nil {
		screen = a.opts.Screen
	} else {
		var err error
		screen, err = tcell.NewScreen()
		if err != nil {
			return fmt.Errorf("터미널 화면 초기화 실패: %w", err)
		}
		if err := screen.Init(); err != nil {
			return fmt.Errorf("tcell 초기화 실패: %w", err)
		}
		defer screen.Fini()
	}
	a.screen = screen
	screen.SetStyle(a.theme.Base)
	screen.EnableMouse()
	screen.Clear()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	evCh := make(chan tcell.Event, 64)
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		for {
			ev := screen.PollEvent()
			if ev == nil {
				return
			}
			select {
			case evCh <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()

	// Trigger staged initial non-blocking load with live progress visualization.
	a.runInitialLoadAsync(ctx)

	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()

	lastClockMinute := time.Now().Minute()
	a.draw()

	for {
		select {
		case <-ctx.Done():
			cancel()
			a.wg.Wait()
			return nil
		case <-sigCh:
			cancel()
			a.wg.Wait()
			return nil
		case now := <-ticker.C:
			needDraw := false
			a.state.mu.Lock()
			a.state.now = now
			if a.state.loadingCount > 0 || a.state.loadingProgress.Active || a.state.progressModal.Active || a.state.versionCheck.Active || a.state.sudoModal.Verifying {
				a.state.spinnerFrame++
				needDraw = true
			}
			a.state.mu.Unlock()
			if now.Minute() != lastClockMinute {
				lastClockMinute = now.Minute()
				needDraw = true
			}
			if needDraw {
				a.draw()
			}
		case <-a.redrawCh:
			a.draw()
		case ev := <-evCh:
			if a.handleEvent(ctx, ev) {
				cancel()
				a.wg.Wait()
				return nil
			}
			a.draw()
		}
	}
}

func (a *App) setLastLayout(l ui.Layout) {
	a.layoutMu.Lock()
	a.lastLayout = l
	a.layoutMu.Unlock()
}

func (a *App) getLastLayout() ui.Layout {
	a.layoutMu.RLock()
	l := a.lastLayout
	a.layoutMu.RUnlock()
	return l
}

func (a *App) draw() {
	vm := a.state.BuildViewModel(a.cfg, a.engine.Source())
	a.setLastLayout(ui.Render(a.screen, vm, a.theme))
	a.screen.Show()
}

func (a *App) hitZones() input.HitZones {
	layout := a.getLastLayout()
	hz := input.HitZones{
		IssuesRect: input.Rect{
			X: layout.IssuesBox.X,
			Y: layout.IssuesBox.Y,
			W: layout.IssuesBox.W,
			H: layout.IssuesBox.H,
		},
		SplitArea: input.Rect{
			X: layout.SplitArea.X,
			Y: layout.SplitArea.Y,
			W: layout.SplitArea.W,
			H: layout.SplitArea.H,
		},
		SplitBorderX: layout.SplitBorderX,
		ListRect: input.Rect{
			X: layout.LeftPane.X,
			Y: layout.LeftPane.Y,
			W: layout.LeftPane.W,
			H: layout.LeftPane.H,
		},
		ListHeaderH: maxListHeaderH(layout.ListHeaderH),
		PreviewRect: input.Rect{
			X: layout.RightPane.X,
			Y: layout.RightPane.Y,
			W: layout.RightPane.W,
			H: layout.RightPane.H,
		},
	}
	for i := 0; i < 4; i++ {
		tb := layout.TabBoxes[i]
		hz.TabRects[i] = input.Rect{X: tb.X, Y: tb.Y, W: tb.W, H: tb.H}
	}
	return hz
}

func maxListHeaderH(h int) int {
	if h <= 0 {
		return 2
	}
	return h
}

// handleEvent processes a single tcell event; returns true when the app should exit.
func (a *App) handleEvent(ctx context.Context, ev tcell.Event) bool {
	switch e := ev.(type) {
	case *tcell.EventResize:
		a.screen.Sync()
		return false
	case *tcell.EventMouse:
		return a.handleMouse(ctx, e)
	case *tcell.EventKey:
		return a.handleKey(ctx, e)
	default:
		return false
	}
}

func (a *App) handleMouse(ctx context.Context, ev *tcell.EventMouse) bool {
	a.state.mu.RLock()
	modal := a.state.activeModal
	dragging := a.state.draggingSplit
	a.state.mu.RUnlock()

	if modal != ui.ModalNone {
		if modal == ui.ModalProgress {
			btns := ev.Buttons()
			if btns&tcell.WheelUp != 0 {
				a.scrollProgressModal(-3)
			} else if btns&tcell.WheelDown != 0 {
				a.scrollProgressModal(3)
			}
		} else if modal == ui.ModalConfirm {
			btns := ev.Buttons()
			if btns&tcell.WheelUp != 0 {
				a.scrollConfirmModal(-2)
			} else if btns&tcell.WheelDown != 0 {
				a.scrollConfirmModal(2)
			}
		}
		return false
	}

	mx, _ := ev.Position()
	btns := ev.Buttons()

	// Continue or finalize active split-border drag.
	if dragging {
		layout := a.getLastLayout()
		if btns&tcell.Button1 != 0 && layout.SplitArea.W > 0 {
			ratio := float64(mx-layout.SplitArea.X) / float64(layout.SplitArea.W)
			a.setSplitRatio(ratio, false)
			return false
		}
		a.state.mu.Lock()
		a.state.draggingSplit = false
		scope := a.state.txModal.TargetScope
		a.state.mu.Unlock()
		a.saveSettingsScope(scope)
		return false
	}

	hit := input.HitTest(ev, a.hitZones())
	switch hit.Target {
	case input.MouseTargetIssues:
		a.state.mu.Lock()
		a.state.activeModal = ui.ModalIssues
		a.state.mu.Unlock()
	case input.MouseTargetSplitBorder:
		a.state.mu.Lock()
		a.state.draggingSplit = true
		a.state.mu.Unlock()
	case input.MouseTargetTab:
		a.switchTab(ctx, ui.TabID(hit.TabIndex))
	case input.MouseTargetPreview:
		if hit.Action == input.ActionScrollPreviewUp {
			a.scrollPreview(-2)
		} else if hit.Action == input.ActionScrollPreviewDown {
			a.scrollPreview(2)
		}
	case input.MouseTargetListRow:
		if hit.Action == input.ActionMoveUp {
			a.moveCursor(ctx, -1)
		} else if hit.Action == input.ActionMoveDown {
			a.moveCursor(ctx, 1)
		} else {
			a.selectListRow(ctx, hit.RowIndex)
		}
	}
	return false
}

func (a *App) handleKey(ctx context.Context, ev *tcell.EventKey) bool {
	if ev.Key() == tcell.KeyCtrlC {
		return true
	}

	a.state.mu.RLock()
	modal := a.state.activeModal
	searching := a.state.searchActive
	editingUser := modal == ui.ModalTxOptions && a.state.txModal.EditingUser
	a.state.mu.RUnlock()

	// Preserve raw UTF-8/ASCII text input for interactive text fields.
	if modal == ui.ModalSudoPrompt || editingUser {
		return a.handleRawModalInput(ctx, modal, ev)
	}
	if modal == ui.ModalNone && searching {
		return a.handleSearchKey(ctx, ev)
	}

	for _, kr := range input.MapKeySequence(ev) {
		a.state.mu.RLock()
		curModal := a.state.activeModal
		curSearching := a.state.searchActive
		a.state.mu.RUnlock()
		if curModal != ui.ModalNone {
			if a.handleModalAction(ctx, curModal, kr.Action, ev) {
				return true
			}
			continue
		}
		if curSearching {
			return false
		}
		if a.handleMainAction(ctx, kr.Action) {
			return true
		}
	}
	return false
}

func (a *App) handleMainAction(ctx context.Context, action input.Action) bool {
	switch action {
	case input.ActionInterrupt:
		return true
	case input.ActionQuit:
		a.state.mu.Lock()
		a.state.activeModal = ui.ModalQuit
		a.state.mu.Unlock()
		return false
	case input.ActionHelp:
		a.state.mu.Lock()
		a.state.activeModal = ui.ModalHelp
		a.state.mu.Unlock()
	case input.ActionResizeLeft:
		a.adjustSplitRatio(-0.03)
	case input.ActionResizeRight:
		a.adjustSplitRatio(0.03)
	case input.ActionTab1:
		a.switchTab(ctx, ui.TabInstalled)
	case input.ActionTab2:
		a.switchTab(ctx, ui.TabCatalogs)
	case input.ActionTab3:
		a.switchTab(ctx, ui.TabComponents)
	case input.ActionTab4:
		a.switchTab(ctx, ui.TabMaintenance)
	case input.ActionTabNext:
		a.state.mu.RLock()
		next := ui.TabID((int(a.state.activeTab) + 1) % 4)
		a.state.mu.RUnlock()
		a.switchTab(ctx, next)
	case input.ActionTabPrev:
		a.state.mu.RLock()
		prev := ui.TabID((int(a.state.activeTab) + 3) % 4)
		a.state.mu.RUnlock()
		a.switchTab(ctx, prev)
	case input.ActionMoveUp:
		a.moveCursor(ctx, -1)
	case input.ActionMoveDown:
		a.moveCursor(ctx, 1)
	case input.ActionPageUp:
		a.moveCursor(ctx, -10)
	case input.ActionPageDown:
		a.moveCursor(ctx, 10)
	case input.ActionHome:
		a.moveCursor(ctx, -100000)
	case input.ActionEnd:
		a.moveCursor(ctx, 100000)
	case input.ActionScrollPreviewUp:
		a.scrollPreview(-3)
	case input.ActionScrollPreviewDown:
		a.scrollPreview(3)
	case input.ActionSearchStart:
		a.state.mu.Lock()
		a.state.searchActive = true
		a.state.mu.Unlock()
	case input.ActionCancel:
		a.state.mu.Lock()
		a.state.searchQuery = ""
		a.state.statusMessage = ""
		a.state.mu.Unlock()
	default:
		a.handleTabAction(ctx, action)
	}
	return false
}

func (a *App) handleSearchKey(ctx context.Context, ev *tcell.EventKey) bool {
	switch ev.Key() {
	case tcell.KeyEscape:
		a.state.mu.Lock()
		a.state.searchActive = false
		a.state.searchQuery = ""
		a.state.mu.Unlock()
	case tcell.KeyEnter:
		a.state.mu.Lock()
		a.state.searchActive = false
		a.state.mu.Unlock()
		a.onCursorChanged(ctx)
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		a.state.mu.Lock()
		runes := []rune(a.state.searchQuery)
		if len(runes) > 0 {
			a.state.searchQuery = string(runes[:len(runes)-1])
		}
		a.state.mu.Unlock()
	case tcell.KeyRune:
		a.state.mu.Lock()
		a.state.searchQuery += string(ev.Rune())
		a.state.mu.Unlock()
	}
	return false
}

func (a *App) handleRawModalInput(ctx context.Context, modal ui.ModalKind, ev *tcell.EventKey) bool {
	if modal == ui.ModalTxOptions {
		switch ev.Key() {
		case tcell.KeyEnter, tcell.KeyEscape:
			a.state.mu.Lock()
			a.state.txModal.EditingUser = false
			a.state.mu.Unlock()
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			a.state.mu.Lock()
			runes := []rune(a.state.txModal.TargetUser)
			if len(runes) > 0 {
				a.state.txModal.TargetUser = string(runes[:len(runes)-1])
			}
			a.state.mu.Unlock()
		case tcell.KeyRune:
			a.state.mu.Lock()
			a.state.txModal.TargetUser += string(ev.Rune())
			a.state.mu.Unlock()
		}
		return false
	}

	if modal == ui.ModalSudoPrompt {
		a.state.mu.RLock()
		verifying := a.state.sudoModal.Verifying
		a.state.mu.RUnlock()

		if ev.Key() == tcell.KeyEscape {
			a.cancelSudoPrompt()
			return false
		}
		if verifying {
			return false
		}
		switch ev.Key() {
		case tcell.KeyEnter:
			a.submitSudoPassword(ctx)
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			a.state.mu.Lock()
			if n := len(a.state.sudoPassword); n > 0 {
				a.state.sudoPassword[n-1] = 0
				a.state.sudoPassword = a.state.sudoPassword[:n-1]
			}
			a.state.mu.Unlock()
		case tcell.KeyRune:
			a.state.mu.Lock()
			a.state.sudoPassword = append(a.state.sudoPassword, ev.Rune())
			a.state.mu.Unlock()
		}
		return false
	}
	return false
}

func (a *App) handleModalAction(ctx context.Context, modal ui.ModalKind, action input.Action, ev *tcell.EventKey) bool {
	if modal == ui.ModalQuit {
		if action == input.ActionConfirm {
			return true
		}
		if action == input.ActionCancel || action == input.ActionQuit {
			a.state.mu.Lock()
			a.state.activeModal = ui.ModalNone
			a.state.mu.Unlock()
		}
		return false
	}

	if modal == ui.ModalIssues {
		switch action {
		case input.ActionCopy:
			a.screen.SetClipboard([]byte(issuesURL))
			a.setStatus("Issues URL이 클립보드에 복사되었습니다: " + issuesURL)
		case input.ActionCancel, input.ActionConfirm, input.ActionQuit:
			a.state.mu.Lock()
			a.state.activeModal = ui.ModalNone
			a.state.mu.Unlock()
		}
		return false
	}

	if modal == ui.ModalHelp {
		if action == input.ActionCancel || action == input.ActionHelp || action == input.ActionQuit || (ev != nil && ev.Key() == tcell.KeyEnter) {
			a.state.mu.Lock()
			a.state.activeModal = ui.ModalNone
			a.state.mu.Unlock()
		}
		return false
	}

	if modal == ui.ModalProgress {
		switch action {
		case input.ActionMoveUp:
			a.scrollProgressModal(-1)
		case input.ActionMoveDown:
			a.scrollProgressModal(1)
		case input.ActionPageUp:
			a.scrollProgressModal(-8)
		case input.ActionPageDown:
			a.scrollProgressModal(8)
		case input.ActionHome:
			a.state.mu.Lock()
			a.state.progressModal.AutoScroll = false
			a.state.progressModal.ScrollOffset = 0
			a.state.mu.Unlock()
		case input.ActionEnd:
			a.state.mu.Lock()
			a.state.progressModal.AutoScroll = true
			a.state.mu.Unlock()
		case input.ActionCancel:
			a.state.mu.Lock()
			active := a.state.progressModal.Active
			cancelFn := a.state.activeExecCancel
			if !active {
				a.state.activeModal = ui.ModalNone
			}
			a.state.mu.Unlock()
			if active && cancelFn != nil {
				cancelFn()
			}
		case input.ActionConfirm, input.ActionQuit:
			a.state.mu.Lock()
			if !a.state.progressModal.Active {
				a.state.activeModal = ui.ModalNone
			}
			a.state.mu.Unlock()
		}
		return false
	}

	if modal == ui.ModalTxOptions {
		switch action {
		case input.ActionCancel:
			a.state.mu.Lock()
			a.state.activeModal = ui.ModalNone
			a.state.mu.Unlock()
		case input.ActionMoveUp:
			a.state.mu.Lock()
			if a.state.txModal.FocusRow > 0 {
				a.state.txModal.FocusRow--
			}
			a.state.mu.Unlock()
		case input.ActionMoveDown:
			a.state.mu.Lock()
			if a.state.txModal.FocusRow < 11 {
				a.state.txModal.FocusRow++
			}
			a.state.mu.Unlock()
		case input.ActionToggleSelect:
			a.state.mu.Lock()
			row := a.state.txModal.FocusRow
			switch {
			case row >= 0 && row < 8:
				a.state.txModal.StepEnabled[row] = !a.state.txModal.StepEnabled[row]
			case row == 8:
				if a.state.txModal.TargetScope == "local" {
					a.state.txModal.TargetScope = "global"
				} else {
					a.state.txModal.TargetScope = "local"
				}
			case row == 9:
				a.state.txModal.EditingUser = true
			case row == 10:
				a.state.txModal.DryRun = !a.state.txModal.DryRun
			case row == 11:
				a.state.txModal.ForceOverwrite = !a.state.txModal.ForceOverwrite
			}
			a.state.mu.Unlock()
		case input.ActionConfirm:
			a.state.mu.Lock()
			if a.state.pendingPlan != nil {
				a.state.confirmModal = ui.ConfirmModalState{
					Title: "Transaction Summary 최종 확인",
					Lines: formatSummaryLines(a.state.pendingPlan, a.state.txModal),
				}
				a.state.activeModal = ui.ModalConfirm
			} else {
				a.state.activeModal = ui.ModalNone
			}
			a.state.mu.Unlock()
		}
		return false
	}

	if modal == ui.ModalConfirm {
		switch action {
		case input.ActionMoveUp:
			a.state.mu.Lock()
			if len(a.state.confirmModal.Toggles) > 1 && a.state.confirmModal.FocusedToggle > 0 {
				a.state.confirmModal.FocusedToggle--
			} else if a.state.confirmModal.ScrollOffset > 0 {
				a.state.confirmModal.ScrollOffset--
			}
			a.state.mu.Unlock()
		case input.ActionMoveDown:
			a.state.mu.Lock()
			if len(a.state.confirmModal.Toggles) > 1 && a.state.confirmModal.FocusedToggle < len(a.state.confirmModal.Toggles)-1 {
				a.state.confirmModal.FocusedToggle++
			} else {
				a.state.confirmModal.ScrollOffset++
			}
			a.state.mu.Unlock()
		case input.ActionPageUp:
			a.scrollConfirmModal(-5)
		case input.ActionPageDown:
			a.scrollConfirmModal(5)
		case input.ActionToggleSelect:
			a.state.mu.Lock()
			a.toggleFocusedConfirmOptionLocked()
			a.state.mu.Unlock()
		case input.ActionToggleScope:
			a.state.mu.Lock()
			if a.state.pendingKind == pendingComponentInstall {
				a.toggleComponentInstallScopeLocked()
			}
			a.state.mu.Unlock()
		case input.ActionCycleSubFilter:
			// [f] toggles --force inside component install & update confirm modals
			a.state.mu.Lock()
			if a.state.pendingKind == pendingComponentInstall {
				a.toggleComponentInstallForceLocked()
			} else if a.state.pendingKind == pendingInstalledUpdate {
				a.toggleUpdateForceLocked()
			}
			a.state.mu.Unlock()
		case input.ActionCancel:
			a.state.mu.Lock()
			a.state.activeModal = ui.ModalNone
			a.state.pendingKind = pendingNone
			a.state.confirmModal = ui.ConfirmModalState{}
			a.state.mu.Unlock()
		case input.ActionConfirm:
			a.executePendingInModal(ctx)
		}
		return false
	}

	return false
}

func (a *App) scrollConfirmModal(delta int) {
	a.state.mu.Lock()
	defer a.state.mu.Unlock()
	next := a.state.confirmModal.ScrollOffset + delta
	if next < 0 {
		next = 0
	}
	a.state.confirmModal.ScrollOffset = next
}

func (a *App) toggleFocusedConfirmOptionLocked() {
	toggles := a.state.confirmModal.Toggles
	if len(toggles) > 0 {
		idx := a.state.confirmModal.FocusedToggle
		if idx < 0 {
			idx = 0
		}
		if idx >= len(toggles) {
			idx = len(toggles) - 1
		}
		switch toggles[idx].Key {
		case "scope":
			a.toggleComponentInstallScopeLocked()
		case "force":
			if a.state.pendingKind == pendingInstalledUpdate {
				a.toggleUpdateForceLocked()
			} else {
				a.toggleComponentInstallForceLocked()
			}
		default:
			a.state.confirmModal.Toggles[idx].Checked = !a.state.confirmModal.Toggles[idx].Checked
		}
		return
	}
	if a.state.confirmModal.ToggleEnabled {
		a.state.confirmModal.ToggleChecked = !a.state.confirmModal.ToggleChecked
	}
}

func (a *App) toggleComponentInstallScopeLocked() {
	if a.state.txModal.TargetScope == "global" {
		a.state.txModal.TargetScope = "local"
	} else {
		a.state.txModal.TargetScope = "global"
	}
	a.applyComponentConfirmModalLocked()
}

func (a *App) toggleComponentInstallForceLocked() {
	a.state.txModal.ForceOverwrite = !a.state.txModal.ForceOverwrite
	a.applyComponentConfirmModalLocked()
}

func (a *App) toggleUpdateForceLocked() {
	a.state.txModal.ForceOverwrite = !a.state.txModal.ForceOverwrite
	a.applyUpdateConfirmModalLocked(a.state.pendingRecs)
}

func (a *App) applyUpdateConfirmModalLocked(recs []manifest.InstalledRecord) {
	lines := make([]string, 0, len(recs)+3)
	lines = append(lines,
		fmt.Sprintf("다음 %d개 설치 항목을 도구 내부 대화창에서 최신 버전으로 업데이트합니다:", len(recs)),
		fmt.Sprintf("옵션 : Force = %v", a.state.txModal.ForceOverwrite),
		"",
	)
	for _, r := range recs {
		lines = append(lines, fmt.Sprintf(" - [%s] %s (%s, %s)", r.RecType, r.RecID, r.Scope, r.Version))
	}
	scroll := a.state.confirmModal.ScrollOffset
	a.state.confirmModal = ui.ConfirmModalState{
		Title:        "업데이트 최종 확인",
		Lines:        lines,
		ScrollOffset: scroll,
		Toggles: []ui.ConfirmToggleOption{
			{
				Key:     "force",
				Checked: a.state.txModal.ForceOverwrite,
				Label:   fmt.Sprintf("강제 덮어쓰기 (--force) [현재: %v]", a.state.txModal.ForceOverwrite),
				Hint:    "버전이 동일하거나 낮아도 강제로 다시 설치합니다. ([Space/f] 전환)",
			},
		},
	}
}

func (a *App) applyComponentConfirmModalLocked() {
	scope := a.state.txModal.TargetScope
	if scope != "global" {
		scope = "local"
	}
	force := a.state.txModal.ForceOverwrite
	var lines []string
	if a.state.pendingPlan != nil {
		lines = formatSummaryLines(a.state.pendingPlan, a.state.txModal)
	}
	focused := a.state.confirmModal.FocusedToggle
	if focused < 0 || focused > 1 {
		focused = 0
	}
	scroll := a.state.confirmModal.ScrollOffset
	a.state.confirmModal = ui.ConfirmModalState{
		Title:         "컴포넌트 설치 최종 확인",
		Lines:         lines,
		ToggleEnabled: true,
		ToggleChecked: scope == "global",
		FocusedToggle: focused,
		ScrollOffset:  scroll,
		Toggles: []ui.ConfirmToggleOption{
			{
				Key:     "scope",
				Checked: scope == "global",
				Label:   fmt.Sprintf("전역 설치 (--target global: /usr/local/bin) [현재: %s]", scope),
				Hint:    "체크 해제 시 local(~/.local/bin)에 설치합니다. ([t] 또는 [Space])",
			},
			{
				Key:     "force",
				Checked: force,
				Label:   fmt.Sprintf("강제 덮어쓰기 (--force) [현재: %v]", force),
				Hint:    "기존 설치된 도구/자동완성을 확인 없이 덮어씁니다. ([f] 또는 [Space])",
			},
		},
	}
}

func (a *App) scrollProgressModal(delta int) {
	a.state.mu.Lock()
	defer a.state.mu.Unlock()
	total := len(a.state.progressModal.Logs)
	if a.state.progressModal.AutoScroll {
		a.state.progressModal.ScrollOffset = total
		a.state.progressModal.AutoScroll = false
	}
	next := a.state.progressModal.ScrollOffset + delta
	if next < 0 {
		next = 0
	}
	if next >= total {
		a.state.progressModal.ScrollOffset = total
		a.state.progressModal.AutoScroll = true
	} else {
		a.state.progressModal.ScrollOffset = next
	}
}

func (a *App) adjustSplitRatio(delta float64) {
	a.state.mu.RLock()
	cur := a.state.splitRatio
	a.state.mu.RUnlock()
	a.setSplitRatio(cur+delta, true)
}

func (a *App) setSplitRatio(ratio float64, save bool) {
	if ratio < config.MinSplitRatio {
		ratio = config.MinSplitRatio
	}
	if ratio > config.MaxSplitRatio {
		ratio = config.MaxSplitRatio
	}
	a.state.mu.Lock()
	a.state.splitRatio = ratio
	scope := a.state.txModal.TargetScope
	a.state.mu.Unlock()
	if save {
		a.saveSettingsScope(scope)
	}
}

func (a *App) switchTab(ctx context.Context, tab ui.TabID) {
	a.state.mu.Lock()
	a.state.activeTab = tab
	a.state.previewScroll = 0
	a.state.searchActive = false
	a.state.mu.Unlock()
	a.onCursorChanged(ctx)
}

func (a *App) scrollPreview(delta int) {
	a.state.mu.Lock()
	a.state.previewScroll += delta
	if a.state.previewScroll < 0 {
		a.state.previewScroll = 0
	}
	a.state.mu.Unlock()
}

func (a *App) moveCursor(ctx context.Context, delta int) {
	a.state.mu.Lock()
	switch a.state.activeTab {
	case ui.TabInstalled:
		n := len(a.state.filteredInstalledLocked())
		a.state.installedCursor = clampCursor(a.state.installedCursor+delta, n)
	case ui.TabCatalogs:
		n := len(a.state.filteredCatalogsLocked())
		a.state.catalogCursor = clampCursor(a.state.catalogCursor+delta, n)
	case ui.TabComponents:
		n := len(a.state.filteredComponentsLocked())
		a.state.compCursor = clampCursor(a.state.compCursor+delta, n)
	case ui.TabMaintenance:
		a.state.maint.SelectedAction = clampCursor(a.state.maint.SelectedAction+delta, 4)
	}
	a.state.previewScroll = 0
	a.state.mu.Unlock()
	a.onCursorChanged(ctx)
}

func (a *App) selectListRow(ctx context.Context, rowOffset int) {
	a.state.mu.Lock()
	switch a.state.activeTab {
	case ui.TabInstalled:
		n := len(a.state.filteredInstalledLocked())
		a.state.installedCursor = clampCursor(rowOffset, n)
	case ui.TabCatalogs:
		n := len(a.state.filteredCatalogsLocked())
		a.state.catalogCursor = clampCursor(rowOffset, n)
	case ui.TabComponents:
		n := len(a.state.filteredComponentsLocked())
		a.state.compCursor = clampCursor(rowOffset, n)
	case ui.TabMaintenance:
		a.state.maint.SelectedAction = clampCursor(rowOffset/3, 4)
	}
	a.state.mu.Unlock()
	a.onCursorChanged(ctx)
}

func (a *App) onCursorChanged(ctx context.Context) {
	a.state.mu.RLock()
	tab := a.state.activeTab
	switch tab {
	case ui.TabCatalogs:
		items := a.state.filteredCatalogsLocked()
		cur := clampCursor(a.state.catalogCursor, len(items))
		a.state.mu.RUnlock()
		if len(items) > 0 {
			a.loadCatalogPreviewAsync(ctx, items[cur].Meta.ID)
		}
		return
	case ui.TabComponents:
		items := a.state.filteredComponentsLocked()
		cur := clampCursor(a.state.compCursor, len(items))
		a.state.mu.RUnlock()
		if len(items) > 0 {
			a.loadComponentDetailAsync(ctx, items[cur].Kind, items[cur].ID)
		}
		return
	default:
		a.state.mu.RUnlock()
	}
}

func (a *App) handleTabAction(ctx context.Context, action input.Action) {
	a.state.mu.RLock()
	tab := a.state.activeTab
	a.state.mu.RUnlock()

	switch tab {
	case ui.TabInstalled:
		a.handleInstalledAction(ctx, action)
	case ui.TabCatalogs:
		a.handleCatalogsAction(ctx, action)
	case ui.TabComponents:
		a.handleComponentsAction(ctx, action)
	case ui.TabMaintenance:
		a.handleMaintenanceAction(ctx, action)
	}
}

func (a *App) handleInstalledAction(ctx context.Context, action input.Action) {
	switch action {
	case input.ActionToggleSelect:
		a.state.mu.Lock()
		items := a.state.filteredInstalledLocked()
		if len(items) > 0 {
			cur := clampCursor(a.state.installedCursor, len(items))
			k := items[cur].Record.MetaFile
			a.state.installedChecked[k] = !a.state.installedChecked[k]
		}
		a.state.mu.Unlock()
	case input.ActionSelectAll:
		a.state.mu.Lock()
		items := a.state.filteredInstalledLocked()
		allChecked := len(items) > 0
		for _, it := range items {
			if !it.Checked {
				allChecked = false
				break
			}
		}
		for _, it := range items {
			a.state.installedChecked[it.Record.MetaFile] = !allChecked
		}
		a.state.mu.Unlock()
	case input.ActionToggleScope:
		a.state.mu.Lock()
		switch a.state.installedScope {
		case "all":
			a.state.installedScope = "local"
		case "local":
			a.state.installedScope = "global"
		default:
			a.state.installedScope = "all"
		}
		a.state.installedCursor = 0
		a.state.mu.Unlock()
	case input.ActionCycleSort:
		a.state.mu.Lock()
		if a.state.installedSort == "id" {
			a.state.installedSort = "time"
		} else {
			a.state.installedSort = "id"
		}
		a.state.mu.Unlock()
	case input.ActionToggleUpdatableOnly:
		a.state.mu.Lock()
		a.state.updatableOnly = !a.state.updatableOnly
		a.state.installedCursor = 0
		a.state.mu.Unlock()
	case input.ActionRefresh:
		a.loadInstalledAsync(ctx, true)
	case input.ActionUpdate:
		recs := a.collectSelectedInstalled()
		if len(recs) == 0 {
			a.setStatus("업데이트할 항목이 없습니다.")
			return
		}
		a.state.mu.Lock()
		a.state.pendingKind = pendingInstalledUpdate
		a.state.pendingRecs = recs
		a.state.confirmModal = ui.ConfirmModalState{}
		a.applyUpdateConfirmModalLocked(recs)
		a.state.activeModal = ui.ModalConfirm
		a.state.mu.Unlock()
	case input.ActionDelete:
		recs := a.collectSelectedInstalled()
		if len(recs) == 0 {
			a.setStatus("제거할 항목이 없습니다.")
			return
		}
		purgeTargets := make([]manifest.InstalledRecord, 0)
		lines := make([]string, 0, len(recs)+6)
		lines = append(lines, fmt.Sprintf("다음 %d개 설치 항목과 연관 파일을 제거합니다:", len(recs)), "")
		for _, r := range recs {
			lines = append(lines, fmt.Sprintf(" - [%s] %s (%s, %s)", r.RecType, r.RecID, r.Scope, r.PrimaryPath))
			if r.RecType == "tool" && r.PurgeSupported {
				purgeTargets = append(purgeTargets, r)
			}
		}
		cm := ui.ConfirmModalState{Title: "제거 최종 확인", Lines: lines}
		if len(purgeTargets) > 0 {
			cm.Lines = append(cm.Lines, "", "자체 생성 데이터 정리(--purge) 지원 도구:")
			for _, r := range purgeTargets {
				if r.PurgeSummary != "" {
					cm.Lines = append(cm.Lines, fmt.Sprintf(" - %s: %s", r.RecID, r.PurgeSummary))
				} else {
					cm.Lines = append(cm.Lines, fmt.Sprintf(" - %s", r.RecID))
				}
			}
			cm.ToggleEnabled = true
			cm.ToggleChecked = false
			cm.ToggleIsDestructive = true
			cm.ToggleLabel = "도구 자체 생성 데이터/설정도 함께 삭제 (--purge)"
			cm.ToggleHint = "체크 해제 시 바이너리만 제거하고 사용자 데이터는 보존됩니다."
		}
		a.state.mu.Lock()
		a.state.pendingKind = pendingInstalledRemove
		a.state.pendingRecs = recs
		a.state.confirmModal = cm
		a.state.activeModal = ui.ModalConfirm
		a.state.mu.Unlock()
	}
}

func (a *App) handleCatalogsAction(ctx context.Context, action input.Action) {
	switch action {
	case input.ActionToggleSelect:
		a.state.mu.Lock()
		items := a.state.filteredCatalogsLocked()
		if len(items) > 0 {
			cur := clampCursor(a.state.catalogCursor, len(items))
			id := items[cur].Meta.ID
			a.state.catalogChecked[id] = !a.state.catalogChecked[id]
		}
		a.state.mu.Unlock()
	case input.ActionSelectAll:
		a.state.mu.Lock()
		items := a.state.filteredCatalogsLocked()
		allChecked := len(items) > 0
		for _, it := range items {
			if !it.Checked {
				allChecked = false
				break
			}
		}
		for _, it := range items {
			a.state.catalogChecked[it.Meta.ID] = !allChecked
		}
		a.state.mu.Unlock()
	case input.ActionRefresh:
		a.loadCatalogsAsync(ctx)
	case input.ActionConfirm, input.ActionInstall:
		a.state.mu.RLock()
		items := a.state.filteredCatalogsLocked()
		idx := a.state.catalogIndex
		selectedIDs := make([]string, 0)
		for _, it := range items {
			if it.Checked {
				selectedIDs = append(selectedIDs, it.Meta.ID)
			}
		}
		if len(selectedIDs) == 0 && len(items) > 0 {
			cur := clampCursor(a.state.catalogCursor, len(items))
			selectedIDs = append(selectedIDs, items[cur].Meta.ID)
		}
		a.state.mu.RUnlock()

		if len(selectedIDs) == 0 || idx == nil {
			a.setStatus("설치할 카탈로그를 선택해 주세요.")
			return
		}
		plan := catalog.NewTransactionPlan()
		for _, cid := range selectedIDs {
			if err := catalog.Resolve(ctx, a.engine.Source(), idx, plan, cid); err != nil {
				a.setStatusError(fmt.Sprintf("카탈로그 해석 실패: %v", err))
				return
			}
		}
		a.state.mu.Lock()
		a.state.pendingKind = pendingCatalogInstall
		a.state.pendingPlan = plan
		a.state.txModal.FocusRow = 0
		a.state.activeModal = ui.ModalTxOptions
		a.state.mu.Unlock()
	}
}

func (a *App) handleComponentsAction(ctx context.Context, action input.Action) {
	switch action {
	case input.ActionCycleSubFilter:
		order := []string{"all", "tool", "installer", "command", "ssh-key"}
		a.state.mu.Lock()
		next := "all"
		for i, f := range order {
			if f == a.state.compFilter {
				next = order[(i+1)%len(order)]
				break
			}
		}
		a.state.compFilter = next
		a.state.compCursor = 0
		a.state.mu.Unlock()
		a.onCursorChanged(ctx)
	case input.ActionToggleSelect:
		a.state.mu.Lock()
		items := a.state.filteredComponentsLocked()
		if len(items) > 0 {
			cur := clampCursor(a.state.compCursor, len(items))
			key := items[cur].Kind + ":" + items[cur].ID
			a.state.compChecked[key] = !a.state.compChecked[key]
		}
		a.state.mu.Unlock()
	case input.ActionToggleScope:
		a.state.mu.Lock()
		if a.state.txModal.TargetScope == "global" {
			a.state.txModal.TargetScope = "local"
		} else {
			a.state.txModal.TargetScope = "global"
		}
		nextScope := a.state.txModal.TargetScope
		a.state.mu.Unlock()
		a.saveSettingsScope(nextScope)
		if nextScope == "global" {
			a.setStatus("설치 범위(Scope) 변경: global (/usr/local/bin)")
		} else {
			a.setStatus("설치 범위(Scope) 변경: local (~/.local/bin)")
		}
	case input.ActionRefresh:
		a.loadComponentsAsync(ctx)
	case input.ActionInstall, input.ActionConfirm:
		a.state.mu.RLock()
		items := a.state.filteredComponentsLocked()
		selected := make([]ui.ComponentItem, 0)
		for _, it := range items {
			if it.Checked {
				selected = append(selected, it)
			}
		}
		if len(selected) == 0 && len(items) > 0 {
			cur := clampCursor(a.state.compCursor, len(items))
			selected = append(selected, items[cur])
		}
		a.state.mu.RUnlock()

		if len(selected) == 0 {
			return
		}
		plan := catalog.NewTransactionPlan()
		for _, it := range selected {
			switch it.Kind {
			case "tool":
				plan.AddItems("tool", it.ID)
			case "installer":
				plan.AddItems("installer", it.ID)
			case "command":
				plan.AddItems("command", it.ID)
			case "ssh-key":
				plan.AddItems("ssh_key", it.ID)
			}
		}
		a.state.mu.Lock()
		a.state.pendingKind = pendingComponentInstall
		a.state.pendingPlan = plan
		a.state.confirmModal = ui.ConfirmModalState{}
		a.applyComponentConfirmModalLocked()
		a.state.activeModal = ui.ModalConfirm
		a.state.mu.Unlock()
	}
}

func (a *App) handleMaintenanceAction(ctx context.Context, action input.Action) {
	switch action {
	case input.ActionRefresh:
		a.state.mu.Lock()
		a.state.maint.SelectedAction = 0
		a.state.mu.Unlock()
		a.runMaintenanceRefreshAsync(ctx)
	case input.ActionDryRun:
		a.state.mu.Lock()
		a.state.maint.SelectedAction = 1
		a.state.mu.Unlock()
		a.runMaintenanceRebuildDryRunAsync(ctx)
	case input.ActionRebuild:
		a.state.mu.Lock()
		a.state.maint.SelectedAction = 2
		a.state.pendingKind = pendingRebuildApply
		a.state.confirmModal = ui.ConfirmModalState{
			Title: "--rebuild 실행 확인",
			Lines: []string{"설치된 도구의 completion 위치/버전 및 ~/bin -> ~/.local/bin 보정 체인을 도구 내부 대화창에서 실행합니다."},
		}
		a.state.activeModal = ui.ModalConfirm
		a.state.mu.Unlock()
	case input.ActionSelfUpdate:
		a.state.mu.Lock()
		a.state.maint.SelectedAction = 3
		a.state.mu.Unlock()
		a.runMaintenanceSelfCheckAsync(ctx)
	case input.ActionConfirm:
		a.state.mu.RLock()
		sel := a.state.maint.SelectedAction
		updatable := a.state.maint.SelfUpdatable
		latest := a.state.maint.LatestVersion
		a.state.mu.RUnlock()
		switch sel {
		case 0:
			a.runMaintenanceRefreshAsync(ctx)
		case 1:
			a.runMaintenanceRebuildDryRunAsync(ctx)
		case 2:
			a.handleMaintenanceAction(ctx, input.ActionRebuild)
		case 3:
			if updatable && latest != "" {
				a.state.mu.Lock()
				a.state.pendingKind = pendingSelfUpdate
				a.state.confirmModal = ui.ConfirmModalState{
					Title: "sciectl 자가 업데이트 확인",
					Lines: []string{fmt.Sprintf("sciectl을 %s -> %s 버전으로 도구 내부 대화창에서 업데이트합니다.", a.cfg.Version, latest)},
				}
				a.state.activeModal = ui.ModalConfirm
				a.state.mu.Unlock()
			} else {
				a.runMaintenanceSelfCheckAsync(ctx)
			}
		}
	}
}
