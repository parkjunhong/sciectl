# 01. CLI 및 4탭 Hybrid TUI 기능 명세

## 1. 실행 모드 분기 규칙

| 실행 형태 | 환경 | 동작 |
| :--- | :--- | :--- |
| `sciectl` 또는 `sciectl --tui` | TTY | 4탭 통합 TUI 대시보드 실행 (`Installed` / 사용자 기본 탭) |
| `sciectl update` / `sciectl remove` (대상 미지정) | TTY | `[1] Installed` 탭으로 즉시 진입 |
| `sciectl install` (대상 미지정) | TTY | `[2] Catalogs` 탭으로 즉시 진입 |
| `sciectl install --catalog ...`, `list`, `info`, `refresh`, `--rebuild` 등 | TTY / 비TTY | 기존 CLI 파이프라인 100% 호환 실행 |
| `sciectl` (인자 없음) | 비TTY | 오류 메시지 및 `--help` 안내 후 종료 코드 `1` 반환 |
| `sciectl --no-tui` | TTY | TUI 대신 기존 텍스트 번호 입력식 대화형 메뉴로 폴백 |

---

## 2. Long Option 전용 CLI 규격

- 단일 하이픈 단축 옵션(`-h`, `-v`, `-y` 등)은 모두 오류로 거부하며 이중 하이픈(`--*`) Long Option만 허용합니다.
- 6개 서브커맨드: `install`, `update`, `remove`, `list`, `info`, `refresh` + `--rebuild` + 내부 전용 `__internal apply-shell-block`.
- `remove` 서브커맨드 데이터 정리 옵션: `--purge` (도구 매니페스트에 `PURGE_SUPPORTED=true`가 기록된 경우 본체 삭제 전 `<bin> --purge --yes` 전처리 실행; 미지정 시 대화형으로 데이터 삭제 여부 추가 질문).
- 필수 연동 계약:
  - `_SCIECTL_SELF_UPDATED=1` 환경변수 설정 시 자가 업데이트 1회 자동 생략.
  - `sciectl --version` 실행 시 종료 코드 `0` 및 출력에 `"sciectl"` 포함.

---

## 3. 4탭 TUI 단축키 및 동작 명세

### 전역 단축키 (한글 2벌식 자모 자동 정규화 지원)

| 키 | 한글 2벌식 | 동작 |
| :--- | :--- | :--- |
| `1` ~ `4`, `Tab` / `Shift+Tab` | 동일 | `[1] Installed`, `[2] Catalogs`, `[3] Components`, `[4] Maintenance` 탭 전환 |
| `Shift+←` / `Shift+→` | 동일 | 좌·우 패널 분할 폭 조절 (가운데 경계선 마우스 드래그 지원, `settings.json` 자동 저장) |
| `↑`/`↓`, `j`/`k`, `PgUp`/`PgDn`, `g`/`G` | `ㅓ`/`ㅏ` | 목록 커서 이동 |
| `[` / `]` | 동일 | 우측 프리뷰 패인 스크롤 |
| `/` | 동일 | 실시간 필터 / 퍼지 검색 (`Enter` 확정, `Esc` 초기화) |
| `r` | `ㄱ` | 현재 탭 데이터 새로고침 / 캐시 최신화 |
| `?` / `F1` | 동일 | 단축키 도움말 모달 토글 |
| `q` | `ㅂ` | 종료 확인 모달(`ModalQuit`) 오픈 (`[y/Enter]` 종료, `[n/Esc]` 취소 / `Ctrl+C` 즉시 종료) |

### 도구 내부 설치/업데이트 실행 대화창 (`ModalProgress`)
- 설치(`Catalogs`/`Components`), 업데이트(`u`), 제거(`d`), `--rebuild`, 자가 업데이트(`Self-Update`) 실행 시 도구 밖(일반 터미널)으로 빠져나가지 않고 TUI 내부 대화창(`ModalProgress`)에서 스피너·진행률 바·경과 시간·실시간 컬러 로그 스트림·Notice 요약을 표시합니다.
- 실행 중 `[Esc]`로 안전 취소가 가능하며, `[↑↓/PgUp/PgDn]`으로 로그를 스크롤하고 완료 후 `[Enter/Esc]`로 닫으면 설치 상태가 자동 재조회됩니다.

### 탭별 전용 단축키

- **`[1] Installed`**: `Space`(체크 토글), `a`/`ㅁ`(전체 선택), `u`/`ㅕ`(업데이트), `d`/`ㅇ`(제거 확인 모달 — `--purge` 지원 도구가 포함된 경우 `[Space]`로 자체 생성 데이터 동반 삭제 토글), `U`(업데이트 가능 항목만 필터), `t`/`ㅅ`(Scope 순환: all/local/global), `s`/`ㄴ`(정렬 전환: id/time).
- **`[2] Catalogs`**: `Space`(다중 선택), `a`/`ㅁ`(전체 선택), `Enter`/`i`(트랜잭션 설정 모달 → Transaction Summary 확인 모달 → Suspend/Resume 실행).
- **`[3] Components`**: `f`/`ㄹ`(유형 필터 순환: all/tool/installer/command/ssh-key), `/`(퍼지 검색), `Space`(선택), `i`/`ㅑ`(설치).
- **`[4] Maintenance`**: `Enter`(선택 작업 실행), `r`/`ㄱ`(Refresh + 컬러 Unified Diff), `p`/`ㅔ`(Rebuild Dry-Run), `b`/`ㅠ`(Rebuild 실행), `m`/`ㅡ`(Self-Update 확인/실행).
