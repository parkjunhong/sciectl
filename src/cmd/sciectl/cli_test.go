package main

import (
	"strings"
	"testing"
)

func TestParseCLIRejectsShortOptions(t *testing.T) {
	for _, bad := range [][]string{{"-h"}, {"-v"}, {"install", "-y"}, {"list", "-t", "all"}} {
		if _, err := ParseCLI(bad, true); err == nil {
			t.Errorf("expected short option error for %v", bad)
		}
	}
}

func TestParseCLIModeBranchingSection41(t *testing.T) {
	// 1. No args + TTY -> TUI
	inv, err := ParseCLI(nil, true)
	if err != nil || inv.Mode != ModeTUI {
		t.Fatalf("expected ModeTUI for no-arg TTY, got mode=%v err=%v", inv.Mode, err)
	}

	// 2. No args + non-TTY -> non-zero error
	if _, err := ParseCLI(nil, false); err == nil {
		t.Fatalf("expected error for no-arg non-TTY")
	}

	// 3. --tui + TTY -> TUI
	inv, err = ParseCLI([]string{"--tui"}, true)
	if err != nil || inv.Mode != ModeTUI {
		t.Fatalf("expected ModeTUI for --tui TTY, got mode=%v err=%v", inv.Mode, err)
	}

	// 4. update / remove / install with no target + TTY -> TUI
	for _, sub := range []string{"install", "update", "remove"} {
		inv, err = ParseCLI([]string{sub}, true)
		if err != nil || inv.Mode != ModeTUI || inv.Subcommand != sub {
			t.Fatalf("expected ModeTUI for %q no-target TTY, got %+v err=%v", sub, inv, err)
		}
	}

	// 5. --no-tui + TTY -> CLI fallback
	inv, err = ParseCLI([]string{"install", "--no-tui"}, true)
	if err != nil || inv.Mode != ModeCLI {
		t.Fatalf("expected ModeCLI with --no-tui, got mode=%v err=%v", inv.Mode, err)
	}

	// 6. Subcommand with target -> CLI
	inv, err = ParseCLI([]string{"install", "--catalog", "default-server,docker", "--yes", "--dry-run"}, true)
	if err != nil || inv.Mode != ModeCLI || len(inv.Catalogs) != 2 || !inv.Yes || !inv.DryRun {
		t.Fatalf("unexpected CLI parse: %+v err=%v", inv, err)
	}

	// 7. --rebuild
	inv, err = ParseCLI([]string{"--rebuild", "--dry-run", "--local", "--repo-dir=/tmp/repo"}, false)
	if err != nil || inv.Subcommand != "rebuild" || !inv.DryRun || !inv.Local || inv.RepoDir != "/tmp/repo" {
		t.Fatalf("unexpected rebuild parse: %+v err=%v", inv, err)
	}
}

func TestParseCLIValidationRules(t *testing.T) {
	if _, err := ParseCLI([]string{"list", "--local", "--remote"}, false); err == nil {
		t.Fatalf("expected error for --local + --remote")
	}
	if _, err := ParseCLI([]string{"list", "--orderby", "time"}, false); err == nil {
		t.Fatalf("expected error for --orderby without --installed")
	}
	if _, err := ParseCLI([]string{"info"}, false); err == nil {
		t.Fatalf("expected error for info without targets")
	}
	inv, err := ParseCLI([]string{"remove", "--tool", "net/sshctl", "--purge", "--yes"}, true)
	if err != nil || inv.Mode != ModeCLI || inv.Subcommand != "remove" || !inv.Purge || !inv.Yes {
		t.Fatalf("expected CLI remove --purge --yes, got %+v err=%v", inv, err)
	}
	for _, bad := range [][]string{
		{"install", "--purge"},
		{"update", "--purge"},
		{"list", "--purge"},
		{"--purge"},
	} {
		if _, err := ParseCLI(bad, false); err == nil {
			t.Errorf("expected error for --purge with %v", bad)
		}
	}
	inv, err = ParseCLI([]string{"--version"}, false)
	if err != nil || !inv.ShowVersion {
		t.Fatalf("expected ShowVersion=true, got %+v err=%v", inv, err)
	}
}

func TestParseNumberSelection(t *testing.T) {
	got, err := parseNumberSelection("1, 3-5, 3", 6)
	if err != nil {
		t.Fatalf("parseNumberSelection failed: %v", err)
	}
	want := []int{0, 2, 3, 4}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("index %d: got %d, want %d", i, got[i], want[i])
		}
	}
	all, err := parseNumberSelection("all", 3)
	if err != nil || len(all) != 3 {
		t.Fatalf("expected 3 items for all, got %v err=%v", all, err)
	}
	if _, err := parseNumberSelection("99", 3); err == nil || !strings.Contains(err.Error(), "잘못된") {
		t.Fatalf("expected out-of-range error")
	}
}
