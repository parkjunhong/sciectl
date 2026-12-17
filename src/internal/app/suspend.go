package app

import (
	"bufio"
	"fmt"
	"io"
	"os"

	"github.com/gdamore/tcell/v2"
)

// RunSuspended temporarily suspends the tcell Alt-Screen so canonical terminal commands
// (sudo prompts, apt/dnf/pacman/brew output, external Bash scripts) run cleanly,
// pauses for user acknowledgement so logs can be inspected/copied, then resumes TUI.
func RunSuspended(
	screen tcell.Screen,
	stdin io.Reader,
	stdout io.Writer,
	waitForEnter bool,
	fn func() error,
) error {
	if stdin == nil {
		stdin = os.Stdin
	}
	if stdout == nil {
		stdout = os.Stdout
	}
	if err := screen.Suspend(); err != nil {
		return fmt.Errorf("screen suspend failed: %w", err)
	}

	runErr := fn()

	if waitForEnter {
		if runErr != nil {
			if _, wErr := fmt.Fprintf(stdout, "\n[오류] %v\n", runErr); wErr != nil {
				return runErr
			}
		}
		if _, wErr := fmt.Fprintf(stdout, "\n계속하려면 Enter 키를 누르세요..."); wErr == nil {
			reader := bufio.NewReader(stdin)
			if _, rErr := reader.ReadString('\n'); rErr != nil {
				// EOF or interrupted input is non-fatal on resume
				runErr = firstError(runErr, nil)
			}
		}
	}

	if resumeErr := screen.Resume(); resumeErr != nil {
		return firstError(runErr, fmt.Errorf("screen resume failed: %w", resumeErr))
	}
	screen.EnableMouse()
	screen.Sync()
	return runErr
}

func firstError(a, b error) error {
	if a != nil {
		return a
	}
	return b
}
