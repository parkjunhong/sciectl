package tx

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/parkjunhong/sciectl/src/internal/catalog"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/hook"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/release"
	"github.com/parkjunhong/sciectl/src/internal/syspkg"
)

// AllSteps enumerates the 8 transaction stages in strict execution order.
var AllSteps = []string{
	"sudoers",
	"remove-packages",
	"install-packages",
	"default-opts",
	"installers",
	"tools",
	"commands",
	"ssh-key",
}

// PipelineOptions controls a single install transaction execution.
type PipelineOptions struct {
	TargetScope        string // "local" | "global"
	TargetUser         string
	OnlySteps          []string
	SkipSteps          []string
	IncludeDefaultOpts bool
	ForceOverwrite     bool
	AutoYes            bool
	DryRun             bool
}

// Engine orchestrates all sciectl installation, update, removal, and legacy sync workflows.
type Engine struct {
	cfg     *config.RuntimeConfig
	src     *registry.Source
	store   *manifest.Store
	rel     *release.Client
	notices *NoticeCollector

	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	mu             sync.Mutex
	pkgMgr         *syspkg.ManagerConfig
	executedFlags  map[string]bool
	verifiedDeps   map[string]bool
	manifestSynced bool

	// Optional overrides used by unit tests to simulate sudo secure_path and target bin dirs.
	securePathResolver func(ctx context.Context) (string, bool)
	securePathLinkDir  string
	globalBinDir       string
}

// NewEngine creates a transaction Engine wired to the core domain components.
func NewEngine(cfg *config.RuntimeConfig, src *registry.Source, store *manifest.Store, rel *release.Client, notices *NoticeCollector) *Engine {
	return &Engine{
		cfg:           cfg,
		src:           src,
		store:         store,
		rel:           rel,
		notices:       notices,
		Stdin:         os.Stdin,
		Stdout:        os.Stdout,
		Stderr:        os.Stderr,
		executedFlags: make(map[string]bool),
		verifiedDeps:  make(map[string]bool),
	}
}

// Config returns the engine's RuntimeConfig.
func (e *Engine) Config() *config.RuntimeConfig { return e.cfg }

// Source returns the engine's registry Source.
func (e *Engine) Source() *registry.Source { return e.src }

// Store returns the engine's manifest Store.
func (e *Engine) Store() *manifest.Store { return e.store }

// ReleaseClient returns the engine's release Client.
func (e *Engine) ReleaseClient() *release.Client { return e.rel }

// Notices returns the engine's NoticeCollector.
func (e *Engine) Notices() *NoticeCollector { return e.notices }

func (e *Engine) printf(format string, args ...any) {
	if e.Stdout == nil {
		return
	}
	if _, err := fmt.Fprintf(e.Stdout, format, args...); err != nil {
		return
	}
}

func (e *Engine) eprintf(format string, args ...any) {
	if e.Stderr == nil {
		return
	}
	if _, err := fmt.Fprintf(e.Stderr, format, args...); err != nil {
		return
	}
}

// NormalizeStepName maps user-provided step aliases to canonical step names.
func NormalizeStepName(step string) string {
	s := strings.ToLower(strings.TrimSpace(step))
	switch s {
	case "sudoers":
		return "sudoers"
	case "remove-packages", "remove-pkg", "remove_packages":
		return "remove-packages"
	case "install-packages", "install-pkg", "install_packages":
		return "install-packages"
	case "default-opts", "default_opts", "defaults":
		return "default-opts"
	case "installers", "installer":
		return "installers"
	case "tools", "tool":
		return "tools"
	case "commands", "command":
		return "commands"
	case "ssh-key", "ssh-keys", "ssh_key", "keys":
		return "ssh-key"
	default:
		return ""
	}
}

// BuildStepSet computes the active step set from --only, --skip, and default-opts flags.
func BuildStepSet(only, skip []string, includeDefaultOpts bool) (map[string]bool, error) {
	enabled := make(map[string]bool, len(AllSteps))
	if len(only) > 0 {
		for _, raw := range only {
			norm := NormalizeStepName(raw)
			if norm == "" {
				return nil, fmt.Errorf("알 수 없는 단계 이름입니다: '%s' (허용값: %s)", raw, strings.Join(AllSteps, ","))
			}
			enabled[norm] = true
		}
	} else {
		for _, s := range AllSteps {
			enabled[s] = true
		}
		if !includeDefaultOpts {
			enabled["default-opts"] = false
		}
	}
	for _, raw := range skip {
		norm := NormalizeStepName(raw)
		if norm == "" {
			return nil, fmt.Errorf("알 수 없는 단계 이름입니다: '%s' (허용값: %s)", raw, strings.Join(AllSteps, ","))
		}
		enabled[norm] = false
	}
	return enabled, nil
}

