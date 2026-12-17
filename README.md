# sciectl

**Script, Command, Installer & Environment Controller (Go Hybrid CLI + `tcell/v2` TUI)**

`sciectl`은 [`parkjunhong/shellscripts`](https://github.com/parkjunhong/shellscripts) 레지스트리를 소비하는 **Go 기반 무의존 단일 정적 바이너리(`CGO_ENABLED=0`)** 프로비저닝 엔진입니다.  
목적별 환경 카탈로그(`@catalog`)와 개별 컴포넌트(CLI 도구, 외부 GitHub Release 도구, 인스톨러, 사후 명령어, Sudoers 권한, SSH 공개키)를 리눅스 패키지 매니저(`dnf`/`apt`/`pacman`) 및 macOS(`brew`) 방식의 8단계 트랜잭션 파이프라인으로 일괄 설치·관리합니다.

---

## 주요 특징

- **Zero-Dependency 순수 정적 바이너리**: `python3`, `libncurses`, 동적 공유 라이브러리 의존성이 전혀 없으며 4개 플랫폼(`linux/amd64`, `linux/arm64`, `darwin/arm64`, `darwin/amd64`) 정적 번들을 제공합니다.
- **100% CLI 하위 호환성**: 기존 6개 서브커맨드(`install`, `update`, `remove`, `list`, `info`, `refresh`)와 `--rebuild`, 모든 Long Option 규격(Short Option 엄격 배제), 기존 상태 경로(`~/.local/state/sciectl`, `/var/lib/sciectl`, `~/.cache/sciectl`) 및 `SCIECTL_*` 환경변수를 그대로 유지합니다.
- **Hybrid CLI + `tcell/v2` 4탭 TUI**:
  - `[1] Installed`: 비동기 원격 버전 조회, 업데이트 배지, 다중 선택 일괄 업데이트(`u`)/제거(`d`), Scope(`t`)·정렬(`s`)·검색(`/`)
  - `[2] Catalogs`: `INCLUDES` 상속 병합 실시간 프리뷰 + 트랜잭션 설정 모달(8단계 체크박스, `--target`, `--user`, `--dry-run`, `--force`)
  - `[3] Components`: `Tools`/`Installers`/`Commands`/`SSH Keys` 서브필터 + 퍼지 검색(`/`) + README/Release 상세 프리뷰
  - `[4] Maintenance`: 자동완성 캐시 `refresh`(컬러 Unified Diff 뷰어 내장), `--rebuild` Dry-Run/실행, `sciectl` 자가 업데이트
  - **Suspend / Resume 모델**: 실제 트랜잭션 실행 시 Alt-Screen을 해제하고 일반 터미널에서 `sudo`·패키지 매니저·Bash 훅을 실행한 뒤 안전하게 TUI로 복귀합니다.
  - **한글 2벌식 자모 단축키 정규화**: 한/영 전환 없이 `ㅂ`→`q`, `ㅕ`→`u`, `ㅇ`→`d`, `ㄱ`→`r` 등이 즉시 동작합니다.
- **고속·안전 외부 릴리스 파이프라인**: `HEAD /releases/latest` 무제한 태그 조회 → 4x HTTP 206 Range 병렬 다운로드 → `SHA256SUMS` 검증 → Zip-Slip/Symlink 차단 안전 `tar.gz` 추출.

---

## 빠른 설치 (1줄 부트스트랩)

```bash
# 사용자 로컬 설치 (~/.local/bin/sciectl + completion + man1/man5 + sciectl.meta)
curl -fsSL https://raw.githubusercontent.com/parkjunhong/sciectl/main/scripts/install-sciectl.sh | bash

# 시스템 전역 설치 (/usr/local/bin/sciectl)
curl -fsSL https://raw.githubusercontent.com/parkjunhong/sciectl/main/scripts/install-sciectl.sh | bash -s -- --target global
```

---

## 빠른 사용 예시

```bash
# 4탭 통합 TUI 대시보드 실행 (TTY)
sciectl
sciectl --tui

# 카탈로그 및 컴포넌트 목록 조회
sciectl list --type all
sciectl list --installed --orderby time/desc

# 카탈로그 및 개별 도구 상세 조회
sciectl info --catalog default-devops
sciectl info --tool docker/dockmon

# 다중 카탈로그 무인 일괄 설치 및 Dry-Run 미리보기
sciectl install --catalog default-server,docker --dry-run
sciectl install --catalog default-server,docker --user parkjunhong --yes

# 로컬 shellscripts 레지스트리 지정 실행
sciectl list --type all --local --repo-dir /path/to/shellscripts

# 설치된 도구 업데이트 / 제거 / 환경 보정 / 자동완성 캐시 갱신
sciectl update --tool docker/dockmon --yes
sciectl remove --tool sys/vim-cli --dry-run
sciectl --rebuild --dry-run
sciectl refresh
```

---

## 소스 빌드 및 검증

```bash
make check          # go vet ./... + go test -race -count=1 ./...
make build          # CGO_ENABLED=0 정적 바이너리 빌드 (./bin/sciectl)
make verify-static  # ldd 정적 링크 검증
make bundle         # 4타겟 .tar.gz + install-sciectl.sh + SHA256SUMS 생성
make verify-bundle  # 번들 구조·버전 헤더·체크섬 일괄 검증
```

---

## 기술 문서 허브

전체 아키텍처, 명세, UI 설계, 빌드·릴리스 가이드 및 Python→Go 이관 문서는 [docs/README.md](docs/README.md)에서 확인할 수 있습니다.

## 라이선스

[Apache License 2.0](LICENSE)
