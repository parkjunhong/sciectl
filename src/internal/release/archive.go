package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/parkjunhong/sciectl/src/internal/manifest"
)

// ParseChecksumFile parses a SHA256SUMS file into filename -> lowercase hex digest.
func ParseChecksumFile(text string) map[string]string {
	out := make(map[string]string)
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		digest := strings.ToLower(strings.TrimSpace(fields[0]))
		name := strings.TrimSpace(fields[1])
		name = strings.TrimPrefix(name, "*")
		name = strings.TrimPrefix(name, "./")
		base := path.Base(name)
		if digest != "" && name != "" {
			out[name] = digest
			out[base] = digest
		}
	}
	return out
}

// VerifyAssetChecksum verifies data against the expected SHA-256 digest in checksums.
func VerifyAssetChecksum(data []byte, assetName string, checksums map[string]string) error {
	expected, ok := checksums[assetName]
	if !ok {
		expected, ok = checksums[path.Base(assetName)]
	}
	if !ok || expected == "" {
		return fmt.Errorf("SHA256SUMS에서 에셋 '%s' 체크섬을 찾을 수 없습니다", assetName)
	}
	actual := manifest.SHA256Bytes(data)
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("체크섬 불일치 (%s): expected=%s, actual=%s", assetName, expected, actual)
	}
	return nil
}

// SafeExtractTarGz extracts a .tar.gz archive into destDir while blocking
// Zip-Slip path traversal, absolute paths, symlinks, hardlinks, and device files.
func SafeExtractTarGz(archiveBytes []byte, destDir string) error {
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return fmt.Errorf("resolve dest dir: %w", err)
	}
	if err := os.MkdirAll(absDest, 0o755); err != nil {
		return fmt.Errorf("create dest dir: %w", err)
	}

	gzr, err := gzip.NewReader(bytes.NewReader(archiveBytes))
	if err != nil {
		return fmt.Errorf("open gzip stream: %w", err)
	}
	tr := tar.NewReader(gzr)

	for {
		hdr, nextErr := tr.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			closeErr := gzr.Close()
			return fmt.Errorf("read tar header: %w (gzip close=%v)", nextErr, closeErr)
		}

		cleanName := filepath.Clean(hdr.Name)
		if cleanName == "." {
			continue
		}
		if filepath.IsAbs(hdr.Name) || strings.HasPrefix(cleanName, "..") || strings.Contains(cleanName, string(filepath.Separator)+"..") {
			closeErr := gzr.Close()
			return fmt.Errorf("Zip-Slip 경로 이탈 차단: %q (gzip close=%v)", hdr.Name, closeErr)
		}

		targetPath := filepath.Join(absDest, cleanName)
		rel, relErr := filepath.Rel(absDest, targetPath)
		if relErr != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			closeErr := gzr.Close()
			return fmt.Errorf("대상 디렉토리 외부 경로 차단: %q (gzip close=%v)", hdr.Name, closeErr)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if mkErr := os.MkdirAll(targetPath, 0o755); mkErr != nil {
				closeErr := gzr.Close()
				return fmt.Errorf("mkdir %s: %w (gzip close=%v)", targetPath, mkErr, closeErr)
			}
		case tar.TypeReg, tar.TypeRegA:
			if mkErr := os.MkdirAll(filepath.Dir(targetPath), 0o755); mkErr != nil {
				closeErr := gzr.Close()
				return fmt.Errorf("mkdir parent %s: %w (gzip close=%v)", targetPath, mkErr, closeErr)
			}
			mode := os.FileMode(hdr.Mode).Perm()
			if mode == 0 {
				mode = 0o644
			}
			outFile, createErr := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if createErr != nil {
				closeErr := gzr.Close()
				return fmt.Errorf("create %s: %w (gzip close=%v)", targetPath, createErr, closeErr)
			}
			_, copyErr := io.Copy(outFile, tr)
			outCloseErr := outFile.Close()
			if copyErr != nil {
				closeErr := gzr.Close()
				return fmt.Errorf("extract %s: %w (gzip close=%v)", targetPath, copyErr, closeErr)
			}
			if outCloseErr != nil {
				closeErr := gzr.Close()
				return fmt.Errorf("close %s: %w (gzip close=%v)", targetPath, outCloseErr, closeErr)
			}
		case tar.TypeSymlink, tar.TypeLink:
			closeErr := gzr.Close()
			return fmt.Errorf("보안 정책상 아카이브 내 심볼릭/하드 링크를 차단했습니다: %q (gzip close=%v)", hdr.Name, closeErr)
		default:
			closeErr := gzr.Close()
			return fmt.Errorf("허용되지 않는 아카이브 엔트리 유형입니다 (%d): %q (gzip close=%v)", hdr.Typeflag, hdr.Name, closeErr)
		}
	}

	if err := gzr.Close(); err != nil {
		return fmt.Errorf("close gzip stream: %w", err)
	}
	return nil
}

// LocateArchiveRoot finds the effective root directory inside extractDir containing binaryRel.
func LocateArchiveRoot(extractDir, binaryRel string) string {
	if binaryRel != "" {
		cand := filepath.Join(extractDir, filepath.FromSlash(binaryRel))
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return extractDir
		}
	}
	entries, err := os.ReadDir(extractDir)
	if err == nil && len(entries) == 1 && entries[0].IsDir() {
		sub := filepath.Join(extractDir, entries[0].Name())
		if binaryRel == "" {
			return sub
		}
		if info, statErr := os.Stat(filepath.Join(sub, filepath.FromSlash(binaryRel))); statErr == nil && !info.IsDir() {
			return sub
		}
	}
	return extractDir
}
