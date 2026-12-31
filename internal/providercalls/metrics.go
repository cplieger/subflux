package providercalls

import (
	"context"
	"errors"

	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/status"
)

var healthNames = [...]string{status.OK: "ok", status.Degraded: "degraded", status.Disabled: "disabled"}

// The calls series' result label besides the failure kinds, from result.
const (
	resultOK       = "ok"
	resultSkipped  = "skipped"
	resultBackoff  = "backoff"
	resultDisabled = "disabled"
	resultReleased = "released"
	resultCanceled = "canceled"
	resultError    = "error"
)

// results are the result label's declared values: a record outside them
// panics, so result maps every error onto them.
var results = func() []string {
	r := []string{resultOK}
	for k := provider.Auth; k <= provider.NotFound; k++ {
		r = append(r, k.String())
	}
	return append(r, resultSkipped, resultBackoff, resultDisabled, resultReleased, resultCanceled, resultError)
}()

type funnelMetrics struct {
	calls   *measure.LabeledCounter
	seconds *measure.LabeledHistogram
	health  *measure.StateSet
	saves   *measure.LabeledCounter
}

// The saves series' by and result labels.
const (
	bySearch   = "search"
	byPerson   = "person"
	saveDone   = "saved"
	saveFailed = "failed"
)

func newFunnelMetrics() *funnelMetrics {
	const id, op = "provider", "op"
	return &funnelMetrics{
		calls: measure.NewLabeledCounter("provider_calls_total", "Provider calls by op and result.", measure.UnitCount, []string{id, op, "result"},
			measure.WithValues(op, opNames[Search:]...), measure.WithValues("result", results...)),
		seconds: measure.NewLabeledHistogram("provider_call_duration_seconds", "Time a provider call ran, after admission.", measure.UnitSeconds, []string{id, op}, measure.WithBuckets(measure.APIBuckets()), measure.WithValues(op, opNames[Search:]...)),
		health:  measure.NewStateSet("provider_health", "1 for the provider's current health, 0 for the others.", []string{id, "health"}, healthNames[status.OK:]),
		saves: measure.NewLabeledCounter("subtitle_saves_total", "Subtitles of a provider that were saved beside a video or failed to be, by who asked for them.", measure.UnitCount, []string{id, "by", "result"},
			measure.WithValues("by", bySearch, byPerson), measure.WithValues("result", saveDone, saveFailed)),
	}
}

// Collectors are the funnel's series, for app to register through obs.
func (f *Funnel) Collectors() []measure.Metric {
	return []measure.Metric{f.metrics.calls, f.metrics.seconds, f.metrics.health, f.metrics.saves}
}

// seed serves every op and result of a provider the funnel first sees at 0,
// since the provider label is not declared and so seeds nothing on its own.
func (m *funnelMetrics) seed(id provider.ProviderID) {
	for _, o := range opNames[Search:] {
		m.seconds.Seed(string(id), o)
		for _, r := range results {
			m.calls.Add(0, string(id), o, r)
		}
	}
	for _, by := range []string{bySearch, byPerson} {
		m.saves.Add(0, string(id), by, saveDone)
		m.saves.Add(0, string(id), by, saveFailed)
	}
}

// Saved counts a subtitle of b's provider that a person or a search by itself wanted
// saved, and err is what kept it from being.
func (b *Binding) Saved(person bool, err error) {
	by, result := bySearch, saveDone
	if person {
		by = byPerson
	}
	if err != nil {
		result = saveFailed
	}
	b.f.metrics.saves.Inc(string(b.p.id), by, result)
}

func (m *funnelMetrics) count(id provider.ProviderID, op Op, err error) {
	m.calls.Inc(string(id), op.String(), result(err))
}

func (m *funnelMetrics) setHealth(id provider.ProviderID, h status.Health) {
	m.health.Set(healthNames[h], string(id))
}

// result is a call's result label, one of results.
func result(err error) string {
	var (
		fail    *provider.Failure
		skipped *provider.Skipped
		backoff *BackoffError
	)
	switch {
	case err == nil:
		return resultOK
	case errors.As(err, &fail):
		if fail.Kind >= provider.Auth && fail.Kind <= provider.NotFound {
			return fail.Kind.String()
		}
		return resultError
	case errors.As(err, &skipped):
		return resultSkipped
	case errors.As(err, &backoff):
		return resultBackoff
	case errors.Is(err, ErrCredentialDisabled):
		return resultDisabled
	case errors.Is(err, ErrReleased):
		return resultReleased
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return resultCanceled
	}
	return resultError
}
