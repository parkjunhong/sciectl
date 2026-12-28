package manifest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/parkjunhong/sciectl/src/internal/config"
)

// InstalledRecord mirrors sciectl's installed tool or SSH key manifest summary.
type InstalledRecord struct {
	RecType        string // "tool" | "ssh-key"
	RecID          string
	Name           string
	Scope          string // "local" | "global" | "user"
	Version        string
	PrimaryPath    string
	MetaFile       string
	UpdatedAt      string
	KeyBody        string
	SourceType     string // "script" | "release"
	SourceRepo     string
	BinSHA256      string
	PurgeSupported bool
	PurgeArgs      string
	PurgeSummary   string
}

// ToolMeta represents the fields persisted in <cmd>.meta.
type ToolMeta struct {
	ToolID         string
	CmdName        string
	TargetScope    string
	SourceType     string
	SourceRepo     string
	Version        string
	BinSHA256      string
	BinPath        string
	CompletionPath string
	ManPaths       string
	ExtraFiles     string
	ExtraDirs      string
	ShellBlocks    string
	PurgeSupported bool
	PurgeArgs      string
	PurgeSummary   string
	InstalledAt    string
	UpdatedAt      string
}

// KeyMeta represents the fields persisted in <key>.meta.
type KeyMeta struct {
	KeyID       string
	KeyBody     string
	KeyComment  string
	AuthFile    string
	InstalledAt string
	UpdatedAt   string
}

// Store manages local/global *.meta persistence.
type Store struct {
	cfg *config.RuntimeConfig
}

// NewStore creates a manifest Store bound to cfg.
func NewStore(cfg *config.RuntimeConfig) *Store {
	return &Store{cfg: cfg}
}

// ToolsDir returns the manifest directory for tools in the specified scope.
func (s *Store) ToolsDir(scope string) string {
	if scope == "global" {
		return s.cfg.GlobalToolsManifestDir()
	}
	return s.cfg.LocalToolsManifestDir()
}

// KeysDir returns the manifest directory for SSH keys.
func (s *Store) KeysDir() string {
	return s.cfg.KeysManifestDir()
}

// NowISO returns the current local timestamp formatted as YYYY-MM-DDTHH:MM:SS±HHMM.
func NowISO() string {
	return time.Now().Format("2006-01-02T15:04:05-0700")
}

// ParseMetaFile reads a KEY=VALUE manifest file into a string map.
func ParseMetaFile(metaPath string) map[string]string {
	res := make(map[string]string)
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return res
	}
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		res[line[:eq]] = line[eq+1:]
	}
	return res
}

// MergeTrackedItems joins separator-delimited lists with order-preserving deduplication.
func MergeTrackedItems(sep string, groups ...string) string {
	seen := make(map[string]struct{})
	merged := make([]string, 0)
	for _, grp := range groups {
		if grp == "" {
			continue
		}
		for _, item := range strings.Split(grp, sep) {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; !ok {
				seen[trimmed] = struct{}{}
				merged = append(merged, trimmed)
			}
		}
	}
	return strings.Join(merged, sep)
}

