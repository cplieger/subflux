// Package backup is the backup settings section and the schedule of the state
// store's backups, one every night.
package backup

import (
	"path/filepath"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/number"
)

// Config is the backup section. Its zero value is disabled.
type Config struct {
	// Path is the folder a person has chosen, "" for the store's own.
	Path string `json:"path"`
	// Hour is the hour of the night, in the time zone of the container.
	Hour number.Count `json:"hour"`
	// Keep is how many nightly backups stay.
	Keep    number.Count `json:"keep"`
	Enabled bool         `json:"enabled"`
}

const maxPath = 4096

// NewSection is the backup section. storeDir is the folder of the live
// database, which holds nothing else, so the path lies outside it.
func NewSection(storeDir string) *settings.Section[Config] {
	return &settings.Section[Config]{
		Name: "backup", Local: true,
		Default: func() Config { return Config{Enabled: true, Hour: 2, Keep: 7} },
		Check: func(f settings.Findings, c Config) {
			between(f, "hour", int(c.Hour), 0, 23)
			between(f, "keep", int(c.Keep), 1, 365)
			if c.Path != "" && (len(c.Path) > maxPath || !filepath.IsAbs(c.Path) || filepath.Clean(c.Path) != c.Path || within(storeDir, c.Path)) {
				f.Refuse("path", errcode.FieldMalformed, "path")
			}
		},
	}
}

func between(f settings.Findings, path string, n int, low, high int64) {
	if int64(n) < low || int64(n) > high {
		f.RefuseRange(path, errcode.Range{Min: &low, Max: &high, Of: errcode.RangeValue}, path)
	}
}

// within reports whether path is dir or lies in it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}
