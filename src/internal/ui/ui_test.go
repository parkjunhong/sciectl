package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
)

func readRowText(sim tcell.SimulationScreen, row int) string {
	w, _ := sim.Size()
	var b strings.Builder
	for col := 0; col < w; col++ {
		mainc, _, _, _ := sim.GetContent(col, row)
		if mainc == 0 {
			continue
		}
		b.WriteRune(mainc)
	}
	return b.String()
}

func TestDisplayWidthAndCJKTruncation(t *testing.T) {
	if got := DisplayWidth("한글ABC"); got != 7 {
		t.Fatalf("expected display width 7, got %d", got)
	}
	trunc := TruncateDisplay("가나다라마바사", 7, "…")
	if DisplayWidth(trunc) > 7 {
		t.Fatalf("truncated string exceeds 7 cells: %q (w=%d)", trunc, DisplayWidth(trunc))
	}
}

func TestHeaderOrderHostnameIssuesBeforeClockAndFooterMenuPriority(t *testing.T) {
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatalf("sim.Init failed: %v", err)
	}
	defer sim.Fini()

	theme := DefaultTheme()
	fixedTime := time.Date(2026, 12, 17, 18, 48, 0, 0, time.Local)
	vm := &ViewModel{
		Version:     "v1.0.0",
		Hostname:    "ubuntu24044",
		Now:         fixedTime,
		SplitRatio:  0.52,
		SourceMode:  config.SourceRemote,
		SourceLabel: "parkjunhong/shellscripts",
		ScopeLabel:  "local (~/.local/bin)",
		ActiveTab:   TabInstalled,
	}

	// User's actual split-terminal width (111x48): header has @hostname, [Issues] left of clock, footer has both menu and email badge
	sim.SetSize(111, 48)
	layout := Render(sim, vm, theme)
	hdr := readRowText(sim, 0)
	idxHost := strings.Index(hdr, "@ubuntu24044")
	idxIssues := strings.Index(hdr, "[Issues]")
	idxClock := strings.Index(hdr, "2026-12-17 18:48")
	if idxHost < 0 || idxIssues < 0 || idxClock < 0 {
		t.Fatalf("header missing expected elements: %q", hdr)
	}
	if !(idxHost < idxIssues && idxIssues < idxClock) {
		t.Fatalf("expected @hostname < [Issues] < clock, got host=%d issues=%d clock=%d (%q)", idxHost, idxIssues, idxClock, hdr)
	}
	if layout.IssuesBox.W == 0 {
		t.Fatalf("expected valid IssuesBox hit rect")
	}

	footerWide := readRowText(sim, 47)
	if !strings.Contains(footerWide, config.AuthorEmail) {
		t.Fatalf("expected author email on 111-col footer, got %q", footerWide)
	}

	// Narrow screen (80x24): menu takes priority -> author email omitted
	sim.SetSize(80, 24)
	Render(sim, vm, theme)
	footerNarrow := readRowText(sim, 23)
	if strings.Contains(footerNarrow, config.AuthorEmail) {
		t.Fatalf("expected author email hidden on narrow footer to prioritize menu, got %q", footerNarrow)
	}
	if !strings.Contains(footerNarrow, "[Space]") {
		t.Fatalf("expected keybinding menu preserved on narrow footer, got %q", footerNarrow)
	}
}

