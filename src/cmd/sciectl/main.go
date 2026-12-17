package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"golang.org/x/term"

	"github.com/parkjunhong/sciectl/src/internal/app"
	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
	"github.com/parkjunhong/sciectl/src/internal/registry"
	"github.com/parkjunhong/sciectl/src/internal/release"
	"github.com/parkjunhong/sciectl/src/internal/selfupdate"
	"github.com/parkjunhong/sciectl/src/internal/tx"
	"github.com/parkjunhong/sciectl/src/internal/ui"
)

// Build metadata injected via -ldflags.
var (
	Version   = "v0.0.0-dev"
	BuildDate = "unknown"
	Commit    = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(rawArgs []string) int {
	binName := "sciectl"
	if len(os.Args) > 0 && os.Args[0] != "" {
		binName = filepath.Base(os.Args[0])
	}

	// Internal hidden helper for zero-Python BASH_ENV sciectl_apply_shell_block
	if len(rawArgs) > 0 && rawArgs[0] == "__internal" {
		if err := runInternalCommand(rawArgs[1:]); err != nil {
			if _, wErr := fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err); wErr != nil {
				return 1
			}
			return 1
		}
		return 0
	}

	isTTY := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	inv, err := ParseCLI(rawArgs, isTTY)
	if err != nil {
		printErrorBox(binName, err.Error())
		if inv != nil {
			printHelp(os.Stdout, binName, inv.Subcommand)
		} else {
			printHelp(os.Stdout, binName, "")
		}
		return 1
	}

	if inv.ShowVersion {
		printVersion(os.Stdout, binName)
		return 0
	}
	if inv.ShowHelp {
		printHelp(os.Stdout, binName, inv.Subcommand)
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg := config.ResolveRuntime(binName, Version, BuildDate, Commit)
	applyCommonConfig(cfg, inv)

	src := registry.NewSource(cfg)
	store := manifest.NewStore(cfg)
	rel := release.NewClient(src)
	notices := tx.NewNoticeCollector()
	defer notices.Cleanup()

	eng := tx.NewEngine(cfg, src, store, rel, notices)
	updater := selfupdate.NewUpdater(cfg, rel, store, eng, os.Stderr)

	// Self-update check (honors _SCIECTL_SELF_UPDATED=1, --no-update, local git worktree protection)
	if _, updErr := updater.CheckAndApply(ctx, rawArgs, true); updErr != nil {
		writeErrLine(fmt.Sprintf("⚠️  [sciectl] 자가 업데이트 실패 (기존 버전으로 계속 진행): %v", updErr))
	}

	// Launch Hybrid tcell/v2 TUI when mode resolved to TUI
	if inv.Mode == ModeTUI {
		initialTab := ui.TabInstalled
		switch inv.Subcommand {
		case "install":
			initialTab = ui.TabCatalogs
		case "update", "remove":
			initialTab = ui.TabInstalled
		default:
			if cfg.Settings.DefaultTab == "catalogs" {
				initialTab = ui.TabCatalogs
			}
		}
		application := app.New(cfg, eng, updater, app.Options{
			InitialTab:   initialTab,
			WaitForEnter: true,
			Stdin:        os.Stdin,
			Stdout:       os.Stdout,
		})
		if runErr := application.Run(ctx); runErr != nil {
			printErrorBox(binName, runErr.Error())
			return 1
		}
		return 0
	}

	// Execute CLI subcommand pipeline
	var cmdErr error
	switch inv.Subcommand {
	case "install":
		cmdErr = runInstallCommand(ctx, eng, inv)
	case "update":
		cmdErr = runUpdateCommand(ctx, eng, inv)
	case "remove":
		cmdErr = runRemoveCommand(ctx, eng, inv)
	case "list":
		cmdErr = runListCommand(ctx, eng, inv)
	case "info":
		cmdErr = runInfoCommand(ctx, eng, inv)
	case "refresh":
		cmdErr = runRefreshCommand(ctx, eng, inv)
	case "rebuild":
		cmdErr = runRebuildCommand(ctx, eng, inv)
	default:
		cmdErr = fmt.Errorf("알 수 없는 명령어입니다: '%s'", inv.Subcommand)
	}

	notices.Announce(os.Stdout)

	if cmdErr != nil {
		printErrorBox(binName, cmdErr.Error())
		return 1
	}
	return 0
}

func printVersion(w *os.File, binName string) {
	if _, err := fmt.Fprintf(w, "%s version %s (%s, %s)\n", binName, Version, BuildDate, Commit); err != nil {
		return
	}
}

func applyCommonConfig(cfg *config.RuntimeConfig, inv *Invocation) {
	if inv.Local {
		cfg.SourceMode = config.SourceLocal
	} else if inv.Remote {
		cfg.SourceMode = config.SourceRemote
	}
	if inv.RepoDir != "" {
		cfg.RepoDir = inv.RepoDir
	}
	if inv.NoUpdate {
		cfg.NoUpdate = true
	}
	if inv.ForceUpdate {
		cfg.ForceUpdate = true
	}
}
