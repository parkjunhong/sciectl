# Python → Go 이관 문서 (`docs/migration/`)

기존 `parkjunhong/shellscripts`의 단일 Python 3 스크립트(`env/sciectl/sciectl`, `v2026.12.17.3`)를 Go 기반 독립 저장소(`parkjunhong/sciectl`)로 전환하는 과정의 분석·매핑·검증·로드맵 문서입니다.

- [01-go-migration-analysis.md](01-go-migration-analysis.md): 이관 배경, 레지스트리 계약 및 무중단 Hand-off 연동 계약
- [02-python-to-go-mapping.md](02-python-to-go-mapping.md): 기존 Python 주요 함수 → Go 패키지 1:1 매핑표
- [03-feature-parity-checklist.md](03-feature-parity-checklist.md): CLI·백엔드·TUI 기능 동등성 검증 체크리스트
- [04-development-roadmap.md](04-development-roadmap.md): Phase 0 ~ Phase 4b 단계별 전환 로드맵
