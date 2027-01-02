package scan

import (
	"sync"
	"time"

	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// metrics are a Scanner's series. Their names carry no subflux_ prefix:
// obs's registry adds it.
type metrics struct {
	lastSuccess *measure.LabeledGauge
	deadline    *measure.LabeledGauge
	reachable   *measure.LabeledGauge
	scans       *measure.LabeledCounter

	mu    sync.Mutex
	sched mediasource.Schedule
	// from is the end of each source's latest complete whole pass, or its loop's start before one.
	from map[media.SourceID]time.Time
}

func newMetrics() *metrics {
	bySource := []string{"source"}
	return &metrics{
		lastSuccess: measure.NewLabeledGauge("scan_last_success_timestamp_seconds",
			"End of the source's latest complete whole pass, 0 before one, in Unix seconds.", measure.UnitSeconds, bySource),
		deadline: measure.NewLabeledGauge("scan_deadline_timestamp_seconds",
			"By when the source's next whole pass has to have completed, two intervals after the last one or else its loop's first start, in Unix seconds.", measure.UnitSeconds, bySource),
		reachable: measure.NewLabeledGauge("source_reachable",
			"1 when the source's latest tick reached its API, 0 when it failed to.", measure.UnitCount, bySource),
		scans: measure.NewLabeledCounter("scans_total", "Whole passes of the source that completed.", measure.UnitCount, bySource),
		from:  map[media.SourceID]time.Time{},
	}
}

// Collectors are the series of the scans, for app to register through obs.
func (s *Scanner) Collectors() []measure.Metric {
	return []measure.Metric{s.metrics.lastSuccess, s.metrics.deadline, s.metrics.reachable, s.metrics.scans}
}

func unix(at time.Time) float64 { return float64(at.UnixMilli()) / 1e3 }

// begun seeds the series of src, whose loop has started at at and whose last whole pass
// ended at last, zero for none. A restart moves no deadline.
func (m *metrics) begun(src media.SourceID, at, last time.Time) {
	success := 0.0
	if !last.IsZero() {
		success, at = unix(last), last
	}
	m.lastSuccess.Set(success, string(src))
	m.scans.Add(0, string(src))
	m.count(src, at)
}

// completed is for a whole pass of src that has ended well at at.
func (m *metrics) completed(src media.SourceID, at time.Time) {
	m.lastSuccess.Set(unix(at), string(src))
	m.scans.Inc(string(src))
	m.count(src, at)
}

// count has the deadline of src count from at. A pass that fails moves nothing, so that the
// alert also rings for a source whose every pass fails.
func (m *metrics) count(src media.SourceID, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.from[src] = at
	m.deadline.Set(unix(m.due(at)), string(src))
}

// due is by when the pass after the next has to begin, which the next has completed by then.
func (m *metrics) due(last time.Time) time.Time { return m.sched.Next(m.sched.Next(last)) }

// reach sets whether src's latest tick reached its API.
func (m *metrics) reach(src media.SourceID, reached bool) {
	v := 0.0
	if reached {
		v = 1
	}
	m.reachable.Set(v, string(src))
}

func (m *metrics) forget(src media.SourceID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.from, src)
	m.lastSuccess.Delete(string(src))
	m.deadline.Delete(string(src))
	m.reachable.Delete(string(src))
	m.scans.Delete(string(src))
}

// interval moves each deadline to the intervals of sched.
func (m *metrics) interval(sched mediasource.Schedule) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sched = sched
	for src, at := range m.from {
		m.deadline.Set(unix(m.due(at)), string(src))
	}
}
