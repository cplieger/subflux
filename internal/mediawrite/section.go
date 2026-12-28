package mediawrite

import (
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/timing"
)

// NewSection is the post_processing section: what Deliver does to a downloaded
// subtitle before it writes it.
func NewSection() *settings.Section[timing.CleanOptions] {
	return &settings.Section[timing.CleanOptions]{Name: "post_processing", Default: func() timing.CleanOptions {
		return timing.CleanOptions{StripTags: true, NormalizeUTF8: true, NormalizeLineEndings: true, CleanWhitespace: true, RemoveEmpty: true}
	}}
}

// SetConfig replaces the post_processing section, which applies from the
// next Deliver.
func (w *Writer) SetConfig(c Config) { w.cfg.Store(&c) }
