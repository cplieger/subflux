package syncsched

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/timing"
)

// TestRecordingSitesDeclared pins each family's declared values and
// verdictLabel's answer on every path, then records every origin, method,
// stage and class constant, since recording an undeclared value panics.
func TestRecordingSitesDeclared(t *testing.T) {
	m := newMetrics()
	methods := []string{"none", "reference", "audio"}
	for _, c := range []struct {
		name string
		got  map[string][]string
		want map[string][]string
	}{
		{"runs", m.runs.Declaration().Values, map[string][]string{
			"origin":  {"search", "proposal", "batch"},
			"method":  methods,
			"verdict": {"verified", "unverified", "different_cut", "failed", "canceled"},
		}},
		{"failures", m.failures.Declaration().Values, map[string][]string{"stage": {"open", "probe", "extract", "pcm", "panic"}}},
		{"seconds", m.seconds.Declaration().Values, map[string][]string{"method": methods}},
		{"depth", m.depth.Declaration().Values, map[string][]string{"class": {"interactive", "automatic", "batch"}}},
	} {
		if !maps.EqualFunc(c.got, c.want, slices.Equal) {
			t.Errorf("%s declares %v, want %v", c.name, c.got, c.want)
		}
	}
	failed := &result{failure: errors.New("probe failed")}
	verified := &result{verdict: timing.Verified}
	for _, c := range []struct {
		r    *result
		err  error
		want string
	}{
		{verified, nil, "verified"},
		{&result{verdict: timing.Unverified}, nil, "unverified"},
		{&result{}, fmt.Errorf("pass: %w", ErrDifferentCut), "different_cut"},
		{&result{}, context.Canceled, "canceled"},
		{&result{}, context.DeadlineExceeded, "canceled"},
		{&result{}, errors.New("open failed"), "failed"},
		{failed, nil, "failed"},
	} {
		if got := verdictLabel(c.r, c.err); got != c.want {
			t.Errorf("verdictLabel(%+v, %v) = %q, want %q", c.r, c.err, got, c.want)
		}
	}
	for _, o := range []origin{originSearch, originProposal, originBatch} {
		for method := range methodLabels {
			r := &result{verdict: timing.Verified}
			r.fit.Method = timing.Method(method)
			m.ran(o, r, nil, time.Second)
			m.ran(o, failed, nil, time.Second)
		}
	}
	for _, s := range []stage{stageOpen, stageProbe, stageExtract, stagePCM, stagePanic} {
		m.failures.Inc(string(s))
	}
	for c := classInteractive; c <= classBatch; c++ {
		m.depth.Set(1, classNames[c])
	}
}
