# 03. 기능 동등성 검증 체크리스트

## 핵심 계약 및 CLI 하위 호환성
- [x] `sciectl --version` 종료 코드 `0` 및 `"sciectl"` 문자열 포함 (Hand-off 스모크 계약)
- [x] `_SCIECTL_SELF_UPDATED=1` 환경변수 감지 시 자가 업데이트 1회 자동 생략
- [x] 단축 옵션(`-h`, `-v`, `-y` 등) 엄격 거부 및 Long Option(`--*`) 전용 파서 적용
- [x] 6개 서브커맨드(`install`, `update`, `remove`, `list`, `info`, `refresh`) + `--rebuild` 구현
- [x] 기존 `SCIECTL_*` 환경변수 전체 + 신규 `SCIECTL_LOCAL_REPO`, `--repo-dir` 지원

## 백엔드 엔진 동등성
- [x] `catalogs.ini` 순서 보존 및 `*.catalog` `INCLUDES` 재귀 병합 (`\` 연속, `COMMADNS` 호환)
- [x] `*.meta` 로컬/전역 매니페스트 읽기·쓰기·삭제 및 `SyncLegacyManifests` 호환
- [x] `BASH_ENV` 헬퍼(`sciectl_track_*`, `sciectl_apply_shell_block` → `__internal apply-shell-block`, Python 의존 0%)
- [x] 외부 릴리스(`*.release`): `HEAD /releases/latest` 무제한 태그 조회, 4x HTTP 206 Range 다운로드, `SHA256SUMS` 검증, Zip-Slip/Symlink 차단 `tar.gz` 추출
- [x] 8단계 트랜잭션 파이프라인(`sudoers`~`ssh-key`), `--only`/`--skip`, `--dry-run`, Notice 수집/출력
- [x] 3단계 `--rebuild` 환경 보정 체인

## Hybrid CLI + `tcell/v2` TUI
- [x] 4탭 대시보드(`[1] Installed`, `[2] Catalogs`, `[3] Components`, `[4] Maintenance`)
- [x] 비동기 백그라운드 버전 확인 및 반응형 레이아웃(Wide / 80×24 Stacked)
- [x] 한글 2벌식 자모·전각 문자 단축키 정규화 및 마우스 클릭/휠 지원
- [x] 3종 모달(트랜잭션 설정, Transaction Summary 확인, 단축키 도움말)
- [x] `screen.Suspend()` / `Resume()` 일반 터미널 트랜잭션 실행 모델
- [x] `--no-tui` 텍스트 번호 입력식 대화형 메뉴 폴백

## 패키징 및 정적 검증
- [x] `CGO_ENABLED=0` 순수 정적 바이너리 (`ldd` 검증 통과)
- [x] 4개 플랫폼 `.tar.gz` 통합 번들 + `install-sciectl.sh` + `SHA256SUMS` 생성 및 검증
