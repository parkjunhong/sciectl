package tx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/release"
)

const (
	defaultPurgeTimeout  = 30 * time.Second
	purgeRemainingPrefix = "PURGE_REMAINING_PATH="
)

var allowedPurgeFlagRe = regexp.MustCompile(`^--[A-Za-z0-9][A-Za-z0-9._=-]*$`)

// PurgeSpec holds declarative self-purge metadata extracted from <tool>.purge or <tool>.release.
type PurgeSpec struct {
	Supported bool
	Args      string
	Summary   string
}

// ParsePurgeSpec parses a KEY=VALUE <tool>.purge declaration file.
func ParsePurgeSpec(text string) PurgeSpec {
	kv := make(map[string]string)
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		k := strings.ToUpper(strings.TrimSpace(line[:eq]))
		v := strings.TrimSpace(line[eq+1:])
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		kv[k] = strings.TrimSpace(v)
	}
	return PurgeSpec{
		Supported: true,
		Args:      kv["PURGE_ARGS"],
		Summary:   kv["PURGE_SUMMARY"],
	}
}

// FetchPurgeSpec fetches <resolvedRef>.purge from the registry with a short timeout and no retries.
func (e *Engine) FetchPurgeSpec(ctx context.Context, resolvedRef string) PurgeSpec {
	if resolvedRef == "" || strings.HasPrefix(resolvedRef, "http://") || strings.HasPrefix(resolvedRef, "https://") {
		return PurgeSpec{}
	}
	data, err := e.src.FetchBytesWithOptions(ctx, resolvedRef+".purge", registry.FetchOptions{
		Timeout:    5 * time.Second,
		MaxRetries: 0,
		NoCache:    true,
	})
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return PurgeSpec{}
	}
	return ParsePurgeSpec(string(data))
}

func resolveReleasePurgeSpec(spec *release.Spec) PurgeSpec {
	if spec == nil {
		return PurgeSpec{}
	}
	args := strings.TrimSpace(spec.PurgeArgs)
	summary := strings.TrimSpace(spec.PurgeSummary)
	if args == "" && summary == "" {
		return PurgeSpec{}
	}
	return PurgeSpec{
		Supported: true,
		Args:      args,
		Summary:   summary,
	}
}

func sanitizePurgeArgs(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []string{"--purge", "--yes"}, nil
	}
	if strings.ContainsAny(trimmed, ";|&$`<>()\n\r") {
		return nil, fmt.Errorf("허용되지 않는 문자가 포함되어 있습니다: %q", trimmed)
	}
	tokens := strings.Fields(trimmed)
	if len(tokens) == 0 {
		return []string{"--purge", "--yes"}, nil
	}
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if !allowedPurgeFlagRe.MatchString(tok) {
			return nil, fmt.Errorf("허용되지 않는 플래그 토큰입니다: %q (Long Option '--*'만 허용)", tok)
		}
		out = append(out, tok)
	}
	return out, nil
}

func (e *Engine) hasOtherScopeInstall(cmdName, scope string) (bool, string) {
	otherScope := "global"
	if scope == "global" {
		otherScope = "local"
	}
	for _, rec := range e.store.ListInstalled(otherScope) {
		if rec.RecType == "tool" && rec.Name == cmdName {
			return true, otherScope
		}
	}
	return false, otherScope
}

// purgeOutputCapture forwards tool stdout/stderr while collecting PURGE_REMAINING_PATH=... hints.
type purgeOutputCapture struct {
	dst       io.Writer
	mu        sync.Mutex
	buf       bytes.Buffer
	remaining []string
	seen      map[string]struct{}
}

func newPurgeOutputCapture(dst io.Writer) *purgeOutputCapture {
	return &purgeOutputCapture{
		dst:  dst,
		seen: make(map[string]struct{}),
	}
}

func (c *purgeOutputCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dst != nil {
		if _, wErr := c.dst.Write(p); wErr != nil {
			return 0, wErr
		}
	}
	n, err := c.buf.Write(p)
	for {
		data := c.buf.Bytes()
		idx := bytes.IndexByte(data, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimSpace(string(data[:idx]))
		c.buf.Next(idx + 1)
		c.captureLineLocked(line)
	}
	return n, err
}

func (c *purgeOutputCapture) Flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.buf.Len() > 0 {
		line := strings.TrimSpace(c.buf.String())
		c.buf.Reset()
		c.captureLineLocked(line)
	}
}

func (c *purgeOutputCapture) captureLineLocked(line string) {
	if !strings.HasPrefix(line, purgeRemainingPrefix) {
		return
	}
	p := strings.TrimSpace(strings.TrimPrefix(line, purgeRemainingPrefix))
	if p == "" {
		return
	}
	if _, exists := c.seen[p]; !exists {
		c.seen[p] = struct{}{}
		c.remaining = append(c.remaining, p)
	}
}

func (c *purgeOutputCapture) remainingPaths() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, len(c.remaining))
	copy(out, c.remaining)
	return out
}

