package app

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// conditionMetrics is a registry serving st's condition family, as run
// wires it.
func conditionMetrics(t *testing.T, st *status.Store) *obs.Metrics {
	t.Helper()
	m := obs.New()
	if err := m.Register(obs.ConditionCollector(status.Codes, st.Conditions)); err != nil {
		t.Fatal(err)
	}
	return m
}

// conditionLines is the exposition's subflux_condition samples.
func conditionLines(m *obs.Metrics) []string {
	rec := httptest.NewRecorder()
	m.Handler()(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	var out []string
	for line := range strings.Lines(rec.Body.String()) {
		if strings.HasPrefix(line, "subflux_condition{") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

func TestConditionFamilyFollowsStatus(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	m := conditionMetrics(t, st)
	series := func(code status.ConditionCode, id string, on bool) string {
		v := "0"
		if on {
			v = "1"
		}
		return `subflux_condition{code="` + string(code) + `",id="` + id + `"} ` + v
	}
	shows := func(want ...string) {
		t.Helper()
		got := conditionLines(m)
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("subflux_condition lacks %s in %q", w, got)
			}
		}
	}
	unsubjected := 0
	for _, c := range status.Codes {
		if c.Subject == "" {
			unsubjected++
		}
	}
	if got := conditionLines(m); len(got) != unsubjected {
		t.Errorf("before any subject is configured: %q, want one series at 0 per code with no subject", got)
	}
	shows(series(status.CodeConfig, "", false), series(status.CodeStore, "", false))

	st.Configure(status.SubjectProvider, []string{"a", "b"})
	st.Report(status.CodeConfig, "", true, nil)
	st.Report(status.CodeProvider, "a", true, nil)
	shows(series(status.CodeConfig, "", true),
		series(status.CodeProvider, "a", true), series(status.CodeProvider, "b", false),
		series(status.CodeProviderData, "a", false), series(status.CodeProviderData, "b", false))

	st.Report(status.CodeProvider, "a", false, nil)
	shows(series(status.CodeProvider, "a", false))

	st.Configure(status.SubjectProvider, []string{"b"})
	if got := conditionLines(m); slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, `id="a"`) }) {
		t.Errorf("a removed provider's series stayed: %q", got)
	}
}

func TestConditionsMatchTheirCodes(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	var facts health.Facts
	facts.SetNumber(status.FactFailedCount, 2)
	st.Report(status.CodeStore, "", true, facts)
	st.Report(status.CodeMediaRoot, "3f2a9c1b", true, nil)
	conds, _ := st.Conditions()
	for _, c := range conds {
		if err := status.Codes.Check(c); err != nil {
			t.Error(err)
		}
	}
}
