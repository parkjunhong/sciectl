package tx

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// NoticeCollector accumulates post-transaction user notices shared with child Bash scripts.
type NoticeCollector struct {
	mu       sync.Mutex
	filePath string
}

// NewNoticeCollector creates a temporary notice file for parent-child process sharing.
func NewNoticeCollector() *NoticeCollector {
	f, err := os.CreateTemp(os.TempDir(), fmt.Sprintf("sciectl_notice_%d_*.tmp", os.Getpid()))
	if err != nil {
		return &NoticeCollector{
			filePath: filepath.Join(os.TempDir(), fmt.Sprintf("sciectl_notice_messages_%d.tmp", os.Getpid())),
		}
	}
	name := f.Name()
	if closeErr := f.Close(); closeErr != nil {
		return &NoticeCollector{filePath: name}
	}
	return &NoticeCollector{filePath: name}
}

// FilePath returns the backing temp file path passed via NOTICE_MESSAGES_TEMP_FILE.
func (n *NoticeCollector) FilePath() string {
	if n == nil {
		return ""
	}
	return n.filePath
}

// Add appends a notice message. When forced is false, duplicate lines are suppressed.
func (n *NoticeCollector) Add(msg string, forced bool) {
	if n == nil || strings.TrimSpace(msg) == "" || n.filePath == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()

	if !forced {
		if data, err := os.ReadFile(n.filePath); err == nil {
			for _, ln := range strings.Split(string(data), "\n") {
				if ln == msg {
					return
				}
			}
		}
	}
	f, err := os.OpenFile(n.filePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	if _, writeErr := f.WriteString(msg + "\n"); writeErr != nil {
		if closeErr := f.Close(); closeErr != nil {
			return
		}
		return
	}
	if closeErr := f.Close(); closeErr != nil {
		return
	}
}

// Lines returns all accumulated non-empty notice lines.
func (n *NoticeCollector) Lines() []string {
	if n == nil || n.filePath == "" {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()

	data, err := os.ReadFile(n.filePath)
	if err != nil {
		return nil
	}
	lines := make([]string, 0)
	for _, ln := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, ln)
		}
	}
	return lines
}

// Announce writes all collected notices in the standard notice banner and clears the temp file.
func (n *NoticeCollector) Announce(w io.Writer) {
	lines := n.Lines()
	n.Cleanup()
	if len(lines) == 0 || w == nil {
		return
	}
	sep := strings.Repeat("=", 80)
	if _, err := fmt.Fprintf(w, "\n%s\n[공지] 작업 완료 후 확인이 필요한 메시지\n%s\n", sep, sep); err != nil {
		return
	}
	for idx, msg := range lines {
		if _, err := fmt.Fprintf(w, " [%-3d] %s\n", idx+1, msg); err != nil {
			return
		}
	}
	if _, err := fmt.Fprintf(w, "%s\n", sep); err != nil {
		return
	}
}

// Cleanup removes the temporary notice file.
func (n *NoticeCollector) Cleanup() {
	if n == nil || n.filePath == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := os.Remove(n.filePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
}
