// Package obs is subflux's /metrics registry: the platform series and the
// door every other owner's series registers through. It wraps
// github.com/cplieger/go/measure under another name so the two never collide at
// an import.
package obs

import (
	"net/http"
	"strconv"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/buildinfo"
	"github.com/cplieger/subflux/internal/errtext"
)

// Metric is the metrics library's collector, so a series another package
// declares with that library registers here.
type Metric = measure.Metric

// Metrics is the process's one registry; New builds it.
type Metrics struct {
	registry     *measure.Registry
	httpRequests *measure.LabeledCounter
	httpDuration *measure.Histogram
	panics       *measure.Counter
}

// New builds the registry, prefix subflux, with the platform series
// registered and build_info set. The library already exports
// process_start_time_seconds beside its other process series.
func New() *Metrics {
	m := &Metrics{
		registry:     measure.NewRegistry("subflux"),
		httpRequests: measure.NewLabeledCounter("http_requests_total", "HTTP requests by method, route and status code, and by the code of the gate that refused one.", measure.UnitCount, []string{"method", "route", "code", "refusal"}),
		httpDuration: measure.NewHistogram("http_request_duration_seconds", "HTTP request latency.", measure.UnitSeconds, measure.WithBuckets(measure.APIBuckets())),
		panics:       measure.NewCounter("panics_total", "HTTP handler panics recovered.", measure.UnitCount),
	}
	buildInfo := measure.NewInfo("build_info", "The running version.", []string{"version"})
	m.registry.MustRegister(m.httpRequests, m.httpDuration, m.panics, buildInfo)
	buildInfo.Set(buildinfo.Version())
	return m
}

// Register adds other owners' collectors in turn, stopping at the first
// error: a duplicate family, or one a collector captured at construction.
func (m *Metrics) Register(ms ...Metric) error {
	for _, c := range ms {
		if err := m.registry.Register(c); err != nil {
			return errtext.Errorf("could not register the metrics: %w", err)
		}
	}
	return nil
}

// Registry is the registry Handler serves.
func (m *Metrics) Registry() *measure.Registry { return m.registry }

// Handler serves the exposition.
func (m *Metrics) Handler() http.HandlerFunc { return m.registry.Handler() }

// RecordHTTP is httpserver.WithRecordRouteMetric's hook: the library bounds the
// method and route labels.
func (m *Metrics) RecordHTTP(r httpserver.RequestMetric) {
	measure.RecordHTTP(m.httpRequests, m.httpDuration, r.Latency, r.Method, r.Path, strconv.Itoa(r.Status), string(r.Refusal))
}

// RecordPanic counts one recovered handler panic.
func (m *Metrics) RecordPanic() { m.panics.Inc() }
