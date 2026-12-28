package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/tx"
	"github.com/parkjunhong/sciectl/src/internal/ui"
)

type pendingExecKind int

const (
	pendingNone pendingExecKind = iota
	pendingCatalogInstall
	pendingComponentInstall
	pendingInstalledUpdate
	pendingInstalledRemove
	pendingRebuildApply
	pendingSelfUpdate
)

// State holds thread-safe mutable TUI application state.
type State struct {
	mu sync.RWMutex

	activeTab       ui.TabID
	now             time.Time
	spinnerFrame    int
	splitRatio      float64
	draggingSplit   bool
	statusMessage   string
	statusIsError   bool
	statusIsWarn    bool
	busyMessage     string
	loadingCount    int
	loadingProgress ui.LoadingProgressState
	versionCheck    ui.VersionCheckProgressState
	searchActive    bool
	searchQuery     string
	previewScroll   int

	// Tab 1: Installed
	allInstalled     []manifest.InstalledRecord
	installedChecked map[string]bool // key: MetaFile
	updateStatuses   map[string]tx.UpdateCheckResult
	checkingVersions bool
	installedScope   string // "all" | "local" | "global"
	installedSort    string // "id" | "time"
	updatableOnly    bool
	installedCursor  int

	// Tab 2: Catalogs
	catalogIndex    *catalog.Index
	catalogChecked  map[string]bool
	catalogCursor   int
	catalogPreviews map[string]*catalog.TransactionPlan

	// Tab 3: Components
	compIndex   *registry.ComponentIndex
	compFilter  string // "all" | "tool" | "installer" | "command" | "ssh-key"
	compChecked map[string]bool
	compCursor  int
	compDetails map[string]ui.ComponentItem

	// Tab 4: Maintenance
	maint ui.MaintenanceState

	// Modals & Pending / Active Execution
	activeModal      ui.ModalKind
	txModal          ui.TxModalState
	confirmModal     ui.ConfirmModalState
	progressModal    ui.ProgressModalState
	sudoModal        ui.SudoModalState
	sudoPassword     []rune
	pendingPurgeData bool
	activeExecCancel context.CancelFunc
	pendingKind      pendingExecKind
	pendingPlan      *catalog.TransactionPlan
	pendingRecs      []manifest.InstalledRecord
}

func newState(cfg *config.RuntimeConfig, initialTab ui.TabID) *State {
	scope := cfg.Settings.DefaultScope
	if scope != "local" && scope != "global" {
		scope = "local"
	}
	splitRatio := cfg.Settings.SplitRatio
	if splitRatio < config.MinSplitRatio || splitRatio > config.MaxSplitRatio {
		splitRatio = config.DefaultSplitRatio
	}
	return &State{
		activeTab:        initialTab,
		now:              time.Now(),
		splitRatio:       splitRatio,
		installedChecked: make(map[string]bool),
		updateStatuses:   make(map[string]tx.UpdateCheckResult),
		installedScope:   "all",
		installedSort:    "id",
		catalogChecked:   make(map[string]bool),
		catalogPreviews:  make(map[string]*catalog.TransactionPlan),
		compFilter:       "all",
		compChecked:      make(map[string]bool),
		compDetails:      make(map[string]ui.ComponentItem),
		maint: ui.MaintenanceState{
			CurrentVersion: cfg.Version,
		},
		txModal: ui.TxModalState{
			StepEnabled: [8]bool{true, true, true, true, true, true, true, true},
			TargetScope: scope,
			TargetUser:  tx.DefaultUser(),
		},
	}
}

