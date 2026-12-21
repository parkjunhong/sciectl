# 02. 도구 자체 생성 데이터 정리(`--purge`) 표준 계약서

## 1. 목적 및 배경

`sciectl`은 설치·업데이트 시점의 바이너리, 자동완성(`.completion`), `man` 페이지, 그리고 `post-install` 훅이 역추적한 정적 자원(`EXTRA_FILES`, `EXTRA_DIRS`, `SHELL_BLOCKS`)만 관리할 수 있습니다.
`sshctl`의 `~/.sshctl/`(`configuration.conf`, `masterkey.pem`, `settings.json`)처럼 **도구가 실행 중 자체적으로 생성하는 설정·키·캐시·데이터**는 도구 스스로 정리할 수 있는 표준 인터페이스를 제공하고, `sciectl remove`가 이를 안전하게 호출합니다.

---

## 2. 선언 방식 (Canonical 경로 및 외부 `.release`)

### 2.1 스크립트 기반 도구: `<도구명>.purge`
Canonical 디렉토리에 `<도구명>.purge` 파일을 배치합니다 (예: `net/sshctl/sshctl.purge`).
HTTP 0바이트 응답(`Empty Response`) 오류를 방지하고 사용자 확인 화면에 삭제 대상 안내를 표시하기 위해 아래 `KEY=VALUE` 형식을 사용합니다.

```ini
# net/sshctl/sshctl.purge
PURGE_ARGS=--purge --yes
PURGE_SUMMARY=~/.sshctl (configuration.conf, masterkey.pem, settings.json)
```

| 필드 | 필수 | 기본값 | 설명 |
| :--- | :---: | :--- | :--- |
| `PURGE_ARGS` | 선택 | `--purge --yes` | `sciectl`이 도구 실행 시 전달할 Long Option 플래그 목록 (`--*`만 허용, 쉘 메타문자 금지) |
| `PURGE_SUMMARY` | 권장 | `""` | 확인 프롬프트/TUI 모달 및 실패 시 수동 삭제 안내에 표시할 데이터 경로 요약 |

### 2.2 외부 GitHub Release 도구: `<도구명>.release`
외부 릴리스 도구 매니페스트(`<tool>.release`)에 동일 필드를 선언합니다.

```ini
PURGE_ARGS=--purge --yes
PURGE_SUMMARY=~/.config/<tool>
```

---

## 3. `.meta` 영속화 (오프라인 삭제 및 Version Skew 방지)

`sciectl`은 **설치/업데이트(`InstallTool`) 시점**에 `<도구명>.purge` 또는 `.release` 선언을 읽어 로컬 매니페스트(`<cmd>.meta`)에 스냅샷으로 저장합니다. (`--rebuild` 실행 시에도 보존)

```ini
PURGE_SUPPORTED=true
PURGE_ARGS=--purge --yes
PURGE_SUMMARY=~/.sshctl (configuration.conf, masterkey.pem, settings.json)
```

- 삭제 시점에는 원격 저장소를 조회하지 않으므로 **오프라인에서도 동작**합니다.
- 구버전 바이너리가 설치된 상태에서 원격에 `.purge`가 새로 추가되더라도 잘못 호출되는 **Version Skew를 방지**합니다.

---

## 4. 도구 측 CLI 필수 계약

도구가 `--purge`를 지원하는 경우 다음 동작을 준수해야 합니다.

1. **`<도구> --purge` (단독 대화형 실행)**:
   - 삭제 대상 경로를 안내한 뒤 `y/N` 확인 후 제거합니다.
2. **`<도구> --purge --yes` (또는 `SCIECTL_NONINTERACTIVE=1`)**:
   - 확인 프롬프트 없이 즉시 자체 생성 데이터를 제거합니다.
   - 정리할 데이터가 이미 존재하지 않아도 **멱등(idempotent)하게 종료 코드 `0`**을 반환합니다.
   - 일부 경로를 삭제하지 못해 실패할 경우, 아래와 같이 표준 출력/에러에 잔여 경로를 출력하고 비정상 종료 코드(`!= 0`)를 반환할 수 있습니다:
     ```text
     PURGE_REMAINING_PATH=/home/user/.sshctl/masterkey.pem
     ```
3. **실행 시 `sciectl`이 주입하는 환경변수**:
   - `SCIECTL_CALLER=sciectl`
   - `SCIECTL_NONINTERACTIVE=1`
   - `SCIECTL_TARGET_SCOPE=local|global`
   - `SCIECTL_TOOL_ID=<canonical_id>`
   - `SCIECTL_CMD_NAME=<cmd_name>`
   - `SCIECTL_BIN_PATH=<bin_path>`

---

## 5. `sciectl` 삭제 파이프라인 및 안전장치

1. **기본 삭제 정책 (`apt remove` / `--purge` 모델)**:
   - **CLI**:
     - `sciectl remove --tool <도구>`: 바이너리 삭제 확인 후, `PURGE_SUPPORTED=true` 대상이 있으면 `PURGE_SUMMARY`를 표시하고 데이터 동반 삭제(`--purge`) 여부를 추가 질문합니다.
     - `sciectl remove --tool <도구> --purge [--yes]`: 데이터 삭제 전처리 + 본체 삭제를 수행합니다.
     - `sciectl remove --tool <도구> --yes`: 바이너리만 제거하고 보존된 데이터 경로(`PURGE_SUMMARY`)를 Notice로 안내합니다.
   - **TUI (`[1] Installed` → `[d]`)**:
     - `PURGE_SUPPORTED=true` 도구가 포함된 경우 제거 확인 모달에 `[Space]` 토글 옵션(`[ ] 도구 자체 생성 데이터/설정도 함께 삭제 (--purge)`)을 표시합니다.
2. **보안 및 권한 원칙**:
   - `sh -c` 없이 `exec.CommandContext`로 `BIN_PATH`를 직접 실행합니다 (타임아웃 `30s`).
   - `global` 스코프라도 **`sudo`로 실행하지 않고 현재 로그인 사용자 컨텍스트(Non-sudo)**에서 실행합니다.
3. **타 스코프 중복 설치 보호**:
   - `local`과 `global`에 동일 `CMD_NAME`이 모두 설치되어 있는 경우, 한쪽만 제거할 때 공용 사용자 데이터를 보호하기 위해 `--purge`를 자동 건너뛰고 Notice로 안내합니다.
4. **실패 시 동작**:
   - `--purge` 전처리가 실패하거나 타임아웃되면 실패 사유와 수동 삭제가 필요한 잔여 데이터 경로(`PURGE_SUMMARY` 및 `PURGE_REMAINING_PATH`)를 경고 및 Notice로 남긴 뒤, **도구 본체 삭제는 중단 없이 계속 진행**합니다.
