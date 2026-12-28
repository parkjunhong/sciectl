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
	return readRowSlice(sim, row, 0, w)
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

func findCellSubstringCol(sim tcell.SimulationScreen, row, maxX int, substr string) int {
	target := []rune(substr)
	if len(target) == 0 {
		return -1
	}
	for col := 0; col < maxX; col++ {
		matched := true
		cur := col
		for _, want := range target {
			if cur >= maxX {
				matched = false
				break
			}
			mainc, _, _, _ := sim.GetContent(cur, row)
			if mainc != want {
				matched = false
				break
			}
			cur += DisplayWidth(string(want))
		}
		if matched {
			return col
		}
	}
	return -1
}

func readRowSlice(sim tcell.SimulationScreen, row, startCol, width int) string {
	var b strings.Builder
	for col := startCol; col < startCol+width; {
		mainc, _, _, cw := sim.GetContent(col, row)
		if cw < 1 {
			cw = 1
		}
		if mainc != 0 {
			b.WriteRune(mainc)
		}
		col += cw
	}
	return b.String()
}

func TestInstalledVersionNeverTruncatedAndCatalogsIDAligned(t *testing.T) {
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatalf("sim.Init failed: %v", err)
	}
	defer sim.Fini()

	theme := DefaultTheme()
	sim.SetSize(111, 48)

	vm := &ViewModel{
		Version:        "v1.0.0",
		Hostname:       "ubuntu24044",
		Now:            time.Now(),
		SplitRatio:     0.52,
		SourceMode:     config.SourceRemote,
		SourceLabel:    "parkjunhong/shellscripts",
		ScopeLabel:     "local (~/.local/bin)",
		ActiveTab:      TabInstalled,
		InstalledScope: "all",
		InstalledSort:  "id",
		InstalledTotal: 3,
		InstalledItems: []InstalledItem{
			{
				Record: manifest.InstalledRecord{
					RecType: "tool",
					RecID:   "docker/install-docker-dev-config",
					Name:    "install-docker-dev-config",
					Scope:   "local",
					Version: "2026.12.01.1",
				},
				Status: "up-to-date",
			},
			{
				Record: manifest.InstalledRecord{
					RecType: "tool",
					RecID:   "env/sciectl",
					Name:    "sciectl",
					Scope:   "local",
					Version: "2026.12.17.3",
				},
				Status:    "updatable",
				RemoteVer: "v1.0.0",
			},
			{
				Record: manifest.InstalledRecord{
					RecType: "tool",
					RecID:   "net/nicctl",
					Name:    "nicctl",
					Scope:   "local",
					Version: "2026.12.17.6",
				},
				Status:    "updatable",
				RemoteVer: "2026.12.17.7",
			},
		},
		CatalogCount: 2,
		CatalogItems: []CatalogItem{
			{Meta: &catalog.Meta{ID: "setup-env", Title: "환경구성 도구 제공"}},
			{Meta: &catalog.Meta{ID: "install-lets-encrypt-certificate", Title: "Let's Encrypt 인증서 설치 지원"}},
		},
	}

	layout := Render(sim, vm, theme)
	if layout.ListHeaderH != 3 {
		t.Fatalf("expected ListHeaderH=3 with column header, got %d", layout.ListHeaderH)
	}
	headerRow := readRowSlice(sim, layout.LeftPane.Y+2, layout.LeftPane.X, layout.LeftPane.W)
	for _, want := range []string{"Type", "ID", "Scope", "Version"} {
		if !strings.Contains(headerRow, want) {
			t.Fatalf("expected %q in installed header row, got %q", want, headerRow)
		}
	}
	listTop := layout.LeftPane.Y + layout.ListHeaderH
	row0 := readRowSlice(sim, listTop, layout.LeftPane.X, layout.LeftPane.W)
	row1 := readRowSlice(sim, listTop+1, layout.LeftPane.X, layout.LeftPane.W)
	row2 := readRowSlice(sim, listTop+2, layout.LeftPane.X, layout.LeftPane.W)

	if !strings.Contains(row0, "local") {
		t.Fatalf("expected scope 'local' on row 0, got %q", row0)
	}

	if !strings.Contains(row0, "2026.12.01.1") {
		t.Fatalf("expected full version 2026.12.01.1 on row 0, got %q", row0)
	}
	if !strings.Contains(row1, "2026.12.17.3 -> v1.0.0") {
		t.Fatalf("expected full updatable version '2026.12.17.3 -> v1.0.0' on row 1, got %q", row1)
	}
	if !strings.Contains(row2, "2026.12.17.6 -> 2026.12.17.7") {
		t.Fatalf("expected full updatable version '2026.12.17.6 -> 2026.12.17.7' on row 2, got %q", row2)
	}

	// Switch to Catalogs tab and verify long catalog ID is ellipsized and titles start on identical column
	vm.ActiveTab = TabCatalogs
	layout = Render(sim, vm, theme)
	listTop = layout.LeftPane.Y + 2

	colTitle0 := findCellSubstringCol(sim, listTop, layout.LeftPane.W, "환경구성")
	colTitle1 := findCellSubstringCol(sim, listTop+1, layout.LeftPane.W, "Let's")
	if colTitle0 < 0 || colTitle1 < 0 {
		t.Fatalf("catalog titles not found: row0=%q row1=%q", readRowSlice(sim, listTop, layout.LeftPane.X, layout.LeftPane.W), readRowSlice(sim, listTop+1, layout.LeftPane.X, layout.LeftPane.W))
	}
	if colTitle0 != colTitle1 {
		t.Fatalf("expected aligned catalog title columns, got setup-env=%d long-id=%d", colTitle0, colTitle1)
	}
	catRow1 := readRowSlice(sim, listTop+1, layout.LeftPane.X, layout.LeftPane.W)
	if strings.Contains(catRow1, "install-lets-encrypt-certificate") {
		t.Fatalf("expected long catalog ID to be truncated with ellipsis, got %q", catRow1)
	}
	if !strings.Contains(catRow1, "…") {
		t.Fatalf("expected ellipsis for truncated long catalog ID, got %q", catRow1)
	}
}

