package ui

import (
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
)

func TestDisplayWidthAndCJKTruncation(t *testing.T) {
	if got := DisplayWidth("한글ABC"); got != 7 {
		t.Fatalf("expected display width 7, got %d", got)
	}
	trunc := TruncateDisplay("가나다라마바사", 7, "…")
	if DisplayWidth(trunc) > 7 {
		t.Fatalf("truncated string exceeds 7 cells: %q (w=%d)", trunc, DisplayWidth(trunc))
	}
}

func TestRenderAllTabsAndModalsOnSimulationScreen(t *testing.T) {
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

	// Test both wide (120x35) and narrow (80x24) terminal sizes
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
		for _, modal := range []ModalKind{ModalTxOptions, ModalConfirm, ModalHelp} {
			vm.ActiveTab = TabCatalogs
			vm.ActiveModal = modal
			vm.ConfirmModal = ConfirmModalState{Title: "확인", Lines: []string{"라인1", "라인2"}}
			Render(sim, vm, theme)
		}
	}
}
