package ui

import "github.com/gdamore/tcell/v2"

func renderHelpModal(screen tcell.Screen, screenW, screenH int, theme Theme) {
	lines := []string{
		"전역 단축키 (한글 2벌식 자모 자동 지원: ㅂ=q, ㅕ=u, ㅇ=d, ㄱ=r 등)",
		"  1 / 2 / 3 / 4, Tab     : 4개 탭 전환 (Installed/Catalogs/Components/Maintenance)",
		"  Shift+← / Shift+→      : 좌·우 패널 분할 폭 조절 (가운데 경계선 마우스 드래그 지원)",
		"  ↑/↓, j/k, PgUp/PgDn    : 목록 커서 이동",
		"  [ / ]                  : 우측 프리뷰 패인 스크롤",
		"  /                      : 실시간 필터·퍼지 검색 (Enter 확정, Esc 해제)",
		"  r                      : 현재 탭 데이터 새로고침 / 캐시 갱신",
		"  ? / F1                 : 단축키 도움말 토글",
		"  q                      : 종료 확인 모달 오픈 (Ctrl+C: 즉시 종료)",
		"",
		"탭별 주요 단축키",
		"  [1] Installed          : Space(선택), a(전체), u(업데이트), d(제거), U(업데이트가능만), t(Scope), s(정렬)",
		"  [2] Catalogs           : Space(선택), Enter(트랜잭션 설정 모달 → 확인 → 도구 내부 실행)",
		"  [3] Components         : f(유형 순환), Space(선택), i(선택 항목 도구 내부 설치)",
		"  [4] Maintenance        : Enter(실행), r(Refresh+Diff), p(Rebuild Dry-Run), b(Rebuild), m(Self-Update)",
		"",
		"Esc 또는 ? 키를 누르면 닫힙니다.",
	}

	mw := 88
	if mw > screenW-4 {
		mw = screenW - 4
	}
	mh := len(lines) + 4
	if mh > screenH-2 {
		mh = screenH - 2
	}
	if mw < 24 || mh < 8 {
		return
	}
	mx := (screenW - mw) / 2
	my := (screenH - mh) / 2

	FillRect(screen, mx, my, mw, mh, theme.ModalBg)
	DrawBox(screen, mx, my, mw, mh, "sciectl TUI 단축키 도움말", theme.BorderActive, theme.ModalTitle)

	for i := 0; i < mh-3 && i < len(lines); i++ {
		st := theme.ModalBg
		if i == 0 || i == 10 {
			st = theme.ModalTitle
		}
		DrawText(screen, mx+2, my+2+i, mw-4, lines[i], st)
	}
}
