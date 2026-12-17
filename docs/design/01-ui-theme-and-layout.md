# 01. `tcell/v2` TUI 테마, 레이아웃 및 Suspend/Resume 설계

## 1. TrueColor 테마 (`src/internal/ui/theme.go`)

`dockmon`과 동일한 다크 슬레이트 기반 고대비 TrueColor 팔레트를 사용합니다.
- 배경: `RGB(18, 22, 30)`, 헤더/푸터: `RGB(30, 41, 59)`, 선택 하이라이트: `RGB(37, 99, 235)`
- 강조(Cyan): `RGB(56, 189, 248)`, 정상/추가(Green): `RGB(74, 222, 128)`, 업데이트/경고(Yellow): `RGB(250, 204, 21)`, 오류/삭제(Red): `RGB(248, 113, 113)`

---

## 2. 반응형 레이아웃 및 CJK 폭 처리 (`layout.go`, `text.go`)

- **Wide 모드 (`width >= 88`)**: 좌측 목록(52%) + 우측 프리뷰 패인(48%) 좌우 분할.
- **Stacked 모드 (`width < 88`, 예: 80×24 좁은 터미널)**: 상단 목록(55%) + 하단 프리뷰 패인(45%) 상하 분할로 자동 전환.
- **Unicode 그래핌 폭 계산**: `github.com/rivo/uniseg`를 통해 한글·CJK·이모지 표시 폭을 정확히 계산하고 경계 초과 시 안전 절삭(`…`)하여 터미널 줄 밀림을 원천 방지합니다.

---

## 3. 트랜잭션 실행 시 Suspend / Resume 시퀀스 (`src/internal/app/suspend.go`)

```mermaid
sequenceDiagram
    participant U as 사용자
    participant TUI as tcell/v2 TUI (app)
    participant Term as 일반 쉘 터미널
    participant TX as Transaction Engine (tx)

    U->>TUI: 항목 선택 및 확인 모달 승인 (Enter / y)
    TUI->>Term: screen.Suspend() (Alt-Screen 해제, Canonical TTY 복구)
    TUI->>TX: 파이프라인 실행 (sudo / apt / dnf / Bash 훅 / Notice 출력)
    TX-->>Term: 실행 로그 및 완료 요약 출력
    Term->>U: "계속하려면 Enter 키를 누르세요..."
    U->>Term: Enter 입력
    Term->>TUI: screen.Resume() + EnableMouse() + screen.Sync()
    TUI->>TUI: 로컬 매니페스트 및 상태 비동기 자동 재조회
```
