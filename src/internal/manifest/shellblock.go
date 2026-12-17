package manifest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ShellBlockMarkers returns the canonical start and end markers for a managed shell block.
func ShellBlockMarkers(blockID string) (string, string) {
	return fmt.Sprintf("# >>> sciectl:tool:%s >>>", blockID),
		fmt.Sprintf("# <<< sciectl:tool:%s <<<", blockID)
}

// ApplyShellBlock inserts or replaces a managed marker block in targetFile atomically.
func ApplyShellBlock(ctx context.Context, targetFile, blockID, body, targetOS string) error {
	if strings.TrimSpace(targetFile) == "" || strings.TrimSpace(blockID) == "" {
		return errors.New("targetFile and blockID are required")
	}
	startMarker, endMarker := ShellBlockMarkers(blockID)
	trimmedBody := strings.Trim(body, "\n")

	blockLines := make([]string, 0, 8)
	blockLines = append(blockLines, startMarker)
	if trimmedBody != "" {
		blockLines = append(blockLines, strings.Split(trimmedBody, "\n")...)
	}
	blockLines = append(blockLines, endMarker)

	var existing []string
	if data, err := os.ReadFile(targetFile); err == nil {
		raw := strings.TrimSuffix(string(data), "\n")
		if raw != "" {
			existing = strings.Split(raw, "\n")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", targetFile, err)
	}

	out := make([]string, 0, len(existing)+len(blockLines)+2)
	inBlock := false
	replaced := false
	for _, ln := range existing {
		s := strings.TrimSpace(ln)
		if !inBlock && s == startMarker {
			inBlock = true
			replaced = true
			out = append(out, blockLines...)
			continue
		}
		if inBlock {
			if s == endMarker {
				inBlock = false
			}
			continue
		}
		out = append(out, ln)
	}
	if !replaced {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
		out = append(out, blockLines...)
	}

	newText := strings.Join(out, "\n") + "\n"
	return WriteTextPreservingPerms(ctx, targetFile, newText, targetOS)
}

// RemoveShellBlock removes the marker block for blockID from targetFile.
// Returns true if the block existed and was removed (or would be removed in dryRun).
func RemoveShellBlock(ctx context.Context, targetFile, blockID string, dryRun bool, targetOS string) (bool, error) {
	data, err := os.ReadFile(targetFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	startMarker, endMarker := ShellBlockMarkers(blockID)
	raw := strings.TrimSuffix(string(data), "\n")
	var lines []string
	if raw != "" {
		lines = strings.Split(raw, "\n")
	}

	newLines := make([]string, 0, len(lines))
	inBlock := false
	removed := false
	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		if !inBlock && s == startMarker {
			inBlock = true
			removed = true
			continue
		}
		if inBlock {
			if s == endMarker {
				inBlock = false
			}
			continue
		}
		newLines = append(newLines, ln)
	}
	if !removed {
		return false, nil
	}
	if dryRun {
		return true, nil
	}

	cleaned := make([]string, 0, len(newLines))
	for _, ln := range newLines {
		if ln == "" && len(cleaned) > 0 && cleaned[len(cleaned)-1] == "" {
			continue
		}
		cleaned = append(cleaned, ln)
	}
	for len(cleaned) > 0 && cleaned[len(cleaned)-1] == "" {
		cleaned = cleaned[:len(cleaned)-1]
	}

	newText := ""
	if len(cleaned) > 0 {
		newText = strings.Join(cleaned, "\n") + "\n"
	}
	if err := WriteTextPreservingPerms(ctx, targetFile, newText, targetOS); err != nil {
		return false, err
	}
	return true, nil
}

// WriteTextPreservingPerms atomically writes text to targetFile, using sudo when required.
func WriteTextPreservingPerms(ctx context.Context, targetFile, newText, targetOS string) error {
	mode := os.FileMode(0o644)
	useSudo := false
	if info, err := os.Stat(targetFile); err == nil {
		mode = info.Mode().Perm()
		if !isWritableFile(targetFile) {
			useSudo = true
		}
	} else {
		parent := filepath.Dir(targetFile)
		if err := os.MkdirAll(parent, 0o755); err != nil {
			useSudo = true
		} else if !isWritableDir(parent) {
			useSudo = true
		}
	}

	tmpDir := os.TempDir()
	tmpFile, err := os.CreateTemp(tmpDir, "sciectl_blk.*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.WriteString(newText); err != nil {
		closeErr := tmpFile.Close()
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("write temp file: %w (close=%v, rm=%v)", err, closeErr, rmErr)
	}
	if err := tmpFile.Close(); err != nil {
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("close temp file: %w (rm=%v)", err, rmErr)
	}

	if err := AtomicMoveFile(ctx, tmpPath, targetFile, useSudo, mode, targetOS); err != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("atomic move failed (%w) and cleanup failed (%v)", err, rmErr)
		}
		return err
	}
	return nil
}

func isWritableFile(path string) bool {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return false
	}
	return f.Close() == nil
}

func isWritableDir(dir string) bool {
	f, err := os.CreateTemp(dir, ".sciectl_wtest.*")
	if err != nil {
		return false
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		if rmErr := os.Remove(name); rmErr != nil {
			return false
		}
		return false
	}
	return os.Remove(name) == nil
}
