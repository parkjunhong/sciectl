# 04. 단계별 전환 로드맵

- **Phase 0 (완료 — `parkjunhong/shellscripts` `main` `a2ca3d4`, `v2026.12.17.3`)**:
  - `env/sciectl/sciectl`에 `env/sciectl/sciectl.release` 병렬 감지 → `SHA256SUMS`·`--version` 스모크 검증 → 원자적 교체·`os.execv` Hand-off 로직 반영 완료.
- **Phase 1 (완료 — `parkjunhong/sciectl`)**:
  - 저장소 스캐폴딩(`go.mod`, `Makefile`, CI/Release 워크플로우), 백엔드 핵심 도메인 10개 패키지 및 Long-Option CLI 6개 서브커맨드·`--rebuild`·`__internal` 구현.
- **Phase 2 (완료 — `parkjunhong/sciectl`)**:
  - `tcell/v2` + `rivo/uniseg` 기반 4탭 Hybrid TUI(`input`, `ui`, `app`), 한글 2벌식 단축키 정규화, 3종 모달, `Suspend/Resume` 트랜잭션 실행 모델 구현.
- **Phase 3 (완료 — `parkjunhong/sciectl`)**:
  - `install/sciectl.completion`, `scripts/install-sciectl.sh`, `man1`/`man5`, `docs/` 5분류 문서 허브 구축, `make check`·`make bundle`·`make verify-bundle` 및 Python↔Go CLI 동등성 실측 검증 완료 (`v1.0.0` 릴리스 준비 완료).
- **Phase 4a / 4b (후속 — `v1.0.0` 릴리스 후 `parkjunhong/shellscripts`)**:
  - **4a (유예 기간)**: `env/sciectl/sciectl.release` 등록(Hand-off Python 파일 임시 병존) → 기존 서버 1-Hop/2-Hop 자동 Go 승격 검증.
  - **4b (최종 정리)**: `env/sciectl/sciectl` 제거 및 148개 `README.md` 부트스트랩 안내를 `install-sciectl.sh` 1줄 명령으로 일괄 갱신.
