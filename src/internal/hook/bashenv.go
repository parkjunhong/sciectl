package hook

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/parkjunhong/sciectl/src/internal/registry"
)

// TrackedArtifacts represents reverse-tracked files, directories, and shell blocks reported by hooks.
type TrackedArtifacts struct {
	Files       []string
	Dirs        []string
	ShellBlocks []string // "<target_file>|<block_id>"
}

// ExecOptions configures how an external Bash installer/command/post-install hook executes.
type ExecOptions struct {
	SelfBin       string
	BashEnvFile   string
	NoticeFile    string
	TrackFile     string
	ExtraEnv      map[string]string
	Stdin         io.Reader
	Stdout        io.Writer
	Stderr        io.Writer
	ScriptContent []byte // Optional pre-fetched script bytes (used for post-install hooks)
}

// BuildBashEnvHelper builds the BASH_ENV helper script injected into external Bash scripts.
// Notably, sciectl_apply_shell_block invokes "<self> __internal apply-shell-block" directly,
// completely eliminating any Python runtime dependency.
func BuildBashEnvHelper() string {
	return `
if [[ -t 1 ]]; then
  COLOR_ERROR='\033[1;31m'
  COLOR_WARN='\033[1;33m'
  COLOR_INFO='\033[1;32m'
  COLOR_NC='\033[0m'
else
  COLOR_ERROR=''
  COLOR_WARN=''
  COLOR_INFO=''
  COLOR_NC=''
fi
echo_e() { printf "${COLOR_ERROR}%s${COLOR_NC}\n" "$*"; }
echo_w() { printf "${COLOR_WARN}%s${COLOR_NC}\n" "$*"; }
echo_i() { printf "${COLOR_INFO}%s${COLOR_NC}\n" "$*"; }
_add_notice() {
  local msg="${1:-}"
  local forced="${2:-true}"
  [[ -n "$msg" && -n "${NOTICE_MESSAGES_TEMP_FILE:-}" ]] || return 0
  if [[ "$forced" == "false" ]] && grep -Fxq "$msg" "$NOTICE_MESSAGES_TEMP_FILE" 2>/dev/null; then
    return 0
  fi
  echo "$msg" >> "$NOTICE_MESSAGES_TEMP_FILE"
}
error_exit() {
  echo_e "[ERROR] ${1:-알 수 없는 오류} (line: ${2:-unknown})" >&2
  exit 1
}
sciectl_track_file() {
  local p="${1:-}"
  [[ -n "$p" && -n "${SCIECTL_TRACK_FILE:-}" ]] || return 0
  echo "FILE|$p" >> "$SCIECTL_TRACK_FILE"
}
sciectl_track_dir() {
  local d="${1:-}"
  [[ -n "$d" && -n "${SCIECTL_TRACK_FILE:-}" ]] || return 0
  echo "DIR|$d" >> "$SCIECTL_TRACK_FILE"
}
sciectl_track_shell_block() {
  local target_file="${1:-}"
  local block_id="${2:-}"
  [[ -n "$target_file" && -n "$block_id" && -n "${SCIECTL_TRACK_FILE:-}" ]] || return 0
  echo "SHELL_BLOCK|${target_file}|${block_id}" >> "$SCIECTL_TRACK_FILE"
}
sciectl_track_block() {
  sciectl_track_shell_block "$@"
}
sciectl_apply_shell_block() {
  local block_id="${1:-}"
  local target_file="${2:-${SCIECTL_BASH_ENV_FILE:-$HOME/.bashrc}}"
  [[ -n "$block_id" && -n "$target_file" ]] || return 1
  local sciectl_bin="${SCIECTL_BIN:-sciectl}"
  "$sciectl_bin" __internal apply-shell-block --file "$target_file" --id "$block_id"
  local rc=$?
  if [[ $rc -eq 0 ]]; then
    sciectl_track_shell_block "$target_file" "$block_id"
  fi
  return $rc
}
`
}

// ParseTrackFile parses the pipe-delimited tracking file written by BASH_ENV helpers.
func ParseTrackFile(trackPath string) TrackedArtifacts {
	res := TrackedArtifacts{}
	data, err := os.ReadFile(trackPath)
	if err != nil {
		return res
	}
	seenF := make(map[string]struct{})
	seenD := make(map[string]struct{})
	seenB := make(map[string]struct{})

	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "FILE|"):
			p := strings.TrimSpace(strings.TrimPrefix(line, "FILE|"))
			if p != "" {
				if _, ok := seenF[p]; !ok {
					seenF[p] = struct{}{}
					res.Files = append(res.Files, p)
				}
			}
		case strings.HasPrefix(line, "DIR|"):
			d := strings.TrimSpace(strings.TrimPrefix(line, "DIR|"))
			if d != "" {
				if _, ok := seenD[d]; !ok {
					seenD[d] = struct{}{}
					res.Dirs = append(res.Dirs, d)
				}
			}
		case strings.HasPrefix(line, "SHELL_BLOCK|"):
			spec := strings.TrimSpace(strings.TrimPrefix(line, "SHELL_BLOCK|"))
			if spec != "" {
				if _, ok := seenB[spec]; !ok {
					seenB[spec] = struct{}{}
					res.ShellBlocks = append(res.ShellBlocks, spec)
				}
			}
		}
	}
	return res
}

