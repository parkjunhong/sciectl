package main

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/term"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// StepSpinner displays a rotating spinner and elapsed time on a TTY stderr stream.
type StepSpinner struct {
	enabled bool
	out     io.Writer

	mu       sync.Mutex
	label    string
	progress string
	startTS  time.Time
	stopCh   chan struct{}
	doneCh   chan struct{}
	running  bool
}

// NewStepSpinner creates a spinner bound to os.Stderr when it is a TTY.
func NewStepSpinner() *StepSpinner {
	isTTY := term.IsTerminal(int(os.Stderr.Fd()))
	return &StepSpinner{
		enabled: isTTY,
		out:     os.Stderr,
	}
}

// Start begins animating the spinner with label.
func (s *StepSpinner) Start(label string) {
	s.StopClear()
	s.mu.Lock()
	s.label = label
	s.progress = "진행 중..."
	s.startTS = time.Now()
	if !s.enabled {
		s.mu.Unlock()
		return
	}
	s.stopCh = make(chan struct{})
	s.doneCh = make(chan struct{})
	s.running = true
	stopCh := s.stopCh
	doneCh := s.doneCh
	s.mu.Unlock()

	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		idx := 0
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				s.mu.Lock()
				lbl := s.label
				prog := s.progress
				elapsed := int(time.Since(s.startTS).Seconds())
				s.mu.Unlock()
				frame := spinnerFrames[idx%len(spinnerFrames)]
				if _, err := fmt.Fprintf(s.out, "\r\033[K  \033[36m%s\033[0m %s: \033[2m%s (%ds)\033[0m", frame, lbl, prog, elapsed); err != nil {
					return
				}
				idx++
			}
		}
	}()
}

// UpdateProgress updates the live progress string while spinning.
func (s *StepSpinner) UpdateProgress(text string) {
	s.mu.Lock()
	s.progress = text
	s.mu.Unlock()
}

// StopClear stops the spinner goroutine and clears the terminal line.
func (s *StepSpinner) StopClear() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	stopCh := s.stopCh
	doneCh := s.doneCh
	s.running = false
	s.mu.Unlock()

	close(stopCh)
	<-doneCh
	if s.enabled {
		if _, err := fmt.Fprint(s.out, "\r\033[K"); err != nil {
			return
		}
	}
}
