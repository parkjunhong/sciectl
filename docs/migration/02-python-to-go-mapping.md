# 02. 기존 Python 함수 → Go 패키지 1:1 매핑표

| 기존 Python (`env/sciectl/sciectl`) | Go 패키지 / 파일 | 주요 변경 및 개선점 |
| :--- | :--- | :--- |
| 환경변수·OS/Arch 판별 (`TARGET_OS`, `_detect_release_platform`) | `src/internal/config/{schema,manager}.go` | `settings.json` 원자적 로드/저장 추가, `SCIECTL_LOCAL_REPO` 추가 |
| `AppContext` HTTP Keep-Alive, `fetch_bytes`, `detect_local_repo`, `manifest_collect_known_*` | `src/internal/registry/{source,tree,detect}.go` | `--repo-dir` → `SCIECTL_LOCAL_REPO` → `cwd`/상위 탐색 지원 |
| `load_catalogs_index`, `resolve_catalog`, `TransactionPlan` | `src/internal/catalog/{index,resolver}.go` | 섹션 순서 보존, 순환 참조 차단, `COMMADNS` 레거시 오타 호환 |
| `manifest_*`, `_remove_shell_block`, `is_newer_version`, `extract_script_*` | `src/internal/manifest/{store,shellblock,version}.go` | `ApplyShellBlock` Go 내장으로 Python 의존성 완전 제거 |
| `parse_release_manifest`, `resolve_github_release_tag`, `_download_external_parallel`, `_safe_extract_targz` | `src/internal/release/{spec,github,downloader,archive}.go` | Goroutine 기반 4x HTTP 206 Range 병렬 다운로드 및 `context.Context` 취소 |
| `detect_pkg_manager`, `is_package_installed` | `src/internal/syspkg/manager.go` | `exec.CommandContext` 슬라이스 전용 안전 실행 |
| `_build_bash_env_helper`, `execute_script` | `src/internal/hook/bashenv.go` | `sciectl_apply_shell_block` → `sciectl __internal apply-shell-block` 호출 |
| `setup_*`, `install_tool`, `_install_release_tool`, `check_records_update_status`, `_remove_tool_by_meta`, `_add_notice` | `src/internal/tx/{pipeline,tool_installer,updater,notice}.go` | 8단계 파이프라인 및 병렬 원격 버전 확인 통합 |
| `rebuild_local_bash_completion`, `rebuild_bash_completion_version`, `rebuild_local_bin_dir` | `src/internal/rebuild/chain.go` | 3단계 `asis -> tobe` 보정 체인 이식 |
| `check_and_self_update` | `src/internal/selfupdate/updater.go` | GitHub Releases 전용 자가 업데이트 + `_SCIECTL_SELF_UPDATED=1` 계약 |
| `_parse_with_long_options`, `cmd_*`, `StepSpinner`, `print_help` | `src/cmd/sciectl/*.go` | Long-Option 전용 파서, Hybrid CLI + TUI 분기, `__internal` 헬퍼 |
| (신규) 4탭 통합 TUI | `src/internal/{input,ui,app}/*.go` | `tcell/v2` + `rivo/uniseg`, 한글 2벌식 단축키, `Suspend/Resume` |