// ExecuteScript fetches (unless ScriptContent is provided), validates, and runs a Bash script
// with BASH_ENV helper injection.
func ExecuteScript(ctx context.Context, src *registry.Source, scriptRef string, opts ExecOptions) error {
	if strings.HasPrefix(scriptRef, "http://") {
		return fmt.Errorf("보안 정책 위반: 평문 HTTP URL은 허용되지 않습니다 (HTTPS만 허용): %s", scriptRef)
	}

	data := opts.ScriptContent
	if len(data) == 0 {
		if src == nil {
			return errors.New("registry source is required")
		}
		fetched, err := src.FetchBytes(ctx, scriptRef)
		if err != nil {
			return fmt.Errorf("스크립트 로드 실패 (%s): %w", scriptRef, err)
		}
		data = fetched
	}
	if len(data) == 0 {
		return fmt.Errorf("로드된 스크립트 파일이 비어 있습니다: %s", path.Base(scriptRef))
	}
	if bytes.ContainsRune(data, 0) {
		return fmt.Errorf("파일이 유효한 텍스트 쉘 스크립트가 아닙니다: %s", path.Base(scriptRef))
	}

	sum := md5.Sum([]byte(scriptRef))
	refHash := hex.EncodeToString(sum[:])

	tmpScriptFile, err := os.CreateTemp(os.TempDir(), fmt.Sprintf("sciectl_exec_%s_*.sh", refHash[:8]))
	if err != nil {
		return fmt.Errorf("임시 스크립트 생성 실패: %w", err)
	}
	tmpScriptPath := tmpScriptFile.Name()
	if _, err := tmpScriptFile.Write(data); err != nil {
		closeErr := tmpScriptFile.Close()
		rmErr := os.Remove(tmpScriptPath)
		return fmt.Errorf("임시 스크립트 기록 실패: %w (close=%v, rm=%v)", err, closeErr, rmErr)
	}
	if err := tmpScriptFile.Close(); err != nil {
		rmErr := os.Remove(tmpScriptPath)
		return fmt.Errorf("임시 스크립트 닫기 실패: %w (rm=%v)", err, rmErr)
	}
	defer func() {
		if rmErr := os.Remove(tmpScriptPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return
		}
	}()

	linfo, lerr := os.Lstat(tmpScriptPath)
	if lerr != nil || (linfo.Mode()&os.ModeSymlink) != 0 {
		return fmt.Errorf("심볼릭 링크 공격이 감지되어 실행을 중단합니다: %s", tmpScriptPath)
	}
	if err := os.Chmod(tmpScriptPath, 0o700); err != nil {
		return fmt.Errorf("임시 스크립트 권한 설정 실패: %w", err)
	}

	tmpHelperFile, err := os.CreateTemp(os.TempDir(), "sciectl_helper_*.sh")
	if err != nil {
		return fmt.Errorf("임시 BASH_ENV 헬퍼 생성 실패: %w", err)
	}
	tmpHelperPath := tmpHelperFile.Name()
	if _, err := tmpHelperFile.WriteString(BuildBashEnvHelper()); err != nil {
		closeErr := tmpHelperFile.Close()
		rmErr := os.Remove(tmpHelperPath)
		return fmt.Errorf("임시 헬퍼 기록 실패: %w (close=%v, rm=%v)", err, closeErr, rmErr)
	}
	if err := tmpHelperFile.Close(); err != nil {
		rmErr := os.Remove(tmpHelperPath)
		return fmt.Errorf("임시 헬퍼 닫기 실패: %w (rm=%v)", err, rmErr)
	}
	defer func() {
		if rmErr := os.Remove(tmpHelperPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return
		}
	}()
	if err := os.Chmod(tmpHelperPath, 0o600); err != nil {
		return fmt.Errorf("임시 헬퍼 권한 설정 실패: %w", err)
	}

	selfBin := opts.SelfBin
	if selfBin == "" {
		if exe, exeErr := os.Executable(); exeErr == nil {
			selfBin = exe
		}
	}
	bashBin := "/bin/bash"
	if resolved, lookErr := exec.LookPath("bash"); lookErr == nil && resolved != "" {
		bashBin = resolved
	}

	env := os.Environ()
	env = append(env, "BASH_ENV="+tmpHelperPath)
	if selfBin != "" {
		env = append(env, "SCIECTL_BIN="+filepath.Clean(selfBin))
	}
	if opts.BashEnvFile != "" {
		env = append(env, "SCIECTL_BASH_ENV_FILE="+opts.BashEnvFile)
	}
	if opts.NoticeFile != "" {
		env = append(env, "NOTICE_MESSAGES_TEMP_FILE="+opts.NoticeFile)
	}
	if opts.TrackFile != "" {
		env = append(env, "SCIECTL_TRACK_FILE="+opts.TrackFile)
	}
	for k, v := range opts.ExtraEnv {
		env = append(env, k+"="+v)
	}

	cmd := exec.CommandContext(ctx, bashBin, tmpScriptPath)
	cmd.Env = env
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("'%s' 실행 실패: %w", path.Base(scriptRef), err)
	}
	return nil
}