func TestVersionCheckProgressVisualization(t *testing.T) {
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatalf("sim.Init failed: %v", err)
	}
	defer sim.Fini()

	theme := DefaultTheme()
	now := time.Date(2026, 12, 18, 16, 35, 51, 0, time.Local)
	vm := &ViewModel{
		Version:        "v1.0.0",
		Hostname:       "ubuntu24044",
		Now:            now,
		SpinnerFrame:   1, // "⠙"
		SplitRatio:     0.52,
		SourceMode:     config.SourceRemote,
		SourceLabel:    "parkjunhong/shellscripts",
		ScopeLabel:     "local (~/.local/bin)",
		ActiveTab:      TabInstalled,
		Busy:           true,
		InstalledScope: "all",
		InstalledSort:  "id",
		InstalledTotal: 44,
		VersionCheck: VersionCheckProgressState{
			Active:       true,
			StartedAt:    now.Add(-1400 * time.Millisecond),
			Completed:    23,
			Total:        44,
			Workers:      8,
			CurrentItem:  "net/nicctl",
			UpdatableCnt: 2,
			UpToDateCnt:  21,
			UnknownCnt:   0,
			Logs: []VersionCheckLogLine{
				{Timestamp: "16:35:50", Status: "up-to-date", Icon: "✓", Text: "git/git-commit (2026.12.01.1)"},
				{Timestamp: "16:35:51", Status: "updatable", Icon: "⬆", Text: "net/nicctl (2026.12.17.6 -> 2026.12.17.7)"},
			},
		},
		InstalledItems: []InstalledItem{
			{
				Record: manifest.InstalledRecord{
					RecType:     "tool",
					RecID:       "net/nicctl",
					Name:        "nicctl",
					Scope:       "local",
					Version:     "2026.12.17.6",
					PrimaryPath: "/home/u/.local/bin/nicctl",
					SourceType:  "script",
				},
				Status: "checking",
			},
			{
				Record: manifest.InstalledRecord{
					RecType:     "tool",
					RecID:       "git/git-commit",
					Name:        "git-commit",
					Scope:       "local",
					Version:     "2026.12.01.1",
					PrimaryPath: "/home/u/.local/bin/git-commit",
					SourceType:  "script",
				},
				Status: "up-to-date",
			},
		},
	}

	sim.SetSize(111, 48)
	layout := Render(sim, vm, theme)

	// 1. Header keeps @hostname < [Issues] < clock and displays active check badge & current item.
	hdr := readRowText(sim, 0)
	if !strings.Contains(hdr, "[조회중 52%]") {
		t.Fatalf("expected [조회중 52%%] badge in header, got %q", hdr)
	}
	idxHost := strings.Index(hdr, "@ubuntu24044")
	idxIssues := strings.Index(hdr, "[Issues]")
	idxClock := strings.Index(hdr, "2026-12-18 16:35")
	if !(idxHost >= 0 && idxHost < idxIssues && idxIssues < idxClock) {
		t.Fatalf("header order broken while checking: host=%d issues=%d clock=%d (%q)", idxHost, idxIssues, idxClock, hdr)
	}

	// 2. Tab bar [1] displays live spinner and percentage.
	tabRow := readRowText(sim, 1)
	if !strings.Contains(tabRow, "⠙") || !strings.Contains(tabRow, "52%") {
		t.Fatalf("expected spinner and 52%% in tab bar, got %q", tabRow)
	}

	// 3. Left pane shows 2-row inline progress banner + 1 column header row (ListHeaderH == 5) and animated checking row.
	if layout.ListHeaderH != 5 {
		t.Fatalf("expected ListHeaderH=5 with active progress banner and column header, got %d", layout.ListHeaderH)
	}
	bannerRow1 := readRowSlice(sim, layout.LeftPane.Y+2, layout.LeftPane.X, layout.LeftPane.W)
	bannerRow2 := readRowSlice(sim, layout.LeftPane.Y+3, layout.LeftPane.X, layout.LeftPane.W)
	if !strings.Contains(bannerRow1, "⠙") || !strings.Contains(bannerRow1, "52%") || !strings.Contains(bannerRow1, "23/44") {
		t.Fatalf("unexpected left banner row 1: %q", bannerRow1)
	}
	if !strings.Contains(bannerRow2, "net/nicctl") {
		t.Fatalf("expected current item in left banner row 2, got %q", bannerRow2)
	}
	firstItemRow := readRowSlice(sim, layout.LeftPane.Y+layout.ListHeaderH, layout.LeftPane.X, layout.LeftPane.W)
	if !strings.Contains(firstItemRow, "⠙ 확인중") {
		t.Fatalf("expected animated checking spinner on row 0, got %q", firstItemRow)
	}

	// 4. Right detail pane shows high-contrast animated Status (NOT grey Muted) and real-time check progress/log.
	var rightDump strings.Builder
	statusRow := -1
	for y := layout.RightPane.Y; y < layout.RightPane.Y+layout.RightPane.H; y++ {
		line := readRowSlice(sim, y, layout.RightPane.X, layout.RightPane.W)
		rightDump.WriteString(line)
		rightDump.WriteByte('\n')
		if strings.Contains(line, "Status :") && strings.Contains(line, "원격 최신 버전 조회 중") {
			statusRow = y
		}
	}
	if statusRow < 0 {
		t.Fatalf("expected animated checking Status line in right pane, got:\n%s", rightDump.String())
	}
	statusLine := readRowSlice(sim, statusRow, layout.RightPane.X, layout.RightPane.W)
	if !strings.Contains(statusLine, "⠙") || !strings.Contains(statusLine, "1.4s") {
		t.Fatalf("expected spinner and elapsed time on Status line, got %q", statusLine)
	}
	_, _, statusCellStyle, _ := sim.GetContent(layout.RightPane.X+2, statusRow)
	gotFg, _, gotAttrs := statusCellStyle.Decompose()
	mutedFg, _, _ := theme.Muted.Decompose()
	wantFg, _, _ := theme.BadgeUpdate.Decompose()
	if gotFg == mutedFg {
		t.Fatalf("expected high-contrast Status style instead of grey Muted")
	}
	if gotFg != wantFg || gotAttrs&tcell.AttrBold == 0 {
		t.Fatalf("expected bold BadgeUpdate foreground on checking Status line, got fg=%v attrs=%v", gotFg, gotAttrs)
	}
	rightText := rightDump.String()
	for _, want := range []string{"원격 최신 버전 조회 진행 중", "현재 작업 : net/nicctl", "실시간 조회 목록", "git/git-commit"} {
		if !strings.Contains(rightText, want) {
			t.Fatalf("expected %q in right detail pane during version check, got:\n%s", want, rightText)
		}
	}

	// 5. Bottom status bar displays highlighted badge, progress bar, percentage, and current item.
	statusBar := readRowText(sim, layout.StatusBar.Y)
	for _, want := range []string{"조회중", "52%", "23/44", "net/nicctl"} {
		if !strings.Contains(statusBar, want) {
			t.Fatalf("expected %q in status bar, got %q", want, statusBar)
		}
	}

	// 6. Narrow terminal (80x24) renders cleanly without panicking.
	sim.SetSize(80, 24)
	Render(sim, vm, theme)
}

