package manifest

import (
	"bytes"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var (
	versionLineRe        = regexp.MustCompile(`(?m)^[ \t]*(?:readonly[ \t]+)?(?:SCRIPT_FILE_VERSION|SCIECTL_VERSION)(?:[ \t]*:[ \t]*[^=]+)?[ \t]*=(.*)$`)
	commentVersionLineRe = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*(?:readonly[ \t]+)?(?:SCRIPT_FILE_VERSION|SCIECTL_VERSION)(?:[ \t]*:[ \t]*[^=]+)?[ \t]*=(.*)$`)
	metaHeaderRe         = regexp.MustCompile(`(@author[ \t]*:.*parkjunhong77@gmail\.com|SCRIPT_FILE_VERSION(?:[ \t]*:[ \t]*[^=]+)?[ \t]*=)`)
	dependsLineRe        = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*@depends[ \t]*:[ \t]*(.+)$`)
	dateVersionRe        = regexp.MustCompile(`^\d{4}\.\d{2}\.\d{2}(?:\.\d+)?$`)
)

// ExtractScriptVersionFromText extracts SCRIPT_FILE_VERSION or SCIECTL_VERSION from script/completion text.
func ExtractScriptVersionFromText(text string) string {
	m := versionLineRe.FindStringSubmatch(text)
	if m == nil {
		m = commentVersionLineRe.FindStringSubmatch(text)
	}
	if m == nil {
		return ""
	}
	val := strings.TrimSpace(strings.SplitN(m[1], "#", 2)[0])
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		val = val[1 : len(val)-1]
	}
	return strings.TrimSpace(val)
}

// ExtractScriptVersion reads a file and extracts its script version.
func ExtractScriptVersion(filePath string) string {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return ""
	}
	return ExtractScriptVersionFromText(string(data))
}

// ExtractScriptDependsFromText parses `# @depends: ...` metadata from the first 60 lines.
func ExtractScriptDependsFromText(text string) []string {
	lines := strings.Split(text, "\n")
	if len(lines) > 60 {
		lines = lines[:60]
	}
	head := strings.Join(lines, "\n")
	matches := dependsLineRe.FindAllStringSubmatch(head, -1)
	deps := make([]string, 0, len(matches))
	seen := make(map[string]struct{})
	for _, m := range matches {
		rawLine := strings.TrimSpace(strings.SplitN(m[1], "#", 2)[0])
		for _, item := range strings.Split(rawLine, ",") {
			dep := strings.TrimSpace(item)
			if dep == "" {
				continue
			}
			if _, ok := seen[dep]; !ok {
				seen[dep] = struct{}{}
				deps = append(deps, dep)
			}
		}
	}
	return deps
}

// HasManagedScriptHeader reports whether text contains a sciectl-managed script metadata header.
func HasManagedScriptHeader(text string) bool {
	return metaHeaderRe.MatchString(text)
}

// IsLegacyScriptInstall detects whether destBin was previously installed as a legacy shell/python script.
func IsLegacyScriptInstall(destBin string, existingMeta map[string]string) bool {
	srcType := ""
	if existingMeta != nil {
		srcType = strings.ToLower(strings.TrimSpace(existingMeta["SOURCE_TYPE"]))
	}
	f, err := os.Open(destBin)
	if err != nil {
		return false
	}
	buf := make([]byte, 4096)
	n, readErr := f.Read(buf)
	closeErr := f.Close()
	if readErr != nil && n == 0 {
		return false
	}
	if closeErr != nil && n == 0 {
		return false
	}
	head := buf[:n]
	if !bytes.ContainsRune(head, 0) {
		text := string(head)
		if ExtractScriptVersionFromText(text) != "" {
			return true
		}
		if srcType == "release" {
			return false
		}
		if strings.HasPrefix(text, "#!") {
			return true
		}
	}
	if srcType == "release" {
		return false
	}
	if existingMeta != nil {
		if dateVersionRe.MatchString(strings.TrimSpace(existingMeta["VERSION"])) {
			return true
		}
	}
	return false
}

// NormalizeVersion strips leading v/V prefix (when followed by a digit) and +build metadata.
func NormalizeVersion(ver string) string {
	s := strings.TrimSpace(ver)
	if len(s) > 1 && (s[0] == 'v' || s[0] == 'V') && s[1] >= '0' && s[1] <= '9' {
		s = s[1:]
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	return s
}

type versionSegment struct {
	isNum bool
	num   int64
	str   string
}

type parsedVersion struct {
	core      []versionSegment
	isRelease int // 1 for stable, 0 for prerelease
	pre       []versionSegment
}

func parseVersion(ver string) parsedVersion {
	norm := NormalizeVersion(ver)
	coreStr := norm
	preStr := ""
	isRel := 1
	if idx := strings.IndexByte(norm, '-'); idx >= 0 {
		coreStr = norm[:idx]
		preStr = norm[idx+1:]
		isRel = 0
	}

	parseParts := func(raw string, splitDash bool) []versionSegment {
		if raw == "" {
			return nil
		}
		splitter := func(r rune) bool {
			return r == '.' || (splitDash && r == '-')
		}
		tokens := strings.FieldsFunc(raw, splitter)
		segs := make([]versionSegment, 0, len(tokens))
		for _, tok := range tokens {
			if n, err := strconv.ParseInt(tok, 10, 64); err == nil {
				segs = append(segs, versionSegment{isNum: true, num: n, str: tok})
			} else {
				segs = append(segs, versionSegment{isNum: false, str: tok})
			}
		}
		return segs
	}

	return parsedVersion{
		core:      parseParts(coreStr, false),
		isRelease: isRel,
		pre:       parseParts(preStr, true),
	}
}

func compareSegments(a, b []versionSegment) int {
	maxLen := len(a)
	if len(b) > maxLen {
		maxLen = len(b)
	}
	for i := 0; i < maxLen; i++ {
		if i >= len(a) {
			return -1
		}
		if i >= len(b) {
			return 1
		}
		sa, sb := a[i], b[i]
		if sa.isNum && sb.isNum {
			if sa.num < sb.num {
				return -1
			}
			if sa.num > sb.num {
				return 1
			}
			continue
		}
		if sa.isNum != sb.isNum {
			if sa.isNum {
				return -1
			}
			return 1
		}
		if sa.str < sb.str {
			return -1
		}
		if sa.str > sb.str {
			return 1
		}
	}
	return 0
}

// CompareVersions returns -1 if a < b, 0 if a == b, and 1 if a > b.
func CompareVersions(a, b string) int {
	if NormalizeVersion(a) == NormalizeVersion(b) {
		return 0
	}
	pa := parseVersion(a)
	pb := parseVersion(b)
	if c := compareSegments(pa.core, pb.core); c != 0 {
		return c
	}
	if pa.isRelease != pb.isRelease {
		if pa.isRelease < pb.isRelease {
			return -1
		}
		return 1
	}
	return compareSegments(pa.pre, pb.pre)
}

// IsNewerVersion returns true when remoteVer is strictly newer than localVer.
func IsNewerVersion(localVer, remoteVer string) bool {
	if strings.TrimSpace(localVer) == "" || strings.TrimSpace(remoteVer) == "" {
		return false
	}
	return CompareVersions(localVer, remoteVer) < 0
}