// DefaultUser returns the current OS user name.
func DefaultUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	if envU := strings.TrimSpace(os.Getenv("USER")); envU != "" {
		return envU
	}
	return "root"
}

// PrintTransactionSummary prints the dnf/apt-style merged transaction execution plan.
func (e *Engine) PrintTransactionSummary(plan *catalog.TransactionPlan, opts PipelineOptions, steps map[string]bool) {
	sep := strings.Repeat("=", 80)
	e.printf("\n%s\n", sep)
	e.printf("📦 Transaction Summary (실행 계획 요약)\n")
	e.printf("%s\n", sep)
	catStr := "없음 (개별 컴포넌트 지정)"
	if len(plan.Catalogs) > 0 {
		catStr = strings.Join(plan.Catalogs, " -> ")
	}
	scopePath := "~/.local/bin"
	if opts.TargetScope == "global" {
		scopePath = "/usr/local/bin"
	}
	e.printf(" - 적용 카탈로그 : %s\n", catStr)
	e.printf(" - 소스 모드     : %s\n", e.cfg.SourceMode)
	e.printf(" - 도구 설치경로 : %s (%s)\n", opts.TargetScope, scopePath)
	if opts.TargetUser != "" {
		e.printf(" - 대상 사용자   : %s\n", opts.TargetUser)
	}

	activeNames := make([]string, 0, len(AllSteps))
	for _, s := range AllSteps {
		if steps[s] {
			activeNames = append(activeNames, s)
		}
	}
	e.printf(" - 활성 단계     : %s\n", strings.Join(activeNames, ", "))
	e.printf("%s\n", strings.Repeat("-", 80))

	printBucket := func(label string, active bool, items []string) {
		if !active {
			e.printf(" - %-22s : (단계 생략)\n", label)
			return
		}
		if len(items) == 0 {
			e.printf(" - %-22s : 없음\n", label)
			return
		}
		e.printf(" - %-22s : (%d개) %s\n", label, len(items), strings.Join(items, ", "))
	}

	printBucket("1. Sudoers NOPASSWD", steps["sudoers"], plan.SudoersCmds)
	printBucket("2. OS 패키지 삭제", steps["remove-packages"], plan.RemovePkgs)
	printBucket("3. OS 패키지 설치", steps["install-packages"], plan.InstallPkgs)
	if steps["default-opts"] {
		e.printf(" - %-22s : 적용 (~/.local/bin PATH, git 프롬프트, vimrc)\n", "4. 기본 환경 3종")
	} else {
		e.printf(" - %-22s : 생략\n", "4. 기본 환경 3종")
	}
	printBucket("5. 인스톨러", steps["installers"], plan.Installers)
	printBucket("6. CLI 도구", steps["tools"], plan.Tools)
	printBucket("7. 사후 명령어", steps["commands"], plan.Commands)
	printBucket("8. SSH 공개키", steps["ssh-key"], plan.SSHKeys)
	e.printf("%s\n", sep)
}

// ExecutePipeline runs the 8-stage transaction pipeline in strict dependency order.
func (e *Engine) ExecutePipeline(ctx context.Context, plan *catalog.TransactionPlan, opts PipelineOptions) error {
	if opts.TargetScope == "" {
		opts.TargetScope = "local"
	}
	if opts.TargetUser == "" {
		opts.TargetUser = DefaultUser()
	}
	steps, err := BuildStepSet(opts.OnlySteps, opts.SkipSteps, opts.IncludeDefaultOpts)
	if err != nil {
		return err
	}

	e.PrintTransactionSummary(plan, opts, steps)
	if opts.DryRun {
		e.printf("ℹ️  [DRY-RUN] 실제 변경 없이 실행 계획만 출력했습니다.\n")
		return nil
	}

	if !opts.AutoYes {
		if !e.PromptYesNo("위 트랜잭션 계획을 실행하시겠습니까? (y/N): ") {
			e.printf(" - 작업을 취소했습니다.\n")
			return nil
		}
	}

	if steps["sudoers"] {
		if err := e.setupSudoers(ctx, plan, opts.TargetUser); err != nil {
			e.eprintf(" - [❌] sudoers 설정 오류: %v\n", err)
		}
	}
	if steps["remove-packages"] {
		e.removePackages(ctx, plan)
	}
	if steps["install-packages"] {
		e.installPackages(ctx, plan)
	}
	if steps["default-opts"] {
		e.setupDefaultOpts(ctx)
	}
	if steps["installers"] {
		e.setupInstallers(ctx, plan)
	}
	if steps["tools"] {
		e.setupTools(ctx, plan, opts.TargetScope, opts.ForceOverwrite, opts.AutoYes)
	}
	if steps["commands"] {
		e.setupCommands(ctx, plan)
	}
	if steps["ssh-key"] {
		e.setupSSHKeys(ctx, plan)
	}

	e.printf("\n✅ 모든 트랜잭션 작업이 완료되었습니다.\n")
	return nil
}