func canWriteOrCreateDir(dir string) bool {
	if isWritableDir(dir) {
		return true
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	return isWritableDir(dir)
}

// SaveTool atomically writes <cmd>.meta preserving INSTALLED_AT and prior source fields when omitted.
func (s *Store) SaveTool(ctx context.Context, meta ToolMeta) error {
	metaDir := s.ToolsDir(meta.TargetScope)
	metaFile := filepath.Join(metaDir, meta.CmdName+".meta")
	useSudo := meta.TargetScope == "global" && !canWriteOrCreateDir(metaDir)
	now := NowISO()
	prev := ParseMetaFile(metaFile)

	installedAt := prev["INSTALLED_AT"]
	if installedAt == "" {
		installedAt = now
	}
	effSourceType := meta.SourceType
	if effSourceType == "" {
		effSourceType = prev["SOURCE_TYPE"]
	}
	if effSourceType == "" {
		effSourceType = "script"
	}
	effSourceRepo := meta.SourceRepo
	if meta.SourceType == "" && effSourceRepo == "" {
		effSourceRepo = prev["SOURCE_REPO"]
	}
	effBinSHA := meta.BinSHA256
	if effBinSHA == "" && meta.SourceType == "" {
		effBinSHA = prev["BIN_SHA256"]
	}

	purgeSupportedStr := "false"
	if meta.PurgeSupported {
		purgeSupportedStr = "true"
	}

	lines := []string{
		"TOOL_ID=" + meta.ToolID,
		"CMD_NAME=" + meta.CmdName,
		"TARGET_SCOPE=" + meta.TargetScope,
		"SOURCE_TYPE=" + effSourceType,
		"SOURCE_REPO=" + effSourceRepo,
		"VERSION=" + meta.Version,
		"BIN_SHA256=" + effBinSHA,
		"BIN_PATH=" + meta.BinPath,
		"COMPLETION_PATH=" + meta.CompletionPath,
		"MAN_PATHS=" + meta.ManPaths,
		"EXTRA_FILES=" + meta.ExtraFiles,
		"EXTRA_DIRS=" + meta.ExtraDirs,
		"SHELL_BLOCKS=" + meta.ShellBlocks,
		"PURGE_SUPPORTED=" + purgeSupportedStr,
		"PURGE_ARGS=" + meta.PurgeArgs,
		"PURGE_SUMMARY=" + meta.PurgeSummary,
		"INSTALLED_AT=" + installedAt,
		"UPDATED_AT=" + now,
		"",
	}
	content := strings.Join(lines, "\n")

	tmpFile, err := os.CreateTemp(os.TempDir(), "sciectl_meta.*")
	if err != nil {
		return fmt.Errorf("create temp meta file: %w", err)
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.WriteString(content); err != nil {
		closeErr := tmpFile.Close()
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("write temp meta: %w (close=%v, rm=%v)", err, closeErr, rmErr)
	}
	if err := tmpFile.Close(); err != nil {
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("close temp meta: %w (rm=%v)", err, rmErr)
	}
	if err := AtomicMoveFile(ctx, tmpPath, metaFile, useSudo, 0o644, s.cfg.TargetOS); err != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("save tool meta failed (%w) and cleanup failed (%v)", err, rmErr)
		}
		return err
	}
	return nil
}

