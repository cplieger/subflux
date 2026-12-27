// Package backup is the backup settings section and the schedule of the state
// store's backups, one every night.
package backup

import (
	"path/filepath"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/subflux/internal/formschema"
	"go.yaml.in/yaml/v4"
)

// SectionKey is the backup section's key in config.yaml.
const SectionKey = "backup"

const (
	fieldEnabled = "enabled"
	fieldHour    = "hour"
	fieldKeep    = "keep"
	fieldPath    = "path"
)

// Schema is the backup section's form.
var Schema = formschema.Schema{Fields: []formschema.Field{
	{
		Key: fieldEnabled, Label: "Nightly backups", Kind: formschema.Bool, Default: "true",
		Help: "Make a backup of the database every night.",
	},
	{
		Key: fieldHour, Label: "Hour", Kind: formschema.Int, Default: "2", Min: 0, Max: 23,
		Help: "The hour of the night, from 0 to 23, in the time zone of the container. One that was missed is made after the next start.",
	},
	{
		Key: fieldKeep, Label: "Backups kept", Kind: formschema.Int, Default: "7", Min: 1, Max: 365,
		Help: "How many nightly backups to keep. The oldest beyond it are deleted.",
	},
	{
		Key: fieldPath, Label: "Backup folder", Kind: formschema.String,
		Help: "An absolute folder that is there already, such as a network share. Empty for the folder backups beside the database's own.",
	},
}}

// Config is the backup section. Its zero value is disabled.
type Config struct {
	// Path is the folder a person has chosen, "" for the store's own.
	Path       string
	Hour, Keep int
	Enabled    bool
}

// ParseConfig decodes the backup section, n being its node or nil when
// absent, reporting each error at backup.<key>. storeDir is the
// folder of the live database, which holds nothing else, so the path lies outside it.
func ParseConfig(n *yaml.Node, storeDir string) (Config, []formschema.FieldError) {
	vals, errs := Schema.Decode(n)
	if len(errs) > 0 {
		return Config{}, formschema.Prefix(SectionKey, errs)
	}
	c := Config{Enabled: vals.Bool(fieldEnabled), Hour: int(vals.Int(fieldHour)), Keep: int(vals.Int(fieldKeep)), Path: vals.String(fieldPath)}
	switch {
	case c.Path == "":
	case !filepath.IsAbs(c.Path) || filepath.Clean(c.Path) != c.Path:
		errs = append(errs, formschema.FieldError{Path: fieldPath, Code: errcode.FieldMalformed, Message: "must be an absolute folder with no trailing slash, . or .. part"})
	case within(storeDir, c.Path):
		errs = append(errs, formschema.FieldError{Path: fieldPath, Code: errcode.FieldMalformed, Message: "must be outside the database's own folder"})
	}
	if len(errs) > 0 {
		return Config{}, formschema.Prefix(SectionKey, errs)
	}
	return c, nil
}

// within reports whether path is dir or lies in it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}