// PromptYesNo reads a y/N confirmation from Stdin.
func (e *Engine) PromptYesNo(prompt string) bool {
	if e.Stdin == nil {
		return false
	}
	e.printf("%s", prompt)
	reader := bufio.NewReader(e.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false
	}
	return strings.ToLower(strings.TrimSpace(line)) == "y"
}

func (e *Engine) detectPkgManager() (*syspkg.ManagerConfig, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pkgMgr != nil {
		return e.pkgMgr, nil
	}
	pm, err := syspkg.DetectManager(e.cfg.TargetOS)
	if err != nil {
		return nil, err
	}
	e.pkgMgr = pm
	return pm, nil
}

func sudoAwareBaseCmd(ctx context.Context, baseCmd []string) []string {
	if !manifest.IsNonInteractiveSudo(ctx) || len(baseCmd) == 0 || baseCmd[0] != "sudo" {
		return baseCmd
	}
	if len(baseCmd) > 1 && baseCmd[1] == "-n" {
		return baseCmd
	}
	out := make([]string, 0, len(baseCmd)+1)
	out = append(out, "sudo", "-n")
	out = append(out, baseCmd[1:]...)
	return out
}

func (e *Engine) tryPkgUpdate(ctx context.Context, pm *syspkg.ManagerConfig) bool {
	if e.executedFlags["_try_pkg_update"] {
		return true
	}
	e.printf("\n############### _try_pkg_update ###############\n")
	e.printf("[✨] 패키지 인덱스 업데이트 중 (%s)...\n", pm.Name)
	if err := syspkg.RunStream(ctx, sudoAwareBaseCmd(ctx, pm.UpdateCmd), nil, e.Stdin, e.Stdout, e.Stderr); err != nil {
		e.printf("⚠️  패키지 인덱스 업데이트에 실패했습니다: %v\n", err)
		return false
	}
	e.executedFlags["_try_pkg_update"] = true
	return true
}

func (e *Engine) removePackages(ctx context.Context, plan *catalog.TransactionPlan) {
	if len(plan.RemovePkgs) == 0 || e.executedFlags["remove_packages"] {
		return
	}
	pm, err := e.detectPkgManager()
	if err != nil {
		e.eprintf("[❌] %v\n", err)
		return
	}
	e.printf("\n############### remove_packages ###############\n")
	targets := make([]string, 0, len(plan.RemovePkgs))
	for _, pkg := range plan.RemovePkgs {
		if syspkg.IsInstalled(ctx, pm, pkg) {
			targets = append(targets, pkg)
		} else {
			e.printf(" - '%s' 패키지가 시스템에 존재하지 않아 제거를 건너뜁니다.\n", pkg)
		}
	}
	if len(targets) > 0 {
		removeCmd := sudoAwareBaseCmd(ctx, pm.RemoveCmd)
		e.printf("[✨] 불필요 패키지 제거 중: %s\n", strings.Join(targets, " "))
		if runErr := syspkg.RunStream(ctx, removeCmd, targets, e.Stdin, e.Stdout, e.Stderr); runErr != nil {
			for _, pkg := range targets {
				if singleErr := syspkg.RunStream(ctx, removeCmd, []string{pkg}, e.Stdin, e.Stdout, e.Stderr); singleErr != nil {
					e.notices.Add(fmt.Sprintf(" - [remove_packages] [ERROR] '%s' 패키지 제거 실패", pkg), true)
				}
			}
		} else {
			e.printf(" - 패키지 제거 완료: %s\n", strings.Join(targets, " "))
		}
	}
	e.executedFlags["remove_packages"] = true
}