// DeleteTool removes <cmd>.meta for the given scope.
func (s *Store) DeleteTool(ctx context.Context, cmdName, scope string) error {
	metaFile := filepath.Join(s.ToolsDir(scope), cmdName+".meta")
	if _, err := os.Stat(metaFile); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if scope == "global" && !isWritableFile(metaFile) {
		cmd := SudoCommandContext(ctx, "rm", "-f", "--", metaFile)
		return cmd.Run()
	}
	if err := os.Remove(metaFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// SaveKey atomically writes <key>.meta.
func (s *Store) SaveKey(ctx context.Context, meta KeyMeta) error {
	authFile := meta.AuthFile
	if authFile == "" {
		authFile = filepath.Join(s.cfg.HomeDir, ".ssh", "authorized_keys")
	}
	metaFile := filepath.Join(s.KeysDir(), meta.KeyID+".meta")
	now := NowISO()
	prev := ParseMetaFile(metaFile)
	installedAt := prev["INSTALLED_AT"]
	if installedAt == "" {
		installedAt = now
	}

	lines := []string{
		"KEY_ID=" + meta.KeyID,
		"KEY_BODY=" + meta.KeyBody,
		"KEY_COMMENT=" + meta.KeyComment,
		"AUTH_FILE=" + authFile,
		"INSTALLED_AT=" + installedAt,
		"UPDATED_AT=" + now,
		"",
	}
	content := strings.Join(lines, "\n")

	tmpFile, err := os.CreateTemp(os.TempDir(), "sciectl_meta.*")
	if err != nil {
		return fmt.Errorf("create temp key meta: %w", err)
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.WriteString(content); err != nil {
		closeErr := tmpFile.Close()
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("write temp key meta: %w (close=%v, rm=%v)", err, closeErr, rmErr)
	}
	if err := tmpFile.Close(); err != nil {
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("close temp key meta: %w (rm=%v)", err, rmErr)
	}
	if err := AtomicMoveFile(ctx, tmpPath, metaFile, false, 0o644, s.cfg.TargetOS); err != nil {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("save key meta failed (%w) and cleanup failed (%v)", err, rmErr)
		}
		return err
	}
	return nil
}

// DeleteKey removes <key>.meta.
func (s *Store) DeleteKey(keyID string) error {
	metaFile := filepath.Join(s.KeysDir(), keyID+".meta")
	if err := os.Remove(metaFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// DiscoverCompanions locates existing bash completion and man page files for cmdName.
func (s *Store) DiscoverCompanions(ctx context.Context, cmdName, targetScope string) (string, string) {
	globalCands := []string{
		filepath.Join("/usr/share/bash-completion/completions", cmdName),
		filepath.Join("/etc/bash_completion.d", cmdName+".completion"),
	}
	brewPrefix := ""
	if s.cfg.TargetOS == "darwin" {
		if brewBin, err := exec.LookPath("brew"); err == nil && brewBin != "" {
			cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			out, runErr := exec.CommandContext(cmdCtx, brewBin, "--prefix").Output()
			cancel()
			if runErr == nil {
				brewPrefix = strings.TrimSpace(string(out))
				if brewPrefix != "" {
					globalCands = append([]string{
						filepath.Join(brewPrefix, "etc", "bash_completion.d", cmdName+".completion"),
						filepath.Join(brewPrefix, "share", "bash-completion", "completions", cmdName),
					}, globalCands...)
				}
			}
		}
	}

	var compCands []string
	if targetScope == "local" {
		compCands = append(compCands,
			s.cfg.LocalCompletionFile(cmdName),
			filepath.Join(s.cfg.HomeDir, ".bash_completion.d", cmdName+".completion"),
		)
		compCands = append(compCands, globalCands...)
	} else {
		compCands = append(compCands, globalCands...)
		compCands = append(compCands, s.cfg.LocalCompletionFile(cmdName))
	}

	foundComp := ""
	for _, cand := range compCands {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			foundComp = cand
			break
		}
	}

	manBase := s.cfg.LocalManDir()
	if targetScope == "global" {
		manBase = "/usr/local/share/man"
		if brewPrefix != "" {
			brewMan := filepath.Join(brewPrefix, "share", "man")
			if info, err := os.Stat(brewMan); err == nil && info.IsDir() {
				manBase = brewMan
			}
		}
	}

	manNames := []string{filepath.Join("man1", cmdName+".1")}
	switch cmdName {
	case "sshctl":
		manNames = append(manNames, filepath.Join("man5", "sshctl.conf.5"), filepath.Join("man7", "sshctl-security.7"))
	case "sciectl":
		manNames = append(manNames, filepath.Join("man5", "sciectl-catalog.5"))
	case "dockmon":
		manNames = append(manNames, filepath.Join("man5", "dockmon.conf.5"))
	}

	foundMans := make([]string, 0, len(manNames))
	for _, mn := range manNames {
		full := filepath.Join(manBase, mn)
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			foundMans = append(foundMans, full)
		}
	}
	return foundComp, strings.Join(foundMans, ":")
}

// ListInstalled reads existing tool and SSH key manifests matching filterScope ("all", "local", "global").
func (s *Store) ListInstalled(filterScope string) []InstalledRecord {
	records := make([]InstalledRecord, 0, 16)

	for _, scope := range []string{"local", "global"} {
		if filterScope != "all" && filterScope != scope {
			continue
		}
		metaDir := s.ToolsDir(scope)
		entries, err := os.ReadDir(metaDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta") {
				continue
			}
			mf := filepath.Join(metaDir, entry.Name())
			fields := ParseMetaFile(mf)
			bpath := fields["BIN_PATH"]
			if bpath == "" {
				continue
			}
			if info, statErr := os.Stat(bpath); statErr != nil || info.IsDir() {
				continue
			}
			ver := fields["VERSION"]
			if ver == "" {
				ver = "unknown"
			}
			updated := fields["UPDATED_AT"]
			if len(updated) > 19 {
				updated = updated[:19]
			}
			if updated == "" {
				updated = "0000-00-00T00:00:00"
			}
			srcType := fields["SOURCE_TYPE"]
			if srcType == "" {
				srcType = "script"
			}
			records = append(records, InstalledRecord{
				RecType:        "tool",
				RecID:          fields["TOOL_ID"],
				Name:           fields["CMD_NAME"],
				Scope:          scope,
				Version:        ver,
				PrimaryPath:    bpath,
				MetaFile:       mf,
				UpdatedAt:      updated,
				SourceType:     srcType,
				SourceRepo:     fields["SOURCE_REPO"],
				BinSHA256:      fields["BIN_SHA256"],
				PurgeSupported: strings.EqualFold(strings.TrimSpace(fields["PURGE_SUPPORTED"]), "true"),
				PurgeArgs:      strings.TrimSpace(fields["PURGE_ARGS"]),
				PurgeSummary:   strings.TrimSpace(fields["PURGE_SUMMARY"]),
			})
		}
	}

	if filterScope == "all" || filterScope == "local" {
		keysDir := s.KeysDir()
		entries, err := os.ReadDir(keysDir)
		if err == nil {
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta") {
					continue
				}
				kf := filepath.Join(keysDir, entry.Name())
				fields := ParseMetaFile(kf)
				kid := fields["KEY_ID"]
				kbody := fields["KEY_BODY"]
				kcomment := fields["KEY_COMMENT"]
				afile := fields["AUTH_FILE"]
				if afile == "" {
					afile = filepath.Join(s.cfg.HomeDir, ".ssh", "authorized_keys")
				}
				if kbody == "" {
					continue
				}
				authBytes, readErr := os.ReadFile(afile)
				if readErr != nil || !strings.Contains(string(authBytes), kbody) {
					continue
				}
				ver := kcomment
				if ver == "" {
					ver = "ssh-rsa"
				}
				updated := fields["UPDATED_AT"]
				if len(updated) > 19 {
					updated = updated[:19]
				}
				if updated == "" {
					updated = "0000-00-00T00:00:00"
				}
				records = append(records, InstalledRecord{
					RecType:     "ssh-key",
					RecID:       kid,
					Name:        kid,
					Scope:       "user",
					Version:     ver,
					PrimaryPath: afile,
					MetaFile:    kf,
					UpdatedAt:   updated,
					KeyBody:     kbody,
				})
			}
		}
	}

	return records
}

