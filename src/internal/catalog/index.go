package catalog

import (
	"context"
	"fmt"
	"strings"

	"github.com/parkjunhong/sciectl/src/internal/registry"
)

// Meta describes a single catalog entry in env/catalogs/catalogs.ini.
type Meta struct {
	ID          string
	Title       string
	Description string
	CatalogFile string
}

// Index preserves section order from catalogs.ini alongside fast ID lookup.
type Index struct {
	Order []string
	Items map[string]*Meta
}

// LoadIndex fetches and parses env/catalogs/catalogs.ini from the registry source.
func LoadIndex(ctx context.Context, src *registry.Source) (*Index, error) {
	data, err := src.FetchBytes(ctx, "env/catalogs/catalogs.ini")
	if err != nil {
		return nil, fmt.Errorf("카탈로그 인덱스 파일(env/catalogs/catalogs.ini)을 불러올 수 없습니다: %w", err)
	}
	return ParseIndex(string(data)), nil
}

// ParseIndex parses catalogs.ini text while preserving section order.
func ParseIndex(text string) *Index {
	idx := &Index{
		Order: make([]string, 0, 16),
		Items: make(map[string]*Meta, 16),
	}
	curSec := ""
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			curSec = strings.TrimSpace(line[1 : len(line)-1])
			if curSec == "" {
				continue
			}
			if _, exists := idx.Items[curSec]; !exists {
				idx.Order = append(idx.Order, curSec)
				idx.Items[curSec] = &Meta{ID: curSec}
			}
			continue
		}
		if curSec == "" {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		meta := idx.Items[curSec]
		switch key {
		case "title":
			meta.Title = val
		case "description":
			meta.Description = val
		case "catalog_file", "catalog_url":
			meta.CatalogFile = val
		}
	}
	return idx
}

// List returns catalog metadata in catalogs.ini declaration order.
func (idx *Index) List() []*Meta {
	if idx == nil {
		return nil
	}
	out := make([]*Meta, 0, len(idx.Order))
	for _, id := range idx.Order {
		if m, ok := idx.Items[id]; ok {
			out = append(out, m)
		}
	}
	return out
}
