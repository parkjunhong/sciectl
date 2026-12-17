# `sciectl` 기술 문서 허브 (`docs/`)

`dockmon` 표준 5분류 체계에 따라 `sciectl`의 아키텍처, 기능 명세, TUI 설계, 빌드·릴리스 절차 및 Python→Go 이관 문서를 관리합니다.

| 분류 | 문서 | 설명 |
| :--- | :--- | :--- |
| **Architecture** | [01-architecture-and-structure.md](architecture/01-architecture-and-structure.md) | 엔진-레지스트리 분리 아키텍처, 디렉토리 구조, 단방향 의존성 그래프, 코딩·보안 규약 |
| **Specs** | [01-cli-and-tui-spec.md](specs/01-cli-and-tui-spec.md) | 6개 서브커맨드, Long Option 규격, 실행 모드 분기, 4탭 TUI 단축키·동작 명세 |
| **Design** | [01-ui-theme-and-layout.md](design/01-ui-theme-and-layout.md) | `tcell/v2` TrueColor 테마, 반응형 레이아웃, CJK 폭 계산, Suspend/Resume 시퀀스 |
| **Guides** | [01-build-and-release.md](guides/01-build-and-release.md) | `Makefile` 빌드, 정적 링크 검증, 4타겟 릴리스 번들 및 부트스트랩 가이드 |
| **Migration** | [migration/README.md](migration/README.md) | Python → Go 이관 분석, 1:1 매핑표, 기능 동등성 체크리스트, 단계별 로드맵 |