// SortInstalledRecords sorts records with RecType ascending as primary key.
func SortInstalledRecords(orderBy string, records []InstalledRecord) ([]InstalledRecord, error) {
	out := make([]InstalledRecord, len(records))
	copy(out, records)

	switch orderBy {
	case "", "id", "id/asc":
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].RecType != out[j].RecType {
				return out[i].RecType < out[j].RecType
			}
			return out[i].RecID < out[j].RecID
		})
	case "id/desc":
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].RecType != out[j].RecType {
				return out[i].RecType < out[j].RecType
			}
			return out[i].RecID > out[j].RecID
		})
	case "time", "time/asc":
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].RecType != out[j].RecType {
				return out[i].RecType < out[j].RecType
			}
			if out[i].UpdatedAt != out[j].UpdatedAt {
				return out[i].UpdatedAt < out[j].UpdatedAt
			}
			return out[i].RecID < out[j].RecID
		})
	case "time/desc":
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].RecType != out[j].RecType {
				return out[i].RecType < out[j].RecType
			}
			if out[i].UpdatedAt != out[j].UpdatedAt {
				return out[i].UpdatedAt > out[j].UpdatedAt
			}
			return out[i].RecID > out[j].RecID
		})
	default:
		return nil, fmt.Errorf("지원하지 않는 '--orderby' 값입니다: '%s' (허용값: id, id/asc, id/desc, time, time/asc, time/desc)", orderBy)
	}
	return out, nil
}