func (e *Engine) installPackages(ctx context.Context, plan *catalog.TransactionPlan) {
	if len(plan.InstallPkgs) == 0 || e.executedFlags["install_packages"] {
		return
	}
	pm, err := e.detectPkgManager()
	if err != nil {
		e.eprintf("[❌] %v\n", err)
		return
	}
	e.printf("\n############### install_packages ###############\n")
	missing := make([]string, 0, len(plan.InstallPkgs))
	for _, pkg := range plan.InstallPkgs {
		if syspkg.IsUnsupportedOnOS(pm.Name, pkg) {
			e.printf(" - '%s' 패키지는 macOS 환경에서 지원하지 않아 설치를 건너뜁니다.\n", pkg)
			continue
		}
		if syspkg.IsInstalled(ctx, pm, pkg) {
			e.printf(" - '%s' 패키지가 이미 설치되어 있습니다.\n", pkg)
		} else {
			missing = append(missing, pkg)
		}
	}
	if len(missing) > 0 {
		e.tryPkgUpdate(ctx, pm)
		installCmd := sudoAwareBaseCmd(ctx, pm.InstallCmd)
		e.printf("[✨] 미설치 패키지 일괄 설치 중 (%d개): %s\n", len(missing), strings.Join(missing, " "))
		if runErr := syspkg.RunStream(ctx, installCmd, missing, e.Stdin, e.Stdout, e.Stderr); runErr == nil {
			e.printf(" - 패키지 일괄 설치가 완료되었습니다: %s\n", strings.Join(missing, " "))
		} else {
			e.printf(" - 일괄 설치 중 일부 오류가 발생하여 개별 설치로 재시도합니다...\n")
			for _, pkg := range missing {
				if !syspkg.IsInstalled(ctx, pm, pkg) {
					if singleErr := syspkg.RunStream(ctx, installCmd, []string{pkg}, e.Stdin, e.Stdout, e.Stderr); singleErr == nil {
						e.printf(" - '%s' 설치 완료\n", pkg)
					} else {
						e.eprintf(" - [ERROR] '%s' 패키지 설치 실패\n", pkg)
						e.notices.Add(fmt.Sprintf(" - [install_packages] [ERROR] '%s' 패키지 설치 실패 (수동 확인 필요)", pkg), true)
					}
				}
			}
		}
	}
	e.executedFlags["install_packages"] = true
}

func (e *Engine) setupSudoers(ctx context.Context, plan *catalog.TransactionPlan, targetUser string) error {
	if len(plan.SudoersCmds) == 0 || e.executedFlags["setup_sudoers"] {
		return nil
	}
	if e.cfg.TargetOS == "darwin" {
		e.printf("\n############### setup_sudoers (%s) ###############\n", targetUser)
		e.printf(" - [💡] macOS 환경에서는 sudoers NOPASSWD 자동 등록을 건너뜁니다.\n")
		e.executedFlags["setup_sudoers"] = true
		return nil
	}
	pm, err := e.detectPkgManager()
	if err != nil {
		return err
	}
	e.printf("\n############### setup_sudoers (%s) ###############\n", targetUser)
	e.printf("[✨] 사용자 '%s' sudoers 설정 병합 중...\n", targetUser)

	sudoersFile := fmt.Sprintf("/etc/sudoers.d/user-%s", targetUser)
	cmdSet := make(map[string]struct{})
	switch pm.Name {
	case "apt":
		cmdSet["/usr/bin/apt"] = struct{}{}
		cmdSet["/usr/bin/apt-get"] = struct{}{}
	case "dnf":
		cmdSet["/usr/bin/dnf"] = struct{}{}
	case "pacman":
		cmdSet["/usr/bin/pacman"] = struct{}{}
	}

	if manifest.SudoCommandContext(ctx, "test", "-f", sudoersFile).Run() == nil {
		if out, grepErr := manifest.SudoCommandContext(ctx, "grep", "NOPASSWD:", sudoersFile).Output(); grepErr == nil {
			for _, ln := range strings.Split(string(out), "\n") {
				if idx := strings.Index(ln, "NOPASSWD:"); idx >= 0 {
					for _, c := range strings.Split(ln[idx+len("NOPASSWD:"):], ",") {
						if s := strings.TrimSpace(c); s != "" {
							cmdSet[s] = struct{}{}
						}
					}
				}
			}
		}
	}
	for _, nc := range plan.SudoersCmds {
		if s := strings.TrimSpace(nc); s != "" {
			cmdSet[s] = struct{}{}
		}
	}

	sortedCmds := make([]string, 0, len(cmdSet))
	for c := range cmdSet {
		sortedCmds = append(sortedCmds, c)
	}
	sort.Strings(sortedCmds)

	lines := []string{fmt.Sprintf("%s ALL=(ALL) ALL", targetUser)}
	if len(sortedCmds) > 0 {
		lines = append(lines, fmt.Sprintf("%s ALL=(ALL) NOPASSWD: %s", targetUser, strings.Join(sortedCmds, ", ")))
	}
	content := strings.Join(lines, "\n") + "\n"

	tmpFile, err := os.CreateTemp(os.TempDir(), "sudoers.*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.WriteString(content); err != nil {
		closeErr := tmpFile.Close()
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("write sudoers temp: %w (close=%v, rm=%v)", err, closeErr, rmErr)
	}
	if err := tmpFile.Close(); err != nil {
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("close sudoers temp: %w (rm=%v)", err, rmErr)
	}
	defer func() {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return
		}
	}()

	if visudoErr := manifest.SudoCommandContext(ctx, "visudo", "-c", "-f", tmpPath).Run(); visudoErr != nil {
		e.eprintf(" - [❌] 'sudoers' 문법 검증(visudo)에 실패하여 설정을 취소합니다.\n")
		e.notices.Add(" - [setup_sudoers] [❌] 'sudoers' 문법 검증 실패로 설정 취소", true)
		return visudoErr
	}

	teeCmd := manifest.SudoCommandContext(ctx, "tee", sudoersFile)
	teeCmd.Stdin = strings.NewReader(content)
	teeCmd.Stdout = io.Discard
	teeCmd.Stderr = e.Stderr
	if err := teeCmd.Run(); err != nil {
		return err
	}
	if err := manifest.SudoCommandContext(ctx, "chmod", "440", sudoersFile).Run(); err != nil {
		return err
	}
	e.printf(" - [🛠️] '%s' sudoers 설정이 안전하게 병합 및 적용되었습니다. (%s)\n", targetUser, sudoersFile)
	e.executedFlags["setup_sudoers"] = true
	return nil
}

