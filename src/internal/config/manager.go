package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// LoadSettings loads settings.json and fills missing fields with defaults.
func LoadSettings(path string) (Settings, error) {
	def := DefaultSettings()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return def, nil
		}
		return def, fmt.Errorf("read settings %s: %w", path, err)
	}

	s := def
	if err := json.Unmarshal(data, &s); err != nil {
		return def, fmt.Errorf("parse settings %s: %w", path, err)
	}
	return normalizeSettings(s), nil
}

// SaveSettings atomically persists settings.json using a temp file and rename.
func SaveSettings(path string, s Settings) error {
	s = normalizeSettings(s)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create settings dir %s: %w", dir, err)
	}

	encoded, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode settings: %w", err)
	}
	encoded = append(encoded, '\n')

	tmpFile, err := os.CreateTemp(dir, ".settings.*.tmp")
	if err != nil {
		return fmt.Errorf("create temp settings file: %w", err)
	}
	tmpPath := tmpFile.Name()

	writeErr := writeAndSyncFile(tmpFile, encoded)
	if writeErr != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("write settings failed (%w) and cleanup failed (%v)", writeErr, rmErr)
		}
		return writeErr
	}

	if err := os.Chmod(tmpPath, 0o644); err != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("chmod temp settings failed (%w) and cleanup failed (%v)", err, rmErr)
		}
		return fmt.Errorf("chmod temp settings: %w", err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("rename settings failed (%w) and cleanup failed (%v)", err, rmErr)
		}
		return fmt.Errorf("rename settings %s: %w", path, err)
	}
	return nil
}

func writeAndSyncFile(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		if closeErr := f.Close(); closeErr != nil {
			return fmt.Errorf("write failed (%w) and close failed (%v)", err, closeErr)
		}
		return fmt.Errorf("write temp settings: %w", err)
	}
	if err := f.Sync(); err != nil {
		if closeErr := f.Close(); closeErr != nil {
			return fmt.Errorf("sync failed (%w) and close failed (%v)", err, closeErr)
		}
		return fmt.Errorf("sync temp settings: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temp settings: %w", err)
	}
	return nil
}

func normalizeSettings(s Settings) Settings {
	if s.DefaultScope != "local" && s.DefaultScope != "global" {
		s.DefaultScope = "local"
	}
	switch s.DefaultTab {
	case "installed", "catalogs", "components", "maintenance":
	default:
		s.DefaultTab = "installed"
	}
	switch s.DefaultOrderBy {
	case "id", "id/asc", "id/desc", "time", "time/asc", "time/desc":
	default:
		s.DefaultOrderBy = "id"
	}
	if s.DownloadStreams < 1 || s.DownloadStreams > 8 {
		s.DownloadStreams = DefaultDownloadStreams
	}
	if s.SplitRatio <= 0 {
		s.SplitRatio = DefaultSplitRatio
	} else if s.SplitRatio < MinSplitRatio {
		s.SplitRatio = MinSplitRatio
	} else if s.SplitRatio > MaxSplitRatio {
		s.SplitRatio = MaxSplitRatio
	}
	return s
}
