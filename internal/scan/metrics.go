package scan

import (
	"time"

	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// metrics are a Scanner's series. Their names carry no subflux_ prefix:
// obs's registry adds it.
type metrics struct {
	lastComplete  *measure.LabeledGauge
	reachable     *measure.LabeledGauge
	scans         *measure.LabeledCounter
	wholeInterval *measure.Gauge
}

func newMetrics() metrics {
	return metrics{
		lastComplete: measure.NewLabeledGauge("scan_last_complete_timestamp_seconds",
			"End of the source's latest complete whole pass, or its loop's start before one.", measure.UnitSeconds, []string{"source"}),
		reachable: measure.NewLabeledGauge("source_reachable",
			"1 when the source's latest tick reached its API, 0 when it failed to.", measure.UnitCount, []string{"id"}),
		scans:         measure.NewLabeledCounter("scans_total", "Whole passes of the source that completed.", measure.UnitCount, []string{"source"}),
		wholeInterval: measure.NewGauge("scan_whole_interval_seconds", "The scan section's whole_interval.", measure.UnitSeconds),
	}
}

// Collectors declares scan_last_complete_timestamp_seconds{source}, the end
// of each source's latest complete whole pass, seeded with its loop's start
// and deleted when Reload removes the source, and
// source_reachable{id}, which markReach sets, and scans_total{source}, and
// scan_whole_interval_seconds; app registers them through obs.
func (s *Scanner) Collectors() []measure.Metric {
	return []measure.Metric{s.metrics.lastComplete, s.metrics.reachable, s.metrics.scans, s.metrics.wholeInterval}
}

// mark sets src's latest complete pass, or its loop's start, to at, and counts scans more.
func (m metrics) mark(src media.SourceID, at time.Time, scans int64) {
	m.lastComplete.Set(float64(at.UnixMilli())/1e3, string(src))
	m.scans.Add(scans, string(src))
}

// reach sets whether src's latest tick reached its API.
func (m metrics) reach(src media.SourceID, reached bool) {
	v := 0.0
	if reached {
		v = 1
	}
	m.reachable.Set(v, string(src))
}

func (m metrics) forget(src media.SourceID) {
	m.lastComplete.Delete(string(src))
	m.reachable.Delete(string(src))
	m.scans.Delete(string(src))
}

func (m metrics) interval(sched mediasource.Schedule) { m.wholeInterval.Set(sched.Whole.Seconds()) }
