package mediawrite

import (
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/timing"
)

// NewSection is the post_processing section: what Deliver does to a downloaded
// subtitle before it writes it. At first that is the encoding alone, escaped letters
// included, and every other change of its text is asked for.
func NewSection() *settings.Section[timing.CleanOptions] {
	return &settings.Section[timing.CleanOptions]{Name: "post_processing", Default: func() timing.CleanOptions {
		return timing.CleanOptions{NormalizeUTF8: true}
	}}
}

// SetConfig replaces the post_processing section, which applies from the
// next Deliver.
func (w *Writer) SetConfig(c Config) { w.cfg.Store(&c) }
