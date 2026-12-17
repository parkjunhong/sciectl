#!/usr/bin/env bash
# =======================================
# @author : parkjunhong77@gmail.com
# @title : Go 기반 sciectl 독립 부트스트랩 설치 스크립트
# @license : Apache License 2.0
# @since : 2026-12-17
# @desc : support macOS 12+, Ubuntu 24+, Rocky Linux 9+, RHEL 9+, Arch Linux
# @installation :
#   curl -fsSL https://raw.githubusercontent.com/parkjunhong/sciectl/main/scripts/install-sciectl.sh | bash
# =======================================
readonly RELEASE_VERSION="dev"

set -euo pipefail

REPO="${SCIECTL_SELF_REPO:-parkjunhong/sciectl}"
GITHUB_WEB_URL="${SCIECTL_GITHUB_WEB_URL:-https://github.com}"
TARGET_SCOPE="${SCIECTL_TARGET_SCOPE:-local}"
REQUESTED_VERSION=""

print_help() {
  cat <<'EOF'
사용법: install-sciectl.sh [옵션]

GitHub Releases(parkjunhong/sciectl)에서 현재 OS/아키텍처에 맞는 정적 바이너리 번들
(sciectl, sciectl.completion, man1/man5 매뉴얼)을 다운로드하고 SHA256SUMS 무결성 검증 후 설치합니다.

옵션 (Long Option 전용):
  --target <local|global>   설치 범위 지정 (local: ~/.local/bin, global: /usr/local/bin, 기본값: local)
  --version <TAG>           특정 릴리스 태그 지정 (예: v1.0.0, 미지정 시 latest 자동 조회)
  --repo <OWNER/REPO>       릴리스 저장소 재정의 (기본값: parkjunhong/sciectl)
  --script-version          설치 스크립트 버전 출력
  --help                    도움말 출력
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --help)
      print_help
      exit 0
      ;;
    --script-version)
      printf "install-sciectl.sh %s\n" "$RELEASE_VERSION"
      exit 0
      ;;
    --target)
      TARGET_SCOPE="${2:?--target 값이 필요합니다 (local 또는 global)}"
      shift 2
      ;;
    --target=*)
      TARGET_SCOPE="${1#*=}"
      shift
      ;;
    --version)
      REQUESTED_VERSION="${2:?--version 값이 필요합니다}"
      shift 2
      ;;
    --version=*)
      REQUESTED_VERSION="${1#*=}"
      shift
      ;;
    --repo)
      REPO="${2:?--repo 값이 필요합니다}"
      shift 2
      ;;
    --repo=*)
      REPO="${1#*=}"
      shift
      ;;
    *)
      printf "[ERROR] 알 수 없는 옵션입니다: %s (--help 참조)\n" "$1" >&2
      exit 1
      ;;
  esac
done

case "$TARGET_SCOPE" in
  local|global) ;;
  *)
    printf "[ERROR] --target 값은 'local' 또는 'global'이어야 합니다: %s\n" "$TARGET_SCOPE" >&2
    exit 1
    ;;
esac

for req_cmd in curl tar; do
  if ! command -v "$req_cmd" >/dev/null 2>&1; then
    printf "[ERROR] 필수 명령어가 없습니다: %s\n" "$req_cmd" >&2
    exit 1
  fi
done

detect_os() {
  local raw="${SCIECTL_FORCE_OS:-$(uname -s)}"
  case "$(printf '%s' "$raw" | tr '[:upper:]' '[:lower:]')" in
    linux) printf 'linux' ;;
    darwin) printf 'darwin' ;;
    *)
      printf "[ERROR] 지원하지 않는 OS입니다: %s\n" "$raw" >&2
      exit 1
      ;;
  esac
}

detect_arch() {
  local raw="${SCIECTL_FORCE_ARCH:-$(uname -m)}"
  case "$(printf '%s' "$raw" | tr '[:upper:]' '[:lower:]')" in
    x86_64|amd64) printf 'amd64' ;;
    aarch64|arm64) printf 'arm64' ;;
    *)
      printf "[ERROR] 지원하지 않는 CPU 아키텍처입니다: %s\n" "$raw" >&2
      exit 1
      ;;
  esac
}