func (s *State) filteredInstalledLocked() []ui.InstalledItem {
	q := strings.ToLower(strings.TrimSpace(s.searchQuery))
	filtered := make([]manifest.InstalledRecord, 0, len(s.allInstalled))
	for _, rec := range s.allInstalled {
		if s.installedScope != "all" {
			if rec.RecType == "tool" && rec.Scope != s.installedScope {
				continue
			}
			if rec.RecType == "ssh-key" && s.installedScope == "global" {
				continue
			}
		}
		if s.updatableOnly {
			st, ok := s.updateStatuses[rec.MetaFile]
			if !ok || st.Status != "updatable" {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(rec.RecID + " " + rec.Name + " " + rec.RecType + " " + rec.Scope)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, rec)
	}

	orderBy := "id"
	if s.installedSort == "time" {
		orderBy = "time/desc"
	}
	sorted, err := manifest.SortInstalledRecords(orderBy, filtered)
	if err == nil {
		filtered = sorted
	}

	items := make([]ui.InstalledItem, 0, len(filtered))
	for _, rec := range filtered {
		stStr := ""
		remVer := ""
		failReason := ""
		if res, ok := s.updateStatuses[rec.MetaFile]; ok {
			stStr = res.Status
			remVer = res.RemoteVer
			failReason = res.FailReason
		} else if s.checkingVersions {
			stStr = "checking"
		}
		fields := manifest.ParseMetaFile(rec.MetaFile)
		items = append(items, ui.InstalledItem{
			Record:     rec,
			Checked:    s.installedChecked[rec.MetaFile],
			Status:     stStr,
			RemoteVer:  remVer,
			FailReason: failReason,
			CompPath:   fields["COMPLETION_PATH"],
			ManPaths:   fields["MAN_PATHS"],
		})
	}
	return items
}

func (s *State) filteredCatalogsLocked() []ui.CatalogItem {
	if s.catalogIndex == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(s.searchQuery))
	items := make([]ui.CatalogItem, 0, len(s.catalogIndex.Order))
	for _, m := range s.catalogIndex.List() {
		if q != "" {
			hay := strings.ToLower(m.ID + " " + m.Title + " " + m.Description)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		items = append(items, ui.CatalogItem{
			Meta:    m,
			Checked: s.catalogChecked[m.ID],
		})
	}
	return items
}

func (s *State) filteredComponentsLocked() []ui.ComponentItem {
	if s.compIndex == nil {
		return nil
	}
	installedTools := make(map[string]bool)
	installedKeys := make(map[string]bool)
	for _, r := range s.allInstalled {
		if r.RecType == "tool" {
			installedTools[r.RecID] = true
			installedTools[r.Name] = true
		} else if r.RecType == "ssh-key" {
			installedKeys[r.RecID] = true
		}
	}

	q := strings.ToLower(strings.TrimSpace(s.searchQuery))
	items := make([]ui.ComponentItem, 0, 64)

	addIfMatch := func(kind, id string, external, inst bool) {
		if s.compFilter != "all" && s.compFilter != kind {
			return
		}
		if q != "" && !fuzzyMatch(strings.ToLower(id+" "+kind), q) {
			return
		}
		key := kind + ":" + id
		item := ui.ComponentItem{
			Kind:      kind,
			ID:        id,
			Name:      filepath.Base(id),
			External:  external,
			Installed: inst,
			Checked:   s.compChecked[key],
		}
		if det, ok := s.compDetails[key]; ok {
			item.Summary = det.Summary
			item.Release = det.Release
			item.DocsURL = det.DocsURL
		}
		items = append(items, item)
	}

	for _, t := range s.compIndex.Tools {
		addIfMatch("tool", t, s.compIndex.ExternalTools[t], installedTools[t] || installedTools[filepath.Base(t)])
	}
	for _, inst := range s.compIndex.Installers {
		addIfMatch("installer", inst, false, false)
	}
	for _, cmd := range s.compIndex.Commands {
		addIfMatch("command", cmd, false, false)
	}
	for _, k := range s.compIndex.Keys {
		addIfMatch("ssh-key", k, false, installedKeys[k])
	}
	return items
}

func fuzzyMatch(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	if strings.Contains(haystack, needle) {
		return true
	}
	nr := []rune(needle)
	ni := 0
	for _, r := range haystack {
		if r == nr[ni] {
			ni++
			if ni == len(nr) {
				return true
			}
		}
	}
	return false
}

// BuildViewModel constructs an immutable ui.ViewModel snapshot for rendering.
func (s *State) BuildViewModel(cfg *config.RuntimeConfig, src *registry.Source) *ui.ViewModel {
	s.mu.RLock()
	defer s.mu.RUnlock()

	instItems := s.filteredInstalledLocked()
	catItems := s.filteredCatalogsLocked()
	compItems := s.filteredComponentsLocked()

	instCur := clampCursor(s.installedCursor, len(instItems))
	catCur := clampCursor(s.catalogCursor, len(catItems))
	compCur := clampCursor(s.compCursor, len(compItems))

	var catPreview *catalog.TransactionPlan
	if len(catItems) > 0 && catCur >= 0 && catCur < len(catItems) {
		catPreview = s.catalogPreviews[catItems[catCur].Meta.ID]
	}

	sourceLabel := "parkjunhong/shellscripts"
	if cfg.SourceMode == config.SourceLocal {
		if root := src.OptionalLocalRepoRoot(); root != "" {
			sourceLabel = filepath.Base(root)
		} else {
			sourceLabel = "local"
		}
	}

	scopeLabel := "local (~/.local/bin)"
	if s.txModal.TargetScope == "global" {
		scopeLabel = "global (/usr/local/bin)"
	}

	catCount := 0
	if s.catalogIndex != nil {
		catCount = len(s.catalogIndex.Order)
	}
	compCount := 0
	if s.compIndex != nil {
		compCount = len(s.compIndex.Tools) + len(s.compIndex.Installers) + len(s.compIndex.Commands) + len(s.compIndex.Keys)
	}

	// Copy slices for race-free rendering
	lp := s.loadingProgress
	if len(s.loadingProgress.Stages) > 0 {
		lp.Stages = append([]ui.LoadStageItem(nil), s.loadingProgress.Stages...)
	}
	if len(s.loadingProgress.Logs) > 0 {
		lp.Logs = append([]string(nil), s.loadingProgress.Logs...)
	}

	pm := s.progressModal
	if len(s.progressModal.Logs) > 0 {
		pm.Logs = append([]string(nil), s.progressModal.Logs...)
	}

	vc := s.versionCheck
	if len(s.versionCheck.Logs) > 0 {
		vc.Logs = append([]ui.VersionCheckLogLine(nil), s.versionCheck.Logs...)
	}

	busy := s.loadingCount > 0 || s.loadingProgress.Active || s.progressModal.Active || s.versionCheck.Active || s.sudoModal.Verifying

	sm := s.sudoModal
	sm.MaskedLength = len(s.sudoPassword)

	cm := s.confirmModal
	if len(s.confirmModal.Lines) > 0 {
		cm.Lines = append([]string(nil), s.confirmModal.Lines...)
	}
	if len(s.confirmModal.Toggles) > 0 {
		cm.Toggles = append([]ui.ConfirmToggleOption(nil), s.confirmModal.Toggles...)
	}

	return &ui.ViewModel{
		Version:         cfg.Version,
		Hostname:        cfg.Hostname,
		Now:             s.now,
		SpinnerFrame:    s.spinnerFrame,
		SplitRatio:      s.splitRatio,
		DraggingSplit:   s.draggingSplit,
		SourceMode:      cfg.SourceMode,
		SourceLabel:     sourceLabel,
		ScopeLabel:      scopeLabel,
		ActiveTab:       s.activeTab,
		StatusMessage:   s.statusMessage,
		StatusIsError:   s.statusIsError,
		StatusIsWarn:    s.statusIsWarn,
		Busy:            busy,
		BusyMessage:     s.busyMessage,
		Loading:         s.loadingCount > 0,
		LoadingProgress: lp,
		VersionCheck:    vc,
		SearchActive:    s.searchActive,
		SearchQuery:     s.searchQuery,
		PreviewScroll:   s.previewScroll,
		InstalledItems:  instItems,
		InstalledCursor: instCur,
		InstalledScope:  s.installedScope,
		InstalledSort:   s.installedSort,
		UpdatableOnly:   s.updatableOnly,
		InstalledTotal:  len(s.allInstalled),
		CatalogItems:    catItems,
		CatalogCursor:   catCur,
		CatalogPreview:  catPreview,
		CatalogCount:    catCount,
		ComponentItems:  compItems,
		ComponentCursor: compCur,
		ComponentFilter: s.compFilter,
		ComponentCount:  compCount,
		Maintenance:     s.maint,
		ActiveModal:     s.activeModal,
		TxModal:         s.txModal,
		ConfirmModal:    cm,
		ProgressModal:   pm,
		SudoModal:       sm,
	}
}

func clampCursor(cur, n int) int {
	if n <= 0 {
		return 0
	}
	if cur < 0 {
		return 0
	}
	if cur >= n {
		return n - 1
	}
	return cur
}

func formatSummaryLines(plan *catalog.TransactionPlan, modal ui.TxModalState) []string {
	lines := []string{
		fmt.Sprintf("카탈로그 : %s", joinOrNone(plan.Catalogs, " -> ")),
		fmt.Sprintf("설치경로 : %s | 사용자 : %s | Dry-Run : %v | Force : %v", modal.TargetScope, modal.TargetUser, modal.DryRun, modal.ForceOverwrite),
		"",
		fmt.Sprintf("1. Sudoers (%d)        : %s", len(plan.SudoersCmds), joinOrNone(plan.SudoersCmds, ", ")),
		fmt.Sprintf("2. OS 패키지 삭제 (%d)  : %s", len(plan.RemovePkgs), joinOrNone(plan.RemovePkgs, ", ")),
		fmt.Sprintf("3. OS 패키지 설치 (%d)  : %s", len(plan.InstallPkgs), joinOrNone(plan.InstallPkgs, ", ")),
		fmt.Sprintf("4. 기본 환경 3종       : %v", modal.StepEnabled[3]),
		fmt.Sprintf("5. 인스톨러 (%d)       : %s", len(plan.Installers), joinOrNone(plan.Installers, ", ")),
		fmt.Sprintf("6. CLI 도구 (%d)       : %s", len(plan.Tools), joinOrNone(plan.Tools, ", ")),
		fmt.Sprintf("7. 사후 명령어 (%d)    : %s", len(plan.Commands), joinOrNone(plan.Commands, ", ")),
		fmt.Sprintf("8. SSH 공개키 (%d)     : %s", len(plan.SSHKeys), joinOrNone(plan.SSHKeys, ", ")),
	}
	return lines
}

func joinOrNone(items []string, sep string) string {
	if len(items) == 0 {
		return "없음"
	}
	return strings.Join(items, sep)
}
