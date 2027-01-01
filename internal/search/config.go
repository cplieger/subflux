package search

import (
	"fmt"
	"maps"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/number"
	"github.com/cplieger/subflux/internal/rank"
)

// Config is the search section. A fit in it is never rank.Conflict, which no
// run takes.
type Config struct {
	// TargetMinFit replaces MinFit for its language. One for a language nobody
	// wants has no effect.
	TargetMinFit map[language.Tag]rank.Fit `json:"min_fit_by_target"`
	// ScanDelayMs spaces each provider's Automatic calls.
	ScanDelayMs number.Ms `json:"scan_delay_ms"`
	// Upgrades is whether a run that no person asked for replaces a subtitle by a better
	// one. The file of an earlier video that does not fit the one there now is replaced
	// either way.
	Upgrades bool `json:"upgrades"`
	// UpgradeWindowDays is how long after a delivery a better fit replaces
	// it; 0 turns fit upgrades off.
	UpgradeWindowDays number.Count `json:"upgrade_window_days"`
	// LongestWaitDays is how long a site that has had nothing again and again is left
	// alone at most.
	LongestWaitDays number.Count `json:"longest_wait_days"`
	MinFit          rank.Fit     `json:"min_fit"`
}

const (
	fieldMinFit       = "min_fit"
	fieldTargetMinFit = "min_fit_by_target"

	maxTargetFits        = 64
	maxUpgradeWindowDays = 365
	maxLongestWaitDays   = 365
	minScanDelay         = 5 * time.Second
	maxScanDelay         = 10 * time.Minute
)

// NewSection is the search section.
func NewSection() *settings.Section[Config] {
	return &settings.Section[Config]{
		Name: "search",
		Default: func() Config {
			return Config{MinFit: rank.Other, TargetMinFit: map[language.Tag]rank.Fit{}, Upgrades: true, UpgradeWindowDays: 7, LongestWaitDays: 90, ScanDelayMs: number.Of(minScanDelay)}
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
	inRange(f, "upgrade_window_days", int64(c.UpgradeWindowDays), 0, maxUpgradeWindowDays)
	inRange(f, "longest_wait_days", int64(c.LongestWaitDays), 1, maxLongestWaitDays)
	inRange(f, "scan_delay_ms", int64(c.ScanDelayMs), minScanDelay.Milliseconds(), maxScanDelay.Milliseconds())
}

func inRange(f settings.Findings, path string, n, low, high int64) {
	if n < low || n > high {
		f.RefuseRange(path, errcode.Range{Min: &low, Max: &high, Of: errcode.RangeValue}, path)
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

func (c *Config) scanDelay() time.Duration { return c.ScanDelayMs.Duration() }

func validFit(f rank.Fit) bool { return f >= rank.Other && f <= rank.Exact }
