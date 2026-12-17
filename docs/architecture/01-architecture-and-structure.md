# 01. 아키텍처 및 디렉토리 구조

## 1. 엔진 ↔ 레지스트리 분리 아키텍처

`sciectl`은 실행 엔진(`parkjunhong/sciectl`)과 카탈로그·스크립트 레지스트리(`parkjunhong/shellscripts`)를 엄격히 분리합니다.

- **Engine (`parkjunhong/sciectl`)**: Go 단일 정적 바이너리(`CGO_ENABLED=0`), 8단계 트랜잭션 오케스트레이터, 4x HTTP Range 다운로더, `tcell/v2` 4탭 Hybrid TUI, 자가 업데이트.
- **Default Registry (`parkjunhong/shellscripts`)**: `env/catalogs/catalogs.ini`, `*.catalog`, Canonical `<cat>/<tool>/`, 외부 릴리스 매니페스트 `*.release`, `env/{installers,commands,keys}/`.

### 두 저장소 간 정적 계약 4가지

1. **카탈로그 인덱스/매니페스트**: `catalogs.ini` 섹션 순서 보존 및 `*.catalog`의 `INCLUDES` 순환 방지 재귀 병합 (`\` 줄바꿈 연속, `COMMADNS` 레거시 오타 호환).
2. **Canonical 리소스 구조**: 원격(GitHub Raw + Git Trees API) 및 로컬(`--local` / `--repo-dir` / `SCIECTL_LOCAL_REPO` / `cwd` 상위 탐색) 동일 해석.
3. **외부 릴리스 매니페스트 (`*.release`)**: `HEAD /releases/latest` 무제한 태그 조회 → 4x HTTP 206 Range 다운로드 → `SHA256SUMS` 검증 → Zip-Slip/Symlink 차단 `tar.gz` 추출.
4. **후처리 훅 (`BASH_ENV`)**: `sciectl_track_file`, `sciectl_track_dir`, `sciectl_track_shell_block`/`sciectl_track_block`, `sciectl_apply_shell_block`(내부 `sciectl __internal apply-shell-block` 호출로 Python 의존성 완전 제거).

---

## 2. 단방향 패키지 의존성 구조

```text
src/cmd/sciectl
 ├── src/internal/app ──▶ ui, input, tx, rebuild, selfupdate, catalog, registry, manifest, config
 ├── src/internal/tx  ──▶ catalog, registry, manifest, release, syspkg, hook, config
 ├── src/internal/rebuild ──▶ registry, manifest, tx
 ├── src/internal/selfupdate ──▶ release, manifest, tx, config
 └── src/internal/{catalog,registry,manifest,config}
```

- **백엔드 10개 패키지**: Go 표준 라이브러리만 사용하며 `tcell`을 일절 import하지 않습니다.
- **TUI 3개 패키지 (`input`, `ui`, `app`)**: `github.com/gdamore/tcell/v2`, `github.com/rivo/uniseg`, `golang.org/x/sys`, `golang.org/x/term`만 의존합니다.
- **`ui` 순수성**: `ui` 패키지는 읽기 전용 `ViewModel`을 화면에 렌더링할 뿐 애플리케이션 상태를 변경하지 않습니다.

---

## 3. 코딩·보안·품질 규약

- `_ = fn()` 형태의 에러 묵살 금지 (CI 정적 검사로 강제 차단).
- 외부 명령 호출은 `exec.CommandContext(ctx, bin, args...)` 슬라이스 전달 전용 (`sh -c` 문자열 결합 금지).
- 모든 백그라운드 고루틴은 `context.Context` 및 `sync.WaitGroup`으로 안전하게 종료.
- CI 필수 게이트: `gofmt`, 에러 묵살 검사, `bash -n`, `make check`(`go vet` + `go test -race`), `make build` + `make verify-static`.