// EnsureLocalBinInShellEnv ensures ~/.local/bin is added to PATH in the user's shell rc file.
func (e *Engine) EnsureLocalBinInShellEnv(binDir string, dryRun bool) (bool, error) {
	shellEnvFile := e.cfg.BashEnvFile
	content := ""
	if data, err := os.ReadFile(shellEnvFile); err == nil {
		content = string(data)
	}
	pat1 := regexp.MustCompile(`PATH=.*` + regexp.QuoteMeta(binDir))
	pat2 := regexp.MustCompile(`PATH=.*\$HOME/\.local/bin`)
	if pat1.MatchString(content) || pat2.MatchString(content) {
		return false, nil
	}
	if dryRun {
		e.printf(" - [DRY-RUN] %s 파일에 PATH 설정('%s') 추가 예정\n", shellEnvFile, binDir)
		return true, nil
	}
	if err := os.MkdirAll(filepath.Dir(shellEnvFile), 0o755); err != nil {
		return false, err
	}
	f, err := os.OpenFile(shellEnvFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return false, err
	}
	_, writeErr := f.WriteString(fmt.Sprintf("export PATH=\"$PATH:%s\"\n", binDir))
	closeErr := f.Close()
	if writeErr != nil {
		return false, writeErr
	}
	if closeErr != nil {
		return false, closeErr
	}
	if setErr := os.Setenv("PATH", os.Getenv("PATH")+":"+binDir); setErr != nil {
		return true, setErr
	}
	e.printf(" - %s 파일에 PATH 설정('%s')을 추가했습니다.\n", shellEnvFile, binDir)
	e.notices.Add(fmt.Sprintf("### %s -> $PATH 추가 작업 ###", binDir), false)
	e.notices.Add(fmt.Sprintf(" - 현재 터미널에 즉시 반영하려면 다음 명령을 실행하세요: source %s", shellEnvFile), false)
	return true, nil
}