func TestComponentsAndCatalogsTabCountAndLoadingSpinner(t *testing.T) {
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatalf("sim.Init failed: %v", err)
	}
	defer sim.Fini()

	theme := DefaultTheme()
	now := time.Date(2026, 12, 18, 18, 30, 0, 0, time.Local)

	// 1. During initial loading before Catalogs/Components finish -> spinner shown on [2] and [3].
	vmLoading := &ViewModel{
		Version:      "v1.0.2",
		Hostname:     "ubuntu",
		Now:          now,
		SpinnerFrame: 1, // "⠙"
		SplitRatio:   0.52,
		ActiveTab:    TabInstalled,
		LoadingProgress: LoadingProgressState{
			Active:    true,
			StartedAt: now.Add(-500 * time.Millisecond),
		},
	}
	sim.SetSize(111, 48)
	Render(sim, vmLoading, theme)
	tabLoading := readRowText(sim, 1)
	if !strings.Contains(tabLoading, "[2] ⠙ Catalogs") {
		t.Fatalf("expected loading spinner on [2] Catalogs tab, got %q", tabLoading)
	}
	if !strings.Contains(tabLoading, "[3] ⠙ Components") {
		t.Fatalf("expected loading spinner on [3] Components tab, got %q", tabLoading)
	}

	// 2. After loading finishes -> [2] Catalogs (13) and [3] Components (123) on 111 cols.
	vmLoaded := &ViewModel{
		Version:        "v1.0.2",
		Hostname:       "ubuntu",
		Now:            now,
		SplitRatio:     0.52,
		ActiveTab:      TabInstalled,
		InstalledTotal: 45,
		CatalogCount:   13,
		ComponentCount: 123,
	}
	Render(sim, vmLoaded, theme)
	tabWide := readRowText(sim, 1)
	if !strings.Contains(tabWide, "[2] Catalogs (13)") {
		t.Fatalf("expected [2] Catalogs (13) on 111-col tab bar, got %q", tabWide)
	}
	if !strings.Contains(tabWide, "[3] Components (123)") {
		t.Fatalf("expected [3] Components (123) on 111-col tab bar, got %q", tabWide)
	}

	// 3. Narrow 80-col terminal compacts [3] Components(123) cleanly without ellipsis truncation.
	sim.SetSize(80, 24)
	Render(sim, vmLoaded, theme)
	tabNarrow := readRowText(sim, 1)
	if !strings.Contains(tabNarrow, "[3] Components(123)") {
		t.Fatalf("expected compact [3] Components(123) on 80-col tab bar, got %q", tabNarrow)
	}
	if strings.Contains(tabNarrow, "…") {
		t.Fatalf("expected no ellipsis truncation on 80-col tab bar, got %q", tabNarrow)
	}

	// 4. When loading is inactive with 0 components -> shows (0), never stuck on spinner.
	vmEmpty := &ViewModel{
		Version:    "v1.0.2",
		Hostname:   "ubuntu",
		Now:        now,
		SplitRatio: 0.52,
		ActiveTab:  TabInstalled,
	}
	sim.SetSize(111, 48)
	Render(sim, vmEmpty, theme)
	tabEmpty := readRowText(sim, 1)
	if !strings.Contains(tabEmpty, "[3] Components (0)") {
		t.Fatalf("expected [3] Components (0) when idle and empty, got %q", tabEmpty)
	}
}

