package search

import (
	"fmt"
	"maps"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/rank"
)

// Config is the search section. A fit in it is never rank.Conflict, which no
// run takes.
type Config struct {
	// TargetMinFit replaces MinFit for its language. One for a language nobody
	// wants has no effect.
	TargetMinFit map[language.Tag]rank.Fit `json:"min_fit_by_target"`
	// ScanDelayMs spaces each provider's Automatic calls.
	ScanDelayMs ScanDelay `json:"scan_delay_ms"`
	// Upgrades is whether a run that no person asked for replaces a subtitle by a better
	// one. The file of an earlier video that does not fit the one there now is replaced
	// either way.
	Upgrades bool `json:"upgrades"`
	// UpgradeWindowDays is how long after a delivery a better fit replaces
	// it; 0 turns fit upgrades off.
	UpgradeWindowDays UpgradeWindow `json:"upgrade_window_days"`
	// LongestWaitDays is how long a site that has had nothing again and again is left
	// alone at most.
	LongestWaitDays WaitDays `json:"longest_wait_days"`
	MinFit          rank.Fit `json:"min_fit"`
}

const (
	fieldMinFit       = "min_fit"
	fieldTargetMinFit = "min_fit_by_target"

	maxTargetFits = 64
)

// ScanDelay is from 5 seconds to 10 minutes, in milliseconds.
type ScanDelay int64

// Range is what the API's document and a save hold it to.
func (ScanDelay) Range() (lo, hi int64) { return 5_000, 600_000 }

// UpgradeWindow is up to a year, in days.
type UpgradeWindow int

// Range is ScanDelay's.
func (UpgradeWindow) Range() (lo, hi int64) { return 0, 365 }

// WaitDays is from a day to a year, in days.
type WaitDays int

// Range is ScanDelay's.
func (WaitDays) Range() (lo, hi int64) { return 1, 365 }

// NewSection is the search section.
func NewSection() *settings.Section[Config] {
	return &settings.Section[Config]{
		Name: "search",
		Default: func() Config {
			return Config{MinFit: rank.Other, TargetMinFit: map[language.Tag]rank.Fit{}, Upgrades: true, UpgradeWindowDays: 7, LongestWaitDays: 90, ScanDelayMs: 5_000}
		},
		Check: checkConfig,
	}
}

func checkConfig(f settings.Findings, c Config) {
	if !validFit(c.MinFit) {
		f.Refuse(fieldMinFit, errcode.FieldEnum, fieldMinFit)
	}
	if len(c.TargetMinFit) > maxTargetFits {
		f.RefuseRange(fieldTargetMinFit, errcode.Range{Max: new(int64(maxTargetFits)), Of: errcode.RangeItems}, fieldTargetMinFit)
	}
	for tag, fit := range c.TargetMinFit {
		if at := fmt.Sprintf("%s[%s]", fieldTargetMinFit, tag); tag == (language.Tag{}) || !validFit(fit) {
			f.Refuse(at, errcode.FieldEnum, at)
		}
	}
}

// Equal reports whether c and o are the same.
func (c *Config) Equal(o *Config) bool {
	return c.MinFit == o.MinFit && c.Upgrades == o.Upgrades && c.UpgradeWindowDays == o.UpgradeWindowDays && c.LongestWaitDays == o.LongestWaitDays && c.ScanDelayMs == o.ScanDelayMs && maps.Equal(c.TargetMinFit, o.TargetMinFit)
}

// LongestWait is how long a site is left alone at most. It ends an hour early, as newMax
// does.
func (e *Engine) LongestWait() time.Duration {
	return time.Duration(e.cfg.LongestWaitDays)*24*time.Hour - time.Hour
}

func (c *Config) scanDelay() time.Duration { return time.Duration(c.ScanDelayMs) * time.Millisecond }

func validFit(f rank.Fit) bool { return f >= rank.Other && f <= rank.Exact }
