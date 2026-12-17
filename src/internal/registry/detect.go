package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const catalogsIndexRelPath = "env/catalogs/catalogs.ini"

// DetectLocalRepo locates a local shellscripts repository root following priority:
//  1. explicitRepoDir (--repo-dir)
//  2. SCIECTL_LOCAL_REPO environment variable
//  3. current working directory and ancestor directories
func DetectLocalRepo(explicitRepoDir string) (string, error) {
	candidates := make([]string, 0, 8)
	if dir := strings.TrimSpace(explicitRepoDir); dir != "" {
		candidates = append(candidates, dir)
	}
	if envDir := strings.TrimSpace(os.Getenv("SCIECTL_LOCAL_REPO")); envDir != "" {
		candidates = append(candidates, envDir)
	}

	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		cur := cwd
		for {
			candidates = append(candidates, cur)
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}

	seen := make(map[string]struct{}, len(candidates))
	for _, cand := range candidates {
		abs, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		if _, exists := seen[abs]; exists {
			continue
		}
		seen[abs] = struct{}{}
		if isValidLocalRepo(abs) {
			return abs, nil
		}
	}
	return "", fmt.Errorf("로컬 저장소(%s)를 찾을 수 없습니다 (--repo-dir 또는 SCIECTL_LOCAL_REPO를 지정하세요)", catalogsIndexRelPath)
}

func isValidLocalRepo(root string) bool {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(catalogsIndexRelPath)))
	return err == nil && !info.IsDir()
}