func TestConfirmModalPurgeToggleRendering(t *testing.T) {
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatalf("sim.Init failed: %v", err)
	}
	defer sim.Fini()

	theme := DefaultTheme()
	sim.SetSize(111, 48)
	vm := &ViewModel{
		Version:     "v1.0.3",
		Hostname:    "ubuntu",
		Now:         time.Now(),
		SplitRatio:  0.52,
		ActiveTab:   TabInstalled,
		ActiveModal: ModalConfirm,
		ConfirmModal: ConfirmModalState{
			Title:         "제거 최종 확인",
			Lines:         []string{"다음 1개 설치 항목을 제거합니다:", "", " - [tool] net/sshctl (local, /home/u/.local/bin/sshctl)"},
			ToggleEnabled: true,
			ToggleChecked: true,
			ToggleLabel:   "도구 자체 생성 데이터/설정도 함께 삭제 (--purge)",
			ToggleHint:    "체크 해제 시 바이너리만 제거하고 사용자 데이터는 보존됩니다.",
		},
	}
	Render(sim, vm, theme)
	var dump strings.Builder
	for r := 0; r < 48; r++ {
		dump.WriteString(readRowText(sim, r))
		dump.WriteByte('\n')
	}
	text := dump.String()
	for _, want := range []string{"[x] 도구 자체 생성 데이터/설정도 함께 삭제 (--purge)", "[Space] 옵션 토글"} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q in confirm modal, got:\n%s", want, text)
		}
	}
}