func (e *Engine) setupDefaultOpts(ctx context.Context) {
	// 1) ~/.local/bin & PATH & ~/share/man symlink
	if !e.executedFlags["_setup_home_bin"] {
		e.printf("\n############### _setup_home_bin ###############\n")
		binDir := e.cfg.LocalBinDir()
		e.printf("[✨] %s 디렉토리 설정 중...\n", binDir)
		if info, err := os.Stat(binDir); err != nil || !info.IsDir() {
			if mkErr := os.MkdirAll(binDir, 0o755); mkErr != nil {
				e.eprintf(" - ~/.local/bin 디렉토리 생성 실패: %v\n", mkErr)
			} else {
				e.printf(" - ~/.local/bin 디렉토리를 생성했습니다.\n")
			}
		}
		added, envErr := e.EnsureLocalBinInShellEnv(binDir, false)
		if envErr != nil {
			e.eprintf(" - PATH 설정 실패: %v\n", envErr)
		} else if !added {
			e.printf(" - %s 파일에 이미 PATH 설정이 존재합니다.\n", e.cfg.BashEnvFile)
		}

		localManDir := e.cfg.LocalManDir()
		userShareMan := filepath.Join(e.cfg.HomeDir, "share", "man")
		if info, err := os.Stat(localManDir); err == nil && info.IsDir() {
			if _, lerr := os.Lstat(userShareMan); errors.Is(lerr, os.ErrNotExist) {
				if mkErr := os.MkdirAll(filepath.Dir(userShareMan), 0o755); mkErr == nil {
					if symErr := os.Symlink(localManDir, userShareMan); symErr != nil {
						e.eprintf(" - man 심볼릭 링크 생성 경고: %v\n", symErr)
					}
				}
			}
		}
		e.executedFlags["_setup_home_bin"] = true
	}

	// 2) git branch prompt
	if !e.executedFlags["_setup_git_prompt"] {
		e.printf("\n############### _setup_git_prompt ###############\n")
		e.printf("[✨] git branch 프롬프트 설정 중...\n")
		content := ""
		if data, err := os.ReadFile(e.cfg.BashEnvFile); err == nil {
			content = string(data)
		}
		if !strings.Contains(content, "parse_git_branch()") {
			snippet := "\nparse_git_branch() {\n  git branch 2> /dev/null | sed -e '/^[^*]/d' -e 's/* \\(.*\\)/(\\1) /'\n}\n\nPS1='[directory] \\[\\033[01;31m\\]$(parse_git_branch)\\[\\033[00m\\]\\[\\033[01;34m\\]\\w\\[\\033[00m\\]\\n[\\t ] \\[\\033[01;32m\\]\\u@\\h\\[\\033[00m\\]:$ '\n"
			f, err := os.OpenFile(e.cfg.BashEnvFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err == nil {
				_, wErr := f.WriteString(snippet)
				cErr := f.Close()
				if wErr == nil && cErr == nil {
					e.printf(" - %s 에 git 프롬프트 설정을 추가했습니다.\n", e.cfg.BashEnvFile)
				}
			}
		} else {
			e.printf(" - %s 파일에 이미 git 프롬프트 설정이 존재합니다.\n", e.cfg.BashEnvFile)
		}
		e.executedFlags["_setup_git_prompt"] = true
	}

	// 3) vimrc options
	if !e.executedFlags["_install_vim_options"] {
		e.printf("\n############### _install_vim_options ###############\n")
		e.printf("[✨] vim 환경 설정 중...\n")
		vimrcFile := "/etc/vim/vimrc"
		isUserVimrc := false
		if e.cfg.TargetOS == "darwin" {
			vimrcFile = filepath.Join(e.cfg.HomeDir, ".vimrc")
			isUserVimrc = true
		} else if _, err := os.Stat(vimrcFile); err != nil {
			if _, err2 := os.Stat("/etc/vimrc"); err2 == nil {
				vimrcFile = "/etc/vimrc"
			}
		}
		vimSnippet := "\n\" Custom Settings by setup-env (sciectl)\nset showcmd   \" Show (partial) command in status line.\nset ts=2\nset shiftwidth=2\nset paste\nset hlsearch\nset nu\nset expandtab\n"
		if isUserVimrc {
			existing := ""
			if data, err := os.ReadFile(vimrcFile); err == nil {
				existing = string(data)
			}
			if !strings.Contains(existing, `" Custom Settings by setup-env`) {
				f, err := os.OpenFile(vimrcFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
				if err == nil {
					_, wErr := f.WriteString(vimSnippet)
					cErr := f.Close()
					if wErr == nil && cErr == nil {
						e.printf(" - [💡] %s 파일에 커스텀 설정을 추가했습니다.\n", vimrcFile)
					}
				}
			} else {
				e.printf(" - %s 파일에 이미 커스텀 설정이 존재합니다.\n", vimrcFile)
			}
		} else if data, err := os.ReadFile(vimrcFile); err == nil {
			if !strings.Contains(string(data), `" Custom Settings by setup-env`) {
				cmd := manifest.SudoCommandContext(ctx, "tee", "-a", vimrcFile)
				cmd.Stdin = strings.NewReader(vimSnippet)
				cmd.Stdout = io.Discard
				cmd.Stderr = e.Stderr
				if cmd.Run() == nil {
					e.printf(" - [💡] %s 파일에 커스텀 설정을 추가했습니다.\n", vimrcFile)
				}
			} else {
				e.printf(" - %s 파일에 이미 커스텀 설정이 존재합니다.\n", vimrcFile)
			}
		} else {
			e.printf(" - [⚠️] vimrc 파일을 찾지 못해 vim 커스텀 설정을 건너뜁니다.\n")
		}
		e.executedFlags["_install_vim_options"] = true
	}
}

func (e *Engine) executeExternalScript(ctx context.Context, scriptRef string) {
	sum := md5.Sum([]byte(scriptRef))
	jobFlag := "_execute_script-" + hex.EncodeToString(sum[:])
	if e.executedFlags[jobFlag] {
		return
	}
	targetCmd := path.Base(scriptRef)
	e.printf("\n############### _execute_script - %s ###############\n", targetCmd)
	e.printf("[✨] '%s' 실행 준비 중... (%s)\n", targetCmd, scriptRef)

	err := hook.ExecuteScript(ctx, e.src, scriptRef, hook.ExecOptions{
		BashEnvFile: e.cfg.BashEnvFile,
		NoticeFile:  e.notices.FilePath(),
		Stdin:       e.Stdin,
		Stdout:      e.Stdout,
		Stderr:      e.Stderr,
	})
	if err != nil {
		e.eprintf(" - [❌] %v\n", err)
		e.notices.Add(fmt.Sprintf(" - [_execute_script] [❌] '%s' 실행 실패: %v", targetCmd, err), true)
		return
	}
	e.printf(" - [🛠️] '%s' 실행이 완료되었습니다.\n", targetCmd)
	e.executedFlags[jobFlag] = true
}

func (e *Engine) setupInstallers(ctx context.Context, plan *catalog.TransactionPlan) {
	if len(plan.Installers) == 0 || e.executedFlags["setup_installers"] {
		return
	}
	for _, instID := range plan.Installers {
		if strings.TrimSpace(instID) != "" {
			e.executeExternalScript(ctx, e.src.ResolveInstallerPath(instID))
		}
	}
	e.executedFlags["setup_installers"] = true
}

func (e *Engine) setupCommands(ctx context.Context, plan *catalog.TransactionPlan) {
	if len(plan.Commands) == 0 || e.executedFlags["setup_commands"] {
		return
	}
	for _, cmdID := range plan.Commands {
		if strings.TrimSpace(cmdID) != "" {
			e.executeExternalScript(ctx, e.src.ResolveCommandPath(cmdID))
		}
	}
	e.executedFlags["setup_commands"] = true
}

func (e *Engine) setupSSHKeys(ctx context.Context, plan *catalog.TransactionPlan) {
	if len(plan.SSHKeys) == 0 || e.executedFlags["setup_ssh_key"] {
		return
	}
	e.printf("\n############### setup_ssh_key ###############\n")
	e.printf("[✨] SSH RSA 공개키 등록 중...\n")

	sshDir := filepath.Join(e.cfg.HomeDir, ".ssh")
	authFile := filepath.Join(sshDir, "authorized_keys")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		e.eprintf(" - [❌] ~/.ssh 디렉토리 생성 실패: %v\n", err)
		return
	}
	if err := os.Chmod(sshDir, 0o700); err != nil {
		e.eprintf(" - [⚠️] ~/.ssh 권한 설정 경고: %v\n", err)
	}
	authBytes, readErr := os.ReadFile(authFile)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		e.eprintf(" - [❌] authorized_keys 읽기 실패: %v\n", readErr)
		return
	}
	authText := string(authBytes)

	for _, keyID := range plan.SSHKeys {
		pubKey, err := e.src.ResolveSSHKeyContent(ctx, keyID)
		if err != nil || pubKey == "" {
			e.eprintf(" - [❌] SSH 공개키('%s')를 불러올 수 없어 생략합니다.\n", keyID)
			e.notices.Add(fmt.Sprintf(" - [setup_ssh_key] [❌] SSH 공개키('%s') 로드 실패", keyID), true)
			continue
		}
		fields := strings.Fields(pubKey)
		if len(fields) < 2 {
			continue
		}
		keyBody := fields[1]
		keyComment := ""
		if len(fields) >= 3 {
			keyComment = strings.Join(fields[2:], " ")
		}

		cleanID := strings.TrimSuffix(keyID, ".pub")
		if strings.Contains(authText, keyBody) {
			e.printf(" - '%s' SSH 공개키가 이미 등록되어 있습니다.\n", cleanID)
		} else {
			f, openErr := os.OpenFile(authFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if openErr != nil {
				e.eprintf(" - [❌] authorized_keys 쓰기 실패: %v\n", openErr)
				continue
			}
			prefix := ""
			if len(authText) > 0 && !strings.HasSuffix(authText, "\n") {
				prefix = "\n"
			}
			_, wErr := f.WriteString(prefix + pubKey + "\n")
			cErr := f.Close()
			if wErr != nil || cErr != nil {
				e.eprintf(" - [❌] '%s' SSH 공개키 저장 실패\n", cleanID)
				continue
			}
			if chmodErr := os.Chmod(authFile, 0o600); chmodErr != nil {
				e.eprintf(" - [⚠️] authorized_keys 권한 설정 경고: %v\n", chmodErr)
			}
			authText += prefix + pubKey + "\n"
			e.printf(" - [🔑] '%s' SSH 공개키를 등록했습니다.\n", cleanID)
		}

		if saveErr := e.store.SaveKey(ctx, manifest.KeyMeta{
			KeyID:      cleanID,
			KeyBody:    keyBody,
			KeyComment: keyComment,
			AuthFile:   authFile,
		}); saveErr != nil {
			e.eprintf(" - [⚠️] 키 매니페스트 저장 실패: %v\n", saveErr)
		}
	}
	e.executedFlags["setup_ssh_key"] = true
}

// SyncLegacyManifests inspects local/global bin dirs and authorized_keys once per session
// to backfill *.meta manifests for legacy installations.
func (e *Engine) SyncLegacyManifests(ctx context.Context) {
	e.mu.Lock()
	if e.manifestSynced {
		e.mu.Unlock()
		return
	}
	e.manifestSynced = true
	e.mu.Unlock()

	idx, err := e.src.DiscoverComponents(ctx)
	if err != nil || idx == nil || idx.FromFallback {
		return
	}
	cmdToTID := make(map[string]string, len(idx.Tools))
	for _, tid := range idx.Tools {
		cmdToTID[path.Base(tid)] = tid
	}

	for _, scope := range []string{"local", "global"} {
		binDirs := []string{e.cfg.LocalBinDir(), filepath.Join(e.cfg.HomeDir, "bin")}
		if scope == "global" {
			binDirs = []string{"/usr/local/bin"}
		}
		metaDir := e.store.ToolsDir(scope)
		for _, binDir := range binDirs {
			entries, readErr := os.ReadDir(binDir)
			if readErr != nil {
				continue
			}
			for _, ent := range entries {
				if ent.IsDir() {
					continue
				}
				cmdName := ent.Name()
				tid, known := cmdToTID[cmdName]
				if !known {
					continue
				}
				if _, statErr := os.Stat(filepath.Join(metaDir, cmdName+".meta")); statErr == nil {
					continue
				}
				fullPath := filepath.Join(binDir, cmdName)
				f, openErr := os.Open(fullPath)
				if openErr != nil {
					continue
				}
				head := make([]byte, 4096)
				n, readHeadErr := f.Read(head)
				if closeErr := f.Close(); closeErr != nil || (readHeadErr != nil && !errors.Is(readHeadErr, io.EOF) && n == 0) {
					continue
				}
				head = head[:n]
				isBinary := strings.IndexByte(string(head), 0) >= 0
				if !isBinary {
					lines := strings.Split(string(head), "\n")
					if len(lines) > 40 {
						lines = lines[:40]
					}
					if manifest.HasManagedScriptHeader(strings.Join(lines, "\n")) {
						ver := manifest.ExtractScriptVersion(fullPath)
						compPath, manPaths := e.store.DiscoverCompanions(ctx, cmdName, scope)
						if saveErr := e.store.SaveTool(ctx, manifest.ToolMeta{
							ToolID:         tid,
							CmdName:        cmdName,
							TargetScope:    scope,
							SourceType:     "script",
							Version:        ver,
							BinPath:        fullPath,
							CompletionPath: compPath,
							ManPaths:       manPaths,
						}); saveErr != nil {
							continue
						}
						continue
					}
				}
				if relSpec, ok := e.rel.FetchSpec(ctx, tid); ok && relSpec != nil {
					ver := release.ExtractBinaryVersion(ctx, fullPath, relSpec)
					if ver == "" {
						ver = "unknown"
					}
					compPath, manPaths := e.store.DiscoverCompanions(ctx, cmdName, scope)
					if saveErr := e.store.SaveTool(ctx, manifest.ToolMeta{
						ToolID:         tid,
						CmdName:        cmdName,
						TargetScope:    scope,
						SourceType:     "release",
						SourceRepo:     relSpec.Repo,
						Version:        ver,
						BinSHA256:      manifest.SHA256File(fullPath),
						BinPath:        fullPath,
						CompletionPath: compPath,
						ManPaths:       manPaths,
					}); saveErr != nil {
						continue
					}
				}
			}
		}
	}

	authFile := filepath.Join(e.cfg.HomeDir, ".ssh", "authorized_keys")
	authBytes, err := os.ReadFile(authFile)
	if err == nil {
		authText := string(authBytes)
		keysDir := e.store.KeysDir()
		for _, keyID := range e.src.ListKnownKeys(ctx) {
			if _, statErr := os.Stat(filepath.Join(keysDir, keyID+".meta")); statErr == nil {
				continue
			}
			pub, pubErr := e.src.ResolveSSHKeyContent(ctx, keyID)
			if pubErr != nil || pub == "" {
				continue
			}
			parts := strings.Fields(pub)
			if len(parts) < 2 {
				continue
			}
			keyBody := parts[1]
			keyComment := ""
			if len(parts) >= 3 {
				keyComment = strings.Join(parts[2:], " ")
			}
			if strings.Contains(authText, keyBody) {
				if saveErr := e.store.SaveKey(ctx, manifest.KeyMeta{
					KeyID:      keyID,
					KeyBody:    keyBody,
					KeyComment: keyComment,
					AuthFile:   authFile,
				}); saveErr != nil {
					continue
				}
			}
		}
	}
}
