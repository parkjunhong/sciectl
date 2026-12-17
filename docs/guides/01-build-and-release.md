# 01. 빌드, 정적 검증 및 릴리스 가이드

## 1. 로컬 빌드 및 품질 게이트 (`Makefile`)

| 타겟 | 설명 |
| :--- | :--- |
| `make build` | 현재 플랫폼용 `CGO_ENABLED=0` 순수 정적 바이너리 빌드 (`bin/sciectl`) |
| `make check` | `go vet ./...` + `go test -race -count=1 ./...` 품질 게이트 |
| `make verify-static` | Linux 바이너리의 `ldd` 정적 링크 여부 검증 (`not a dynamic executable`) |
| `make cross-build` | 4개 플랫폼(`linux/amd64`, `linux/arm64`, `darwin/arm64`, `darwin/amd64`) 크로스 빌드 |
| `make bundle` | 4개 플랫폼 통합 `.tar.gz`, `install-sciectl.sh`, `SHA256SUMS` 생성 및 버전 치환 |
| `make verify-bundle` | 아카이브 내부 4개 필수 파일·버전 헤더 일치·`SHA256SUMS` 체크섬 검증 |

---

## 2. 릴리스 번들 내부 구조 (`sciectl-<os>-<arch>.tar.gz`)

```text
./sciectl                   # 0755 순수 정적 바이너리
./sciectl.completion        # 0644 (# @version : v#.#.# 치환)
./man/man1/sciectl.1        # 0644 (.TH 날짜/버전 치환)
./man/man5/sciectl-catalog.5 # 0644 (.TH 날짜/버전 치환)
```

릴리스 시 GitHub Releases 에셋으로 4개 `.tar.gz` 번들과 `install-sciectl.sh`(`RELEASE_VERSION` 치환), `SHA256SUMS`가 함께 업로드됩니다.

---

## 3. 태그 기반 자동 릴리스 (`.github/workflows/release.yml`)

```bash
git tag -a v1.0.0 -m "Release v1.0.0"
git push origin v1.0.0
```

태그 푸시 시 GitHub Actions가 자동으로 포맷/코딩 표준 검사 → `make check` → `make bundle` → `make verify-bundle` → GitHub Release 게시까지 일괄 수행합니다.