func TestSudoPromptModalAndProgressWarningRendering(t *testing.T) {
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatalf("sim.Init failed: %v", err)
	}
	defer sim.Fini()

	theme := DefaultTheme()
	sim.SetSize(100, 30)

	// 1. Sudo prompt modal renders job title, masked stars, and error message
	vmSudo := &ViewModel{
		Version:     "v1.1.1",
		Hostname:    "ubuntu",
		Now:         time.Now(),
		SplitRatio:  0.52,
		ActiveTab:   TabMaintenance,
		ActiveModal: ModalSudoPrompt,
		SudoModal: SudoModalState{
			JobTitle:     "환경 보정 체인 (--rebuild)",
			MaskedLength: 6,
			ErrMessage:   "비밀번호가 올바르지 않습니다",
		},
	}
	Render(sim, vmSudo, theme)
	var dump strings.Builder
	for r := 0; r < 30; r++ {
		dump.WriteString(readRowText(sim, r))
		dump.WriteByte('\n')
	}
	text := dump.String()
	for _, want := range []string{"관리자(sudo) 권한 인증", "환경 보정 체인 (--rebuild)", "Password : ******_", "비밀번호가 올바르지 않습니다"} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q in sudo prompt modal, got:\n%s", want, text)
		}
	}

	// 2. Verifying state shows spinner
	vmSudo.SudoModal.Verifying = true
	vmSudo.SudoModal.ErrMessage = ""
	vmSudo.SpinnerFrame = 1
	Render(sim, vmSudo, theme)
	dump.Reset()
	for r := 0; r < 30; r++ {
		dump.WriteString(readRowText(sim, r))
		dump.WriteByte('\n')
	}
	if !strings.Contains(dump.String(), "sudo 인증 확인 중...") {
		t.Fatalf("expected verifying spinner in sudo prompt modal, got:\n%s", dump.String())
	}

	// 3. Progress modal with WarningCount > 0 shows warning badge rather than plain success
	vmWarn := &ViewModel{
		Version:     "v1.1.1",
		Hostname:    "ubuntu",
		Now:         time.Now(),
		SplitRatio:  0.52,
		ActiveTab:   TabMaintenance,
		ActiveModal: ModalProgress,
		ProgressModal: ProgressModalState{
			Title:        "환경 보정 체인 (--rebuild)",
			Active:       false,
			Success:      true,
			WarningCount: 2,
			StartedAt:    time.Now().Add(-2 * time.Second),
			FinishedAt:   time.Now(),
			Completed:    3,
			Total:        3,
			CurrentLabel: "경고 2건과 함께 완료되었습니다.",
			Logs:         []string{"[⚠️] 전역 completion 파일 삭제 실패"},
		},
	}
	Render(sim, vmWarn, theme)
	dump.Reset()
	for r := 0; r < 30; r++ {
		dump.WriteString(readRowText(sim, r))
		dump.WriteByte('\n')
	}
	warnText := dump.String()
	if !strings.Contains(warnText, "완료 (경고 2건") {
		t.Fatalf("expected warning completion title in progress modal, got:\n%s", warnText)
	}
	if strings.Contains(warnText, "✅ 환경 보정 체인") {
		t.Fatalf("did not expect plain green checkmark when WarningCount > 0:\n%s", warnText)
	}
}

