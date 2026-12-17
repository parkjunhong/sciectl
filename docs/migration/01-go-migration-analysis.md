# 01. Python → Go 이관 분석 및 레지스트리 계약

## 1. 이관 배경 및 목표

- **기존 한계**: 6,658줄 단일 Python 3 스크립트로 인해 `python3` 런타임 및 터미널 UI 확장에 제약이 존재했습니다.
- **전환 목표**: 실행 엔진을 `parkjunhong/sciectl` Go 정적 바이너리(`CGO_ENABLED=0`)로 분리하고, `parkjunhong/shellscripts`는 기본 카탈로그·스크립트 레지스트리로 유지합니다.

---

## 2. Phase 0 선행 작업과의 필수 연동 계약

선행 작업(`parkjunhong/shellscripts` `main` `a2ca3d4`, `sciectl v2026.12.17.3`)에서 `sciectl@python` 자가 업데이트에 `env/sciectl/sciectl.release` 자동 Hand-off 로직이 반영 완료되었습니다.  
`sciectl@go` 코드베이스에는 Python→Go 전환 레거시 코드를 일절 포함하지 않으며, 다음 2가지 연동 계약만 엄격히 준수합니다.

1. **자가 업데이트 루프 방지**: 환경변수 `_SCIECTL_SELF_UPDATED=1` 인식 시 자가 업데이트 체크를 1회 스킵 (`src/internal/selfupdate/updater.go`).
2. **Hand-off 스모크 테스트 통과 조건**: `sciectl --version` 실행 시 종료 코드 `0` 반환 및 표준 출력에 `"sciectl"` 문자열 포함 (`src/cmd/sciectl/main.go`).

---

## 3. 기존 상태·환경변수 100% 승계

- 로컬 도구 매니페스트: `${XDG_STATE_HOME:-~/.local/state}/sciectl/installed/tools/<cmd>.meta`
- 전역 도구 매니페스트: `/var/lib/sciectl/installed/tools/<cmd>.meta`
- SSH 키 매니페스트: `${XDG_STATE_HOME:-~/.local/state}/sciectl/installed/keys/<key>.meta`
- 자동완성 캐시: `${XDG_CACHE_HOME:-~/.cache}/sciectl/` (폴백 `/tmp/.sciectl_cache_<uid>`)
- 환경변수: `SCIECTL_REPO_URL`, `SCIECTL_REPO_WEB_URL`, `SCIECTL_GITHUB_WEB_URL`, `SCIECTL_GITHUB_API_URL`, `SCIECTL_REPO_TREE_API_URL`, `SCIECTL_FORCE_OS`, `SCIECTL_FORCE_ARCH`, `SCIECTL_AUTO_UPDATE`, `SCIECTL_NO_UPDATE`, `SCIECTL_DOWNLOAD_STREAMS`, `SCIECTL_PARALLEL_MIN_BYTES`, `GITHUB_TOKEN`/`GH_TOKEN`, 신규 `SCIECTL_LOCAL_REPO`