func TestRenderAllTabsModalsLoadingAndSplitRatio(t *testing.T) {
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatalf("sim.Init failed: %v", err)
	}
	defer sim.Fini()

	theme := DefaultTheme()
	plan := catalog.NewTransactionPlan()
	plan.Catalogs = []string{"setup-env", "default-server"}
	plan.AddItems("tool", "docker/dockmon,git/git-commit")

	vm := &ViewModel{
		Version:        "v1.0.0",
		Hostname:       "devbox",
		Now:            time.Now(),
		SplitRatio:     0.60,
		SourceMode:     config.SourceRemote,
		SourceLabel:    "parkjunhong/shellscripts",
		ScopeLabel:     "local (~/.local/bin)",
		InstalledTotal: 1,
		InstalledScope: "all",
		InstalledSort:  "id",
		InstalledItems: []InstalledItem{
			{
				Record: manifest.InstalledRecord{
					RecType:     "tool",
					RecID:       "docker/dockmon",
					Name:        "dockmon",
					Scope:       "local",
					Version:     "v2.0.3",
					PrimaryPath: "/home/u/.local/bin/dockmon",
					SourceType:  "release",
					SourceRepo:  "parkjunhong/dockmon",
				},
				Checked:   true,
				Status:    "updatable",
				RemoteVer: "v2.0.4",
			},
		},
		CatalogCount: 1,
		CatalogItems: []CatalogItem{
			{Meta: &catalog.Meta{ID: "default-server", Title: "기본 서버 환경", Description: "설명"}},
		},
		CatalogPreview: plan,
		ComponentItems: []ComponentItem{
			{Kind: "tool", ID: "docker/dockmon", Name: "dockmon", External: true, Installed: true, Summary: "Docker TUI"},
		},
		Maintenance: MaintenanceState{
			CurrentVersion: "v1.0.0",
			LatestVersion:  "v1.0.1",
			SelfUpdatable:  true,
			RefreshSummary: "캐시 최신화 완료",
			DiffEntries: []DiffFileEntry{
				{Path: "env/catalogs/catalogs.ini", Lines: []string{"--- a/catalogs.ini", "+++ b/catalogs.ini", "@@ -1 +1 @@", "-old", "+new"}},
			},
		},
	}

	// Verify SplitRatio changes SplitBorderX
	sim.SetSize(120, 35)
	l60 := Render(sim, vm, theme)
	vm.SplitRatio = 0.35
	l35 := Render(sim, vm, theme)
	if l60.SplitBorderX <= l35.SplitBorderX {
		t.Fatalf("expected SplitRatio 0.60 (%d) > 0.35 (%d)", l60.SplitBorderX, l35.SplitBorderX)
	}

	// Render initial loading panel
	vmLoad := &ViewModel{
		Version:     "v1.0.0",
		Hostname:    "devbox",
		Now:         time.Now(),
		SplitRatio:  0.52,
		ActiveTab:   TabInstalled,
		Busy:        true,
		BusyMessage: "로컬 매니페스트 동기화 중...",
		LoadingProgress: LoadingProgressState{
			Active:       true,
			Title:        "sciectl 초기 데이터 로딩",
			StartedAt:    time.Now(),
			CurrentLabel: "원격 버전 확인 중...",
			Completed:    3,
			Total:        10,
			Stages: []LoadStageItem{
				{Phase: "manifest", Label: "로컬 매니페스트 동기화", State: 2, Detail: "10개"},
				{Phase: "versions", Label: "원격 최신 버전 확인", State: 1, Detail: "3/10"},
			},
			Logs: []string{"[18:48:01] ✓ 로컬 매니페스트 동기화 완료 (10개)"},
		},
	}
	Render(sim, vmLoad, theme)

	// Render all tabs and all modals (including ModalQuit, ModalIssues, ModalProgress)
	for _, sz := range [][2]int{{120, 35}, {80, 24}} {
		sim.SetSize(sz[0], sz[1])
		for _, tab := range []TabID{TabInstalled, TabCatalogs, TabComponents, TabMaintenance} {
			vm.ActiveTab = tab
			vm.ActiveModal = ModalNone
			layout := Render(sim, vm, theme)
			if sz[0] < 88 && !layout.IsStacked {
				t.Fatalf("expected stacked layout for width %d", sz[0])
			}
			if sz[0] >= 88 && layout.IsStacked {
				t.Fatalf("expected side-by-side layout for width %d", sz[0])
			}
		}
		for _, modal := range []ModalKind{ModalTxOptions, ModalConfirm, ModalHelp, ModalQuit, ModalIssues, ModalProgress} {
			vm.ActiveTab = TabCatalogs
			vm.ActiveModal = modal
			vm.ConfirmModal = ConfirmModalState{Title: "확인", Lines: []string{"라인1", "라인2"}}
			vm.ProgressModal = ProgressModalState{
				Title:        "도구 업데이트",
				Active:       true,
				StartedAt:    time.Now(),
				CurrentLabel: "docker/dockmon 업데이트 중...",
				Completed:    1,
				Total:        2,
				Logs:         []string{"############### install_tool (docker/dockmon) ###############", " - [⬇️ ] 다운로드 완료"},
				AutoScroll:   true,
			}
			Render(sim, vm, theme)
		}
	}
}