func TestConfirmModalDynamicWidthWrapAndMultiToggle(t *testing.T) {
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatalf("sim.Init failed: %v", err)
	}
	defer sim.Fini()

	theme := DefaultTheme()
	summaryLine := "설치경로 : local | 사용자 : parkjunhong | Dry-Run : false | Force : false"
	vm := &ViewModel{
		Version:     "v1.2.0",
		Hostname:    "ubuntu",
		Now:         time.Now(),
		SplitRatio:  0.52,
		ActiveTab:   TabComponents,
		ActiveModal: ModalConfirm,
		ConfirmModal: ConfirmModalState{
			Title:         "컴포넌트 설치 최종 확인",
			Lines:         []string{"카탈로그 : 없음", summaryLine, "", "6. CLI 도구 (1) : defguard/defguard-versions"},
			FocusedToggle: 1,
			Toggles: []ConfirmToggleOption{
				{Key: "scope", Checked: false, Label: "전역 설치 (--target global: /usr/local/bin) [현재: local]"},
				{Key: "force", Checked: true, Label: "강제 덮어쓰기 (--force) [현재: true]"},
			},
		},
	}

	// 1. Wide terminal (110x32): modal expands dynamically so Force : false is NOT truncated.
	sim.SetSize(110, 32)
	Render(sim, vm, theme)
	var dump strings.Builder
	for r := 0; r < 32; r++ {
		dump.WriteString(readRowText(sim, r))
		dump.WriteByte('\n')
	}
	wideText := dump.String()
	for _, want := range []string{"Force : false", "[x] 강제 덮어쓰기 (--force)", "[t]Scope [f]Force"} {
		if !strings.Contains(wideText, want) {
			t.Fatalf("expected %q in dynamically widened confirm modal, got:\n%s", want, wideText)
		}
	}

	// 2. Narrow terminal (60x28): summary wraps cleanly across lines without ellipsis truncation.
	sim.SetSize(60, 28)
	Render(sim, vm, theme)
	dump.Reset()
	for r := 0; r < 28; r++ {
		dump.WriteString(readRowText(sim, r))
		dump.WriteByte('\n')
	}
	narrowText := dump.String()
	if !strings.Contains(narrowText, "Force : false") {
		t.Fatalf("expected wrapped 'Force : false' preserved on 60-col terminal, got:\n%s", narrowText)
	}
}