sha256_file() {
  local f="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$f" | awk '{print tolower($1)}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$f" | awk '{print tolower($1)}'
  else
    printf "[ERROR] sha256sum 또는 shasum 명령어가 필요합니다.\n" >&2
    exit 1
  fi
}

resolve_latest_tag() {
  local latest_url="${GITHUB_WEB_URL%/}/${REPO}/releases/latest"
  local loc
  loc="$(curl -fsSI -o /dev/null -w '%{redirect_url}' "$latest_url" 2>/dev/null || true)"
  if [[ "$loc" == *"/releases/tag/"* ]]; then
    printf '%s' "${loc##*/releases/tag/}" | sed 's/[?#].*$//'
    return 0
  fi
  printf "[ERROR] 최신 릴리스 태그를 조회하지 못했습니다: %s\n" "$latest_url" >&2
  exit 1
}

install_file_atomic() {
  local src="$1"
  local dest="$2"
  local mode="$3"
  local use_sudo="$4"
  local os_name="$5"

  if [[ "$use_sudo" == "true" ]]; then
    local owner="root:root"
    [[ "$os_name" == "darwin" ]] && owner="root:wheel"
    sudo mkdir -p "$(dirname "$dest")"
    sudo install -m "$mode" "$src" "$dest"
    sudo chown "$owner" "$dest"
  else
    mkdir -p "$(dirname "$dest")"
    install -m "$mode" "$src" "$dest"
  fi
}

OS_NAME="$(detect_os)"
ARCH_NAME="$(detect_arch)"
TAG="$REQUESTED_VERSION"
if [[ -z "$TAG" ]]; then
  TAG="$(resolve_latest_tag)"
fi

