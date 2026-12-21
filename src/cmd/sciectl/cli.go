package main

import (
	"fmt"
	"strings"
)

// ExecMode determines whether sciectl runs in TUI or CLI mode.
type ExecMode int

const (
	ModeCLI ExecMode = iota
	ModeTUI
)

// Invocation represents the parsed, validated CLI command and long-option flags.
type Invocation struct {
	Mode          ExecMode
	Subcommand    string // install | update | remove | list | info | refresh | rebuild | ""
	ShowHelp      bool
	ShowVersion   bool
	LaunchTUI     bool
	NoTUI         bool
	Rebuild       bool
	Local         bool
	Remote        bool
	RepoDir       string
	NoUpdate      bool
	ForceUpdate   bool
	Yes           bool
	Force         bool
	Purge         bool
	DryRun        bool
	All           bool
	NoDefaultOpts bool
	Installed     bool
	Target        string
	User          string
	ListType      string
	OrderBy       string
	Catalogs      []string
	Tools         []string
	Installers    []string
	Commands      []string
	SSHKeys       []string
	OnlySteps     []string
	SkipSteps     []string
}

var valueOptions = map[string]bool{
	"--catalog":   true,
	"--tool":      true,
	"--installer": true,
	"--command":   true,
	"--ssh-key":   true,
	"--only":      true,
	"--skip":      true,
	"--user":      true,
	"--target":    true,
	"--type":      true,
	"--orderby":   true,
	"--repo-dir":  true,
}

var boolOptions = map[string]bool{
	"--help":            true,
	"--version":         true,
	"--tui":             true,
	"--no-tui":          true,
	"--rebuild":         true,
	"--local":           true,
	"--remote":          true,
	"--no-update":       true,
	"--force-update":    true,
	"--yes":             true,
	"--force":           true,
	"--purge":           true,
	"--dry-run":         true,
	"--all":             true,
	"--no-default-opts": true,
	"--installed":       true,
}

// ParseCLI parses rawArgs enforcing strict Long-Option-only syntax (no single-hyphen short options)
// and resolves the Hybrid CLI + TUI mode branching rules from Section 4.1.
func ParseCLI(rawArgs []string, isTTY bool) (*Invocation, error) {
	inv := &Invocation{Mode: ModeCLI}

	// Detect subcommand if first non-flag token is a known subcommand.
	args := rawArgs
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "install", "update", "remove", "list", "info", "refresh":
			inv.Subcommand = args[0]
			args = args[1:]
		default:
			return inv, fmt.Errorf("알 수 없는 명령어입니다: '%s'", args[0])
		}
	}

	for i := 0; i < len(args); i++ {
		tok := args[i]
		if !strings.HasPrefix(tok, "-") {
			return inv, fmt.Errorf("지원하지 않는 위치 인자입니다: '%s'", tok)
		}
		if !strings.HasPrefix(tok, "--") || tok == "--" {
			return inv, fmt.Errorf("단축 옵션(Short Option)은 지원하지 않습니다: '%s' (Long Option '--*'을 사용하세요)", tok)
		}

		name := tok
		val := ""
		hasInlineVal := false
		if eq := strings.IndexByte(tok, '='); eq >= 0 {
			name = tok[:eq]
			val = tok[eq+1:]
			hasInlineVal = true
		}

		if boolOptions[name] {
			if hasInlineVal {
				return inv, fmt.Errorf("옵션 '%s'에는 값을 지정할 수 없습니다", name)
			}
			applyBoolOption(inv, name)
			continue
		}

		if valueOptions[name] {
			if !hasInlineVal {
				if i+1 >= len(args) {
					return inv, fmt.Errorf("옵션 '%s'에 값이 필요합니다", name)
				}
				i++
				val = args[i]
			}
			applyValueOption(inv, name, val)
			continue
		}

		return inv, fmt.Errorf("지원하지 않는 옵션입니다: '%s'", name)
	}

	if inv.ShowVersion || inv.ShowHelp {
		return inv, nil
	}

	if inv.Local && inv.Remote {
		return inv, fmt.Errorf("'--local'과 '--remote'는 동시에 지정할 수 없습니다")
	}
	if inv.LaunchTUI && inv.NoTUI {
		return inv, fmt.Errorf("'--tui'와 '--no-tui'는 동시에 지정할 수 없습니다")
	}

	if inv.Rebuild {
		if inv.Subcommand != "" {
			return inv, fmt.Errorf("'--rebuild'는 서브커맨드 '%s'와 함께 사용할 수 없습니다", inv.Subcommand)
		}
		inv.Subcommand = "rebuild"
		return inv, nil
	}

	if err := validateSubcommandOptions(inv); err != nil {
		return inv, err
	}

	// Section 4.1 execution mode branching
	hasExplicitTargets := len(inv.Catalogs) > 0 || len(inv.Tools) > 0 || len(inv.Installers) > 0 || len(inv.Commands) > 0 || len(inv.SSHKeys) > 0

	if inv.LaunchTUI {
		if !isTTY {
			return inv, fmt.Errorf("'--tui' 모드는 대화형 터미널(TTY) 환경에서만 실행할 수 있습니다")
		}
		inv.Mode = ModeTUI
		return inv, nil
	}

	if inv.Subcommand == "" {
		if hasExplicitTargets || inv.DryRun || inv.All || inv.NoDefaultOpts || len(inv.OnlySteps) > 0 || len(inv.SkipSteps) > 0 || inv.User != "" || inv.Target != "" || inv.Yes || inv.Force {
			inv.Subcommand = "install"
			return inv, nil
		}
		if inv.NoTUI {
			if !isTTY {
				return inv, fmt.Errorf("비대화형(비TTY) 환경에서는 서브커맨드와 옵션을 명시해야 합니다 ('--help' 참조)")
			}
			inv.Subcommand = "install"
			inv.Mode = ModeCLI
			return inv, nil
		}
		if isTTY {
			inv.Mode = ModeTUI
			return inv, nil
		}
		return inv, fmt.Errorf("비대화형(비TTY) 환경에서는 인자 없이 실행할 수 없습니다 ('sciectl --help' 참조)")
	}

	// Subcommand with no explicit targets in TTY -> enter corresponding TUI tab unless --no-tui or --dry-run
	if !hasExplicitTargets && isTTY && !inv.NoTUI && !inv.DryRun {
		switch inv.Subcommand {
		case "install":
			if !inv.All && len(inv.OnlySteps) == 0 && len(inv.SkipSteps) == 0 {
				inv.Mode = ModeTUI
				return inv, nil
			}
		case "update", "remove":
			inv.Mode = ModeTUI
			return inv, nil
		}
	}

	return inv, nil
}