type nonInteractiveSudoKey struct{}

// WithNonInteractiveSudo returns a derived context that forces all sudo helper
// commands executed with it to pass "-n" so they never open /dev/tty or block.
func WithNonInteractiveSudo(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, nonInteractiveSudoKey{}, true)
}

// IsNonInteractiveSudo reports whether ctx enforces non-interactive sudo ("sudo -n").
func IsNonInteractiveSudo(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(nonInteractiveSudoKey{}).(bool)
	return v
}

// SudoCommandContext builds an *exec.Cmd for sudo, prepending "-n" when ctx
// was created with WithNonInteractiveSudo.
func SudoCommandContext(ctx context.Context, args ...string) *exec.Cmd {
	fullArgs := make([]string, 0, len(args)+1)
	if IsNonInteractiveSudo(ctx) && (len(args) == 0 || args[0] != "-n") {
		fullArgs = append(fullArgs, "-n")
	}
	fullArgs = append(fullArgs, args...)
	return exec.CommandContext(ctx, "sudo", fullArgs...)
}

// AtomicMoveFile moves src to dest with mode permissions, supporting cross-device fallback and sudo.
func AtomicMoveFile(ctx context.Context, src, dest string, useSudo bool, mode os.FileMode, targetOS string) error {
	modeStr := fmt.Sprintf("%o", mode.Perm())
	if useSudo {
		ownerGroup := "root:root"
		if targetOS == "darwin" {
			ownerGroup = "root:wheel"
		}
		steps := [][]string{
			{"mkdir", "-p", filepath.Dir(dest)},
			{"mv", "-f", src, dest},
			{"chown", ownerGroup, dest},
			{"chmod", modeStr, dest},
		}
		for _, args := range steps {
			cmd := SudoCommandContext(ctx, args...)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("sudo %v failed: %w (%s)", args, err, strings.TrimSpace(string(out)))
			}
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(dest), err)
	}
	if err := os.Rename(src, dest); err != nil {
		// Cross-device rename fallback: copy to sibling temp file and rename.
		if copyErr := copyFileAtomic(src, dest, mode); copyErr != nil {
			return fmt.Errorf("move %s -> %s: %w", src, dest, copyErr)
		}
		if rmErr := os.Remove(src); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("remove temp source %s: %w", src, rmErr)
		}
		return nil
	}
	if err := os.Chmod(dest, mode); err != nil {
		return fmt.Errorf("chmod %s: %w", dest, err)
	}
	return nil
}

func copyFileAtomic(src, dest string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".sciectl_mv.*")
	if err != nil {
		closeErr := in.Close()
		return fmt.Errorf("create sibling temp: %w (in close=%v)", err, closeErr)
	}
	tmpPath := tmp.Name()

	_, copyErr := io.Copy(tmp, in)
	inCloseErr := in.Close()
	outCloseErr := tmp.Close()
	if copyErr != nil {
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("copy failed: %w (rm=%v)", copyErr, rmErr)
	}
	if inCloseErr != nil {
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("close input: %w (rm=%v)", inCloseErr, rmErr)
	}
	if outCloseErr != nil {
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("close temp: %w (rm=%v)", outCloseErr, rmErr)
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("chmod temp: %w (rm=%v)", err, rmErr)
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		rmErr := os.Remove(tmpPath)
		return fmt.Errorf("rename temp: %w (rm=%v)", err, rmErr)
	}
	return nil
}

// SHA256Bytes computes the lowercase hex SHA-256 digest of data.
func SHA256Bytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SHA256File computes the lowercase hex SHA-256 digest of a file.
func SHA256File(filePath string) string {
	f, err := os.Open(filePath)
	if err != nil {
		return ""
	}
	h := sha256.New()
	_, copyErr := io.Copy(h, f)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}
