package input

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const imeCommandTimeout = 300 * time.Millisecond

// IMEGuard temporarily switches a local desktop Korean IME (Fcitx5, Fcitx, or IBus)
// to ASCII mode while TUI shortcuts are active, and restores the prior input state
// when entering text-input modes or exiting the TUI.
// All operations are best-effort, guarded by a mutex, and safe to call concurrently.
type IMEGuard struct {
	mu           sync.Mutex
	targetOS     string
	remoteNoDisp bool
	backend      string // "fcitx5" | "fcitx" | "ibus" | ""
	binPath      string
	prevEngine   string
	switched     bool
	detected     bool

	lookPath func(file string) (string, error)
	runCmd   func(ctx context.Context, name string, args ...string) (string, error)
}

// NewIMEGuard creates an IMEGuard for the given target OS.
// When running over SSH without a local display server, IME switching is skipped.
func NewIMEGuard(targetOS string) *IMEGuard {
	hasSSH := os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != ""
	hasDisplay := os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	return &IMEGuard{
		targetOS:     targetOS,
		remoteNoDisp: hasSSH && !hasDisplay,
		lookPath:     exec.LookPath,
		runCmd:       defaultRunIMECmd,
	}
}

func defaultRunIMECmd(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (g *IMEGuard) detectLocked() {
	if g.detected {
		return
	}
	g.detected = true
	if g.targetOS != "linux" || g.remoteNoDisp {
		return
	}
	for _, cand := range []struct {
		backend string
		bin     string
	}{
		{"fcitx5", "fcitx5-remote"},
		{"fcitx", "fcitx-remote"},
		{"ibus", "ibus"},
	} {
		if path, err := g.lookPath(cand.bin); err == nil && path != "" {
			g.backend = cand.backend
			g.binPath = path
			return
		}
	}
}

// ForceASCII switches an active Korean desktop IME to ASCII mode if supported.
// Calling ForceASCII multiple times while already switched is a no-op.
func (g *IMEGuard) ForceASCII() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.switched {
		return
	}
	g.detectLocked()
	if g.backend == "" || g.binPath == "" {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), imeCommandTimeout)
	defer cancel()

	switch g.backend {
	case "fcitx5", "fcitx":
		state, err := g.runCmd(ctx, g.binPath)
		if err != nil || strings.TrimSpace(state) != "2" {
			return
		}
		if _, err := g.runCmd(ctx, g.binPath, "-c"); err == nil {
			g.switched = true
		}
	case "ibus":
		engine, err := g.runCmd(ctx, g.binPath, "engine")
		if err != nil {
			return
		}
		engine = strings.TrimSpace(engine)
		if !isKoreanIBusEngine(engine) {
			return
		}
		if _, err := g.runCmd(ctx, g.binPath, "engine", "xkb:us::eng"); err == nil {
			g.prevEngine = engine
			g.switched = true
		}
	}
}

// Restore restores the previously active IME state if ForceASCII switched it.
func (g *IMEGuard) Restore() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.switched || g.backend == "" || g.binPath == "" {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), imeCommandTimeout)
	defer cancel()

	switch g.backend {
	case "fcitx5", "fcitx":
		if _, err := g.runCmd(ctx, g.binPath, "-o"); err != nil {
			return
		}
	case "ibus":
		if g.prevEngine != "" {
			if _, err := g.runCmd(ctx, g.binPath, "engine", g.prevEngine); err != nil {
				return
			}
		}
	}
	g.switched = false
	g.prevEngine = ""
}

func isKoreanIBusEngine(engine string) bool {
	if engine == "" {
		return false
	}
	lower := strings.ToLower(engine)
	if lower == "xkb:us::eng" || strings.HasPrefix(lower, "xkb:us") {
		return false
	}
	return strings.Contains(lower, "hangul") || strings.Contains(lower, "korean") || strings.Contains(lower, "nimf")
}