ASSET_NAME="sciectl-${OS_NAME}-${ARCH_NAME}.tar.gz"
BASE_DL="${GITHUB_WEB_URL%/}/${REPO}/releases/download/${TAG}"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/sciectl-install.XXXXXX")"
cleanup() {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

printf "[⬇️ ] sciectl %s (%s/%s) 다운로드 중...\n" "$TAG" "$OS_NAME" "$ARCH_NAME"
curl -fsSL -o "${TMP_DIR}/${ASSET_NAME}" "${BASE_DL}/${ASSET_NAME}"
curl -fsSL -o "${TMP_DIR}/SHA256SUMS" "${BASE_DL}/SHA256SUMS"

EXPECTED_SHA="$(awk -v target="$ASSET_NAME" '{
  fname = $2;
  sub(/^\*/, "", fname);
  sub(/^\.\//, "", fname);
  if (fname == target) { print tolower($1); exit }
}' "${TMP_DIR}/SHA256SUMS")"

if [[ -z "$EXPECTED_SHA" ]]; then
  printf "[ERROR] SHA256SUMS에서 %s 항목을 찾을 수 없습니다.\n" "$ASSET_NAME" >&2
  exit 1
fi

ACTUAL_SHA="$(sha256_file "${TMP_DIR}/${ASSET_NAME}")"
if [[ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]]; then
  printf "[ERROR] 체크섬 불일치 (%s): expected=%s, actual=%s\n" "$ASSET_NAME" "$EXPECTED_SHA" "$ACTUAL_SHA" >&2
  exit 1
fi
printf "[🔐] SHA-256 무결성 검증 통과 (%s)\n" "$ASSET_NAME"

EXTRACT_DIR="${TMP_DIR}/extract"
mkdir -p "$EXTRACT_DIR"
tar -xzf "${TMP_DIR}/${ASSET_NAME}" -C "$EXTRACT_DIR"

NEW_BIN="${EXTRACT_DIR}/sciectl"
if [[ ! -f "$NEW_BIN" ]]; then
  printf "[ERROR] 아카이브 내부에서 sciectl 바이너리를 찾을 수 없습니다.\n" >&2
  exit 1
fi
chmod 0755 "$NEW_BIN"

SMOKE_OUT="$("$NEW_BIN" --version 2>&1 || true)"
if [[ "$SMOKE_OUT" != *"sciectl"* ]]; then
  printf "[ERROR] 바이너리 스모크 테스트 실패 (--version): %s\n" "$SMOKE_OUT" >&2
  exit 1
fi
BIN_SHA="$(sha256_file "$NEW_BIN")"

USE_SUDO="false"
if [[ "$TARGET_SCOPE" == "global" ]]; then
  DEST_BIN="/usr/local/bin/sciectl"
  META_DIR="/var/lib/sciectl/installed/tools"
  MAN_BASE="/usr/local/share/man"
  if [[ "$OS_NAME" == "darwin" ]]; then
    COMP_DEST="${HOME}/.bash_completion.d/sciectl.completion"
    if command -v brew >/dev/null 2>&1; then
      BP="$(brew --prefix)"
      [[ -d "${BP}/etc/bash_completion.d" ]] && COMP_DEST="${BP}/etc/bash_completion.d/sciectl.completion"
      [[ -d "${BP}/share/man" ]] && MAN_BASE="${BP}/share/man"
    fi
  else
    COMP_DEST="/usr/share/bash-completion/completions/sciectl"
    [[ ! -d "/usr/share/bash-completion/completions" ]] && COMP_DEST="/etc/bash_completion.d/sciectl.completion"
  fi
  [[ ! -w "/usr/local/bin" ]] && USE_SUDO="true"
else
  DEST_BIN="${HOME}/.local/bin/sciectl"
  XDG_STATE="${XDG_STATE_HOME:-${HOME}/.local/state}"
  XDG_DATA="${XDG_DATA_HOME:-${HOME}/.local/share}"
  META_DIR="${XDG_STATE}/sciectl/installed/tools"
  MAN_BASE="${XDG_DATA}/man"
  if [[ "$OS_NAME" == "darwin" ]]; then
    COMP_DEST="${HOME}/.bash_completion.d/sciectl.completion"
  else
    COMP_DEST="${XDG_DATA}/bash-completion/completions/sciectl"
  fi
fi

install_file_atomic "$NEW_BIN" "$DEST_BIN" 0755 "$USE_SUDO" "$OS_NAME"

INSTALLED_COMP=""
if [[ -f "${EXTRACT_DIR}/sciectl.completion" ]]; then
  install_file_atomic "${EXTRACT_DIR}/sciectl.completion" "$COMP_DEST" 0644 "$USE_SUDO" "$OS_NAME"
  INSTALLED_COMP="$COMP_DEST"
fi

INSTALLED_MANS=""
for rel_man in "man1/sciectl.1" "man5/sciectl-catalog.5"; do
  if [[ -f "${EXTRACT_DIR}/man/${rel_man}" ]]; then
    install_file_atomic "${EXTRACT_DIR}/man/${rel_man}" "${MAN_BASE}/${rel_man}" 0644 "$USE_SUDO" "$OS_NAME"
    if [[ -n "$INSTALLED_MANS" ]]; then
      INSTALLED_MANS="${INSTALLED_MANS}:${MAN_BASE}/${rel_man}"
    else
      INSTALLED_MANS="${MAN_BASE}/${rel_man}"
    fi
  fi
done

NOW_ISO="$(date +%Y-%m-%dT%H:%M:%S%z)"
META_TMP="${TMP_DIR}/sciectl.meta"
cat > "$META_TMP" <<EOF
TOOL_ID=env/sciectl
CMD_NAME=sciectl
TARGET_SCOPE=${TARGET_SCOPE}
SOURCE_TYPE=release
SOURCE_REPO=${REPO}
VERSION=${TAG}
BIN_SHA256=${BIN_SHA}
BIN_PATH=${DEST_BIN}
COMPLETION_PATH=${INSTALLED_COMP}
MAN_PATHS=${INSTALLED_MANS}
EXTRA_FILES=
EXTRA_DIRS=
SHELL_BLOCKS=
INSTALLED_AT=${NOW_ISO}
UPDATED_AT=${NOW_ISO}
EOF
install_file_atomic "$META_TMP" "${META_DIR}/sciectl.meta" 0644 "$USE_SUDO" "$OS_NAME"

printf "[✅] sciectl %s 설치 완료: %s\n" "$TAG" "$DEST_BIN"
if [[ "$TARGET_SCOPE" == "local" ]] && [[ ":${PATH}:" != *":${HOME}/.local/bin:"* ]]; then
  printf "[💡] 현재 쉘 PATH에 ~/.local/bin 이 없습니다. 아래 명령으로 추가하세요:\n"
  printf '     export PATH="$PATH:%s/.local/bin"\n' "$HOME"
fi