func (e *Engine) runToolPurge(ctx context.Context, fields map[string]string, cmdName, scope, binPath string, dryRun bool) {
	if !strings.EqualFold(strings.TrimSpace(fields["PURGE_SUPPORTED"]), "true") {
		return
	}
	purgeSummary := strings.TrimSpace(fields["PURGE_SUMMARY"])
	purgeArgs, argErr := sanitizePurgeArgs(fields["PURGE_ARGS"])

	if hasOther, otherScope := e.hasOtherScopeInstall(cmdName, scope); hasOther {
		msg := fmt.Sprintf("'%s' 도구가 다른 스코프('%s')에도 설치되어 있어 공용 데이터 보호를 위해 --purge를 건너뜁니다.", cmdName, otherScope)
		e.printf(" - [⚠️] %s\n", msg)
		if e.notices != nil {
			e.notices.Add(" - [purge] [⚠️] "+msg, true)
		}
		return
	}

	if argErr != nil {
		e.reportPurgeFailure(cmdName, purgeSummary, nil, fmt.Sprintf("유효하지 않은 PURGE_ARGS (%v)", argErr))
		return
	}

	if dryRun {
		e.printf(" - [DRY-RUN] 데이터 정리 전처리 실행 예정: %s %s\n", binPath, strings.Join(purgeArgs, " "))
		if purgeSummary != "" {
			e.printf(" - [DRY-RUN] 정리 대상 데이터 경로: %s\n", purgeSummary)
		}
		return
	}

	if binPath == "" {
		e.reportPurgeFailure(cmdName, purgeSummary, nil, "실행 파일 경로(BIN_PATH)가 비어 있습니다")
		return
	}
	if _, statErr := os.Stat(binPath); statErr != nil {
		e.reportPurgeFailure(cmdName, purgeSummary, nil, fmt.Sprintf("실행 파일을 찾을 수 없습니다 (%s)", binPath))
		return
	}

	e.printf(" - [🧹] '%s' 자체 생성 데이터 정리(--purge) 전처리 실행 중: %s %s\n", cmdName, binPath, strings.Join(purgeArgs, " "))

	purgeCtx, cancel := context.WithTimeout(ctx, defaultPurgeTimeout)
	defer cancel()

	// Security & scope invariant: execute binPath directly without sh -c and NEVER elevate with sudo.
	cmd := exec.CommandContext(purgeCtx, binPath, purgeArgs...)
	cmd.Stdin = strings.NewReader("")
	capture := newPurgeOutputCapture(e.Stdout)
	errCapture := newPurgeOutputCapture(e.Stderr)
	cmd.Stdout = capture
	cmd.Stderr = errCapture
	cmd.Env = append(os.Environ(),
		"SCIECTL_CALLER=sciectl",
		"SCIECTL_NONINTERACTIVE=1",
		"SCIECTL_TARGET_SCOPE="+scope,
		"SCIECTL_TOOL_ID="+fields["TOOL_ID"],
		"SCIECTL_CMD_NAME="+cmdName,
		"SCIECTL_BIN_PATH="+binPath,
	)

	runErr := cmd.Run()
	capture.Flush()
	errCapture.Flush()

	if runErr != nil {
		reason := runErr.Error()
		if errors.Is(purgeCtx.Err(), context.DeadlineExceeded) {
			reason = fmt.Sprintf("실행 시간 초과 (%s)", defaultPurgeTimeout)
		}
		rem := mergeUniqueStrings(capture.remainingPaths(), errCapture.remainingPaths())
		e.reportPurgeFailure(cmdName, purgeSummary, rem, reason)
		return
	}
	e.printf(" - [🧹] '%s' 자체 생성 데이터 정리(--purge) 완료\n", cmdName)
}

func (e *Engine) reportPurgeFailure(cmdName, purgeSummary string, reportedPaths []string, reason string) {
	e.eprintf(" - [⚠️] '%s' 데이터 정리(--purge) 실패: %s\n", cmdName, reason)
	allPaths := make([]string, 0, len(reportedPaths)+1)
	allPaths = append(allPaths, reportedPaths...)
	if purgeSummary != "" {
		found := false
		for _, p := range allPaths {
			if p == purgeSummary {
				found = true
				break
			}
		}
		if !found {
			allPaths = append(allPaths, purgeSummary)
		}
	}
	if len(allPaths) > 0 {
		joined := strings.Join(allPaths, ", ")
		e.eprintf(" - [⚠️] 수동으로 제거해야 할 잔여 데이터 경로: %s\n", joined)
		if e.notices != nil {
			e.notices.Add(fmt.Sprintf(" - [purge] [⚠️] '%s' 데이터 정리 실패 (%s) — 수동 삭제 필요 경로: %s", cmdName, reason, joined), true)
		}
		return
	}
	if e.notices != nil {
		e.notices.Add(fmt.Sprintf(" - [purge] [⚠️] '%s' 데이터 정리 실패 (%s) — 도구 자체 생성 데이터를 수동으로 확인하세요.", cmdName, reason), true)
	}
}

func mergeUniqueStrings(groups ...[]string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0)
	for _, grp := range groups {
		for _, item := range grp {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; !ok {
				seen[trimmed] = struct{}{}
				out = append(out, trimmed)
			}
		}
	}
	return out
}
