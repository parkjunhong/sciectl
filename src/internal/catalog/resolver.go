package catalog

import (
	"context"
	"fmt"
	"strings"

	"github.com/parkjunhong/sciectl/src/internal/registry"
)

// TransactionPlan holds merged, deduplicated items across one or more catalogs and CLI flags.
type TransactionPlan struct {
	Catalogs    []string
	SudoersCmds []string
	RemovePkgs  []string
	InstallPkgs []string
	Tools       []string
	Installers  []string
	Commands    []string
	SSHKeys     []string

	seenCatalogs    map[string]struct{}
	seenSudoers     map[string]struct{}
	seenRemovePkgs  map[string]struct{}
	seenInstallPkgs map[string]struct{}
	seenTools       map[string]struct{}
	seenInstallers  map[string]struct{}
	seenCommands    map[string]struct{}
	seenSSHKeys     map[string]struct{}
}

// NewTransactionPlan constructs an empty TransactionPlan.
func NewTransactionPlan() *TransactionPlan {
	return &TransactionPlan{
		seenCatalogs:    make(map[string]struct{}),
		seenSudoers:     make(map[string]struct{}),
		seenRemovePkgs:  make(map[string]struct{}),
		seenInstallPkgs: make(map[string]struct{}),
		seenTools:       make(map[string]struct{}),
		seenInstallers:  make(map[string]struct{}),
		seenCommands:    make(map[string]struct{}),
		seenSSHKeys:     make(map[string]struct{}),
	}
}

// HasAnyWork reports whether the plan contains at least one catalog or explicit component.
func (p *TransactionPlan) HasAnyWork() bool {
	return len(p.Catalogs) > 0 ||
		len(p.SudoersCmds) > 0 ||
		len(p.RemovePkgs) > 0 ||
		len(p.InstallPkgs) > 0 ||
		len(p.Tools) > 0 ||
		len(p.Installers) > 0 ||
		len(p.Commands) > 0 ||
		len(p.SSHKeys) > 0
}

// AddItems splits a comma-separated string and appends unique items to the target bucket.
func (p *TransactionPlan) AddItems(itemType, rawCSV string) {
	if strings.TrimSpace(rawCSV) == "" {
		return
	}
	var list *[]string
	var seen map[string]struct{}
	switch itemType {
	case "sudoers":
		list, seen = &p.SudoersCmds, p.seenSudoers
	case "remove_pkg":
		list, seen = &p.RemovePkgs, p.seenRemovePkgs
	case "install_pkg":
		list, seen = &p.InstallPkgs, p.seenInstallPkgs
	case "tool":
		list, seen = &p.Tools, p.seenTools
	case "installer":
		list, seen = &p.Installers, p.seenInstallers
	case "command":
		list, seen = &p.Commands, p.seenCommands
	case "ssh_key":
		list, seen = &p.SSHKeys, p.seenSSHKeys
	default:
		return
	}
	for _, part := range strings.Split(rawCSV, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; !exists {
			seen[trimmed] = struct{}{}
			*list = append(*list, trimmed)
		}
	}
}

// ParseManifest parses a single *.catalog manifest into key->values slices,
// supporting backslash line continuation and legacy COMMADNS typo compatibility.
func ParseManifest(text string) map[string][]string {
	fields := map[string][]string{
		"INCLUDES":             {},
		"NO_PASSWORD_COMMANDS": {},
		"REMOVE_PACKAGES":      {},
		"INSTALL_PACKAGES":     {},
		"TOOLS":                {},
		"INSTALLERS":           {},
		"COMMANDS":             {},
		"SSH_KEYS":             {},
	}

	accumulated := ""
	for _, rawLine := range strings.Split(text, "\n") {
		stripped := strings.TrimSpace(rawLine)
		if stripped == "" || strings.HasPrefix(stripped, "#") {
			continue
		}
		if strings.HasSuffix(stripped, "\\") {
			accumulated += strings.TrimSuffix(stripped, "\\") + " "
			continue
		}
		fullLine := accumulated + stripped
		accumulated = ""

		eq := strings.IndexByte(fullLine, '=')
		if eq < 0 {
			continue
		}
		k := strings.TrimSpace(fullLine[:eq])
		v := strings.TrimSpace(fullLine[eq+1:])
		if k == "COMMADNS" {
			k = "COMMANDS"
		}
		if _, ok := fields[k]; ok {
			fields[k] = append(fields[k], v)
		}
	}
	if accumulated != "" {
		eq := strings.IndexByte(accumulated, '=')
		if eq >= 0 {
			k := strings.TrimSpace(accumulated[:eq])
			v := strings.TrimSpace(accumulated[eq+1:])
			if k == "COMMADNS" {
				k = "COMMANDS"
			}
			if _, ok := fields[k]; ok {
				fields[k] = append(fields[k], v)
			}
		}
	}
	return fields
}

// Resolve recursively loads catID and its INCLUDES into plan in parent-first order.
func Resolve(ctx context.Context, src *registry.Source, idx *Index, plan *TransactionPlan, catID string) error {
	catID = strings.TrimSpace(catID)
	if catID == "" {
		return nil
	}
	if _, seen := plan.seenCatalogs[catID]; seen {
		return nil
	}
	plan.seenCatalogs[catID] = struct{}{}

	relFile := "env/catalogs/" + catID + ".catalog"
	if idx != nil {
		if meta, ok := idx.Items[catID]; ok && meta.CatalogFile != "" {
			if strings.HasPrefix(meta.CatalogFile, "https://") || strings.HasPrefix(meta.CatalogFile, "http://") {
				relFile = meta.CatalogFile
			} else {
				relFile = "env/catalogs/" + meta.CatalogFile
			}
		}
	}

	data, err := src.FetchBytes(ctx, relFile)
	if err != nil {
		return fmt.Errorf("존재하지 않는 카탈로그이거나 매니페스트를 불러올 수 없습니다: '%s' (%s, %w)", catID, relFile, err)
	}

	fields := ParseManifest(string(data))
	for _, incCSV := range fields["INCLUDES"] {
		for _, incID := range strings.Split(incCSV, ",") {
			incClean := strings.TrimSpace(incID)
			if incClean != "" {
				if err := Resolve(ctx, src, idx, plan, incClean); err != nil {
					return err
				}
			}
		}
	}

	plan.Catalogs = append(plan.Catalogs, catID)
	plan.AddItems("sudoers", strings.Join(fields["NO_PASSWORD_COMMANDS"], ","))
	plan.AddItems("remove_pkg", strings.Join(fields["REMOVE_PACKAGES"], ","))
	plan.AddItems("install_pkg", strings.Join(fields["INSTALL_PACKAGES"], ","))
	plan.AddItems("tool", strings.Join(fields["TOOLS"], ","))
	plan.AddItems("installer", strings.Join(fields["INSTALLERS"], ","))
	plan.AddItems("command", strings.Join(fields["COMMANDS"], ","))
	plan.AddItems("ssh_key", strings.Join(fields["SSH_KEYS"], ","))
	return nil
}
