package ui

import (
	"fmt"
	"strings"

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
)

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

// ConfirmModalState holds the Transaction Summary confirmation modal data.
type ConfirmModalState struct {
	Title string
	Lines []string
}

// ViewModel is the read-only snapshot rendered by ui.Render without mutating application state.
type ViewModel struct {
	Version       string
	SourceMode    config.SourceMode
	SourceLabel   string
	ScopeLabel    string
	ActiveTab     TabID
	StatusMessage string
	Loading       bool
	SearchActive  bool
	SearchQuery   string
	PreviewScroll int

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

	// Tab 4: Maintenance
	Maintenance MaintenanceState

	// Modals
	ActiveModal  ModalKind
	TxModal      TxModalState
	ConfirmModal ConfirmModalState
}

// Render draws the complete TUI frame onto screen and returns the computed Layout.
func Render(screen tcell.Screen, vm *ViewModel, theme Theme) Layout {
	w, h := screen.Size()
	layout := ComputeLayout(w, h)
	screen.Clear()
	FillRect(screen, 0, 0, w, h, theme.Base)

	renderHeader(screen, layout.Header, vm, theme)
	renderTabBar(screen, layout, vm, theme)

	switch vm.ActiveTab {
	case TabInstalled:
		renderInstalledPanel(screen, layout, vm, theme)
	case TabCatalogs:
		renderCatalogsPanel(screen, layout, vm, theme)
	case TabComponents:
		renderComponentsPanel(screen, layout, vm, theme)
	case TabMaintenance:
		renderMaintenancePanel(screen, layout, vm, theme)
	}

	renderFooter(screen, layout.Footer, vm, theme)

	switch vm.ActiveModal {
	case ModalTxOptions:
		renderTxOptionsModal(screen, w, h, vm, theme)
	case ModalConfirm:
		renderConfirmModal(screen, w, h, vm, theme)
	case ModalHelp:
		renderHelpModal(screen, w, h, theme)
	}

	return layout
}

func renderHeader(screen tcell.Screen, box Box, vm *ViewModel, theme Theme) {
	FillRect(screen, box.X, box.Y, box.W, box.H, theme.Header)
	modeTag := fmt.Sprintf("Remote: %s", vm.SourceLabel)
	if vm.SourceMode == config.SourceLocal {
		modeTag = fmt.Sprintf("Local: %s", vm.SourceLabel)
	}
	loadingTag := ""
	if vm.Loading {
		loadingTag = "  [로딩 중...]"
	}
	title := fmt.Sprintf(" sciectl %s  [%s]  [Scope: %s]%s", vm.Version, modeTag, vm.ScopeLabel, loadingTag)
	DrawText(screen, box.X, box.Y, box.W, title, theme.Header)
}

func renderTabBar(screen tcell.Screen, layout Layout, vm *ViewModel, theme Theme) {
	labels := [4]string{
		fmt.Sprintf(" [1] Installed (%d)", vm.InstalledTotal),
		fmt.Sprintf(" [2] Catalogs (%d)", vm.CatalogCount),
		" [3] Components",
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

func renderFooter(screen tcell.Screen, box Box, vm *ViewModel, theme Theme) {
	FillRect(screen, box.X, box.Y, box.W, box.H, theme.Footer)
	var hint string
	switch vm.ActiveTab {
	case TabInstalled:
		hint = " Space:선택  a:전체  u:업데이트  d:제거  U:업데이트가능  t:Scope  s:정렬  /:검색  r:새로고침  ?:도움말  q:종료"
	case TabCatalogs:
		hint = " Space:선택  Enter:트랜잭션설정  a:전체  /:검색  [/]:프리뷰스크롤  r:새로고침  ?:도움말  q:종료"
	case TabComponents:
		hint = " f:유형필터  /:퍼지검색  Space:선택  i:설치  [/]:프리뷰스크롤  r:새로고침  ?:도움말  q:종료"
	case TabMaintenance:
		hint = " Enter:작업실행  r:캐시갱신  p:Rebuild미리보기  b:Rebuild실행  m:자가업데이트  [/]:스크롤  ?:도움말  q:종료"
	}
	if vm.StatusMessage != "" {
		hint = " " + vm.StatusMessage + "  │ " + strings.TrimSpace(hint)
	}
	DrawText(screen, box.X, box.Y, box.W, hint, theme.Footer)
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
