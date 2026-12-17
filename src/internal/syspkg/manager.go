package syspkg

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// ManagerConfig describes the detected host OS package manager commands.
type ManagerConfig struct {
	Name       string
	UpdateCmd  []string
	InstallCmd []string
	RemoveCmd  []string
}

// DetectManager identifies the available OS package manager (apt, dnf, pacman, or brew).
func DetectManager(targetOS string) (*ManagerConfig, error) {
	if targetOS == "darwin" {
		if _, err := exec.LookPath("brew"); err != nil {
			return nil, errors.New("macOS 환경에서는 Homebrew('brew')가 필요합니다")
		}
		return &ManagerConfig{
			Name:       "brew",
			UpdateCmd:  []string{"brew", "update"},
			InstallCmd: []string{"brew", "install", "-q"},
			RemoveCmd:  []string{"brew", "uninstall", "-q"},
		}, nil
	}

	if _, err := exec.LookPath("apt"); err == nil {
		return &ManagerConfig{
			Name:       "apt",
			UpdateCmd:  []string{"sudo", "apt", "update"},
			InstallCmd: []string{"sudo", "apt", "install", "-y"},
			RemoveCmd:  []string{"sudo", "apt", "purge", "-y"},
		}, nil
	}
	if _, err := exec.LookPath("dnf"); err == nil {
		return &ManagerConfig{
			Name:       "dnf",
			UpdateCmd:  []string{"sudo", "dnf", "makecache"},
			InstallCmd: []string{"sudo", "dnf", "install", "-y"},
			RemoveCmd:  []string{"sudo", "dnf", "remove", "-y"},
		}, nil
	}
	if _, err := exec.LookPath("pacman"); err == nil {
		return &ManagerConfig{
			Name:       "pacman",
			UpdateCmd:  []string{"sudo", "pacman", "-Sy"},
			InstallCmd: []string{"sudo", "pacman", "-S", "--noconfirm", "--needed"},
			RemoveCmd:  []string{"sudo", "pacman", "-Rns", "--noconfirm"},
		}, nil
	}
	return nil, errors.New("지원하지 않는 운영체제입니다. (apt, dnf 또는 pacman이 필요합니다)")
}

// IsUnsupportedOnOS returns true when a Linux-only package should be skipped on macOS brew.
func IsUnsupportedOnOS(pmName, pkgName string) bool {
	if pmName != "brew" {
		return false
	}
	switch pkgName {
	case "firewalld", "net-tools", "ufw":
		return true
	default:
		return false
	}
}

// IsInstalled checks whether pkgName is currently installed on the host.
func IsInstalled(ctx context.Context, pm *ManagerConfig, pkgName string) bool {
	if pm == nil || strings.TrimSpace(pkgName) == "" {
		return false
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	switch pm.Name {
	case "apt":
		out, err := exec.CommandContext(cmdCtx, "dpkg", "-s", pkgName).Output()
		return err == nil && strings.Contains(string(out), "Status: install ok installed")
	case "dnf":
		return exec.CommandContext(cmdCtx, "rpm", "-q", pkgName).Run() == nil
	case "pacman":
		return exec.CommandContext(cmdCtx, "pacman", "-Q", pkgName).Run() == nil
	case "brew":
		return exec.CommandContext(cmdCtx, "brew", "list", pkgName).Run() == nil
	default:
		return false
	}
}

// RunStream executes a package manager command streaming stdout/stderr directly to the provided writers.
func RunStream(ctx context.Context, baseCmd []string, extraArgs []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(baseCmd) == 0 {
		return errors.New("empty package manager command")
	}
	args := make([]string, 0, len(baseCmd)-1+len(extraArgs))
	args = append(args, baseCmd[1:]...)
	args = append(args, extraArgs...)

	cmd := exec.CommandContext(ctx, baseCmd[0], args...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w", baseCmd[0], err)
	}
	return nil
}