func applyBoolOption(inv *Invocation, name string) {
	switch name {
	case "--help":
		inv.ShowHelp = true
	case "--version":
		inv.ShowVersion = true
	case "--tui":
		inv.LaunchTUI = true
	case "--no-tui":
		inv.NoTUI = true
	case "--rebuild":
		inv.Rebuild = true
	case "--local":
		inv.Local = true
	case "--remote":
		inv.Remote = true
	case "--no-update":
		inv.NoUpdate = true
	case "--force-update":
		inv.ForceUpdate = true
	case "--yes":
		inv.Yes = true
	case "--force":
		inv.Force = true
	case "--purge":
		inv.Purge = true
	case "--dry-run":
		inv.DryRun = true
	case "--all":
		inv.All = true
	case "--no-default-opts":
		inv.NoDefaultOpts = true
	case "--installed":
		inv.Installed = true
	}
}

func applyValueOption(inv *Invocation, name, val string) {
	switch name {
	case "--catalog":
		inv.Catalogs = appendCSV(inv.Catalogs, val)
	case "--tool":
		inv.Tools = appendCSV(inv.Tools, val)
	case "--installer":
		inv.Installers = appendCSV(inv.Installers, val)
	case "--command":
		inv.Commands = appendCSV(inv.Commands, val)
	case "--ssh-key":
		inv.SSHKeys = appendCSV(inv.SSHKeys, val)
	case "--only":
		inv.OnlySteps = appendCSV(inv.OnlySteps, val)
	case "--skip":
		inv.SkipSteps = appendCSV(inv.SkipSteps, val)
	case "--user":
		inv.User = strings.TrimSpace(val)
	case "--target":
		inv.Target = strings.TrimSpace(val)
	case "--type":
		inv.ListType = strings.TrimSpace(val)
	case "--orderby":
		inv.OrderBy = strings.TrimSpace(val)
	case "--repo-dir":
		inv.RepoDir = strings.TrimSpace(val)
	}
}

func appendCSV(dst []string, raw string) []string {
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			dst = append(dst, s)
		}
	}
	return dst
}

func validateSubcommandOptions(inv *Invocation) error {
	if inv.Target != "" && inv.Target != "local" && inv.Target != "global" {
		return fmt.Errorf("'--target' 옵션 값은 'local' 또는 'global'만 허용됩니다: '%s'", inv.Target)
	}
	if inv.Purge && inv.Subcommand != "remove" {
		return fmt.Errorf("'--purge' 옵션은 'remove' 서브커맨드에서만 사용할 수 있습니다")
	}
	if inv.Subcommand == "list" {
		if inv.OrderBy != "" && !inv.Installed {
			return fmt.Errorf("'--orderby' 옵션은 '--installed'와 함께만 사용할 수 있습니다")
		}
		if (len(inv.Tools) > 0 || len(inv.SSHKeys) > 0) && !inv.Installed {
			return fmt.Errorf("'--tool' 및 '--ssh-key' 필터는 '--installed'와 함께만 사용할 수 있습니다")
		}
	}
	if inv.Subcommand == "info" {
		if len(inv.Catalogs) == 0 && len(inv.Tools) == 0 && len(inv.Installers) == 0 && len(inv.Commands) == 0 && len(inv.SSHKeys) == 0 {
			return fmt.Errorf("조회할 대상이 지정되지 않았습니다. ('--catalog', '--tool', '--installer', '--command', '--ssh-key' 중 하나 이상 필요)")
		}
	}
	return nil
}
