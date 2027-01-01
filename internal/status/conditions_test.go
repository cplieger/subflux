package status

import (
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/health/v2/healthtest"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/sqlitestore"
)

func failed(n float64) health.Facts {
	var f health.Facts
	f.SetNumber(FactWaitingCount, n)
	return f
}

func active(s *Store) map[condKey]health.Condition {
	conds, _ := s.Conditions()
	out := map[condKey]health.Condition{}
	for _, c := range conds {
		out[condKey{ConditionCode(c.Code), c.ID}] = c
	}
	return out
}

func TestCodes(t *testing.T) {
	if err := Codes.Validate(); err != nil {
		t.Fatal(err)
	}
}

// TestReadingFacts pins which facts move while their condition stands.
func TestReadingFacts(t *testing.T) {
	var got []string
	for _, c := range Codes {
		for _, f := range c.Facts {
			if f.Reading && !slices.Contains(sqlitestore.ConditionCodes().Names(), c.Name) {
				got = append(got, c.Name+"/"+f.Name)
			}
		}
	}
	want := []string{
		"pending_writes/waiting_count", "pending_writes/removed_root_count",
		"provider_data/refreshed_at", "source/other_count", "series_order/other_count", "media_folder/other_count",
	}
	if !slices.Equal(got, want) {
		t.Errorf("reading facts = %v, want %v", got, want)
	}
}

// sample is one condition per code, with every fact its code declares.
func sample(c *health.Code) (id string, facts health.Facts) {
	if c.Subject != "" {
		id = "x"
	}
	for _, f := range c.Facts {
		switch f.Kind {
		case health.FactNumber:
			facts.SetNumber(f.Name, 2)
		case health.FactInstant:
			facts.SetInstant(f.Name, time.Unix(1_700_000_000, 0))
		case health.FactText:
			v := "src"
			if len(f.Values) > 0 {
				v = f.Values[0]
			}
			facts.SetText(f.Name, health.Text(v))
		}
	}
	return id, facts
}

func TestReportEveryCode(t *testing.T) {
	for i := range Codes {
		c := &Codes[i]
		t.Run(c.Name, func(t *testing.T) {
			rec := capture.Default(t)
			s := newStore()
			id, facts := sample(c)
			s.Report(ConditionCode(c.Name), id, true, facts)
			got, ok := active(s)[condKey{ConditionCode(c.Name), id}]
			if !ok {
				t.Fatalf("conditions %v; want %s raised", active(s), c.Name)
			}
			if err := Codes.Check(got); err != nil {
				t.Error(err)
			}
			if n := rec.CountLevel(slog.LevelError, ""); n != 0 {
				t.Errorf("logged %q, want no ERROR", rec.Messages())
			}
			s.Report(ConditionCode(c.Name), id, false, nil)
			if len(active(s)) != 0 {
				t.Errorf("%s still active after its clear", c.Name)
			}
		})
	}
}

func TestReportKeepsSince(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newStore()
		const n = 500
		for i := range n {
			s.Report(CodeMediaRoot, fmt.Sprint(i), true, nil)
		}
		first := active(s)[condKey{CodeMediaRoot, "0"}].Since
		time.Sleep(time.Hour)
		for range 3 {
			s.Report(CodePendingWrites, "", true, failed(1))
			s.Report(CodePendingWrites, "", true, failed(2))
			for i := range n {
				s.Report(CodeMediaRoot, fmt.Sprint(i), true, nil)
			}
		}
		got := active(s)
		if len(got) != n+1 {
			t.Fatalf("%d conditions after re-asserts, want %d", len(got), n+1)
		}
		if c := got[condKey{CodeMediaRoot, "0"}]; !c.Since.Equal(first) {
			t.Errorf("re-asserted condition since %v; want %v kept", c.Since, first)
		}
		if v, _ := got[condKey{CodePendingWrites, ""}].Facts.Number(FactWaitingCount); v != 2 {
			t.Errorf("waiting_count %v, want the newest facts", v)
		}
		s.Report(CodeMediaRoot, "7", false, nil)
		if _, ok := active(s)[condKey{CodeMediaRoot, "7"}]; ok || len(active(s)) != n {
			t.Errorf("clearing one left %d conditions; want %d", len(active(s)), n)
		}
	})
}

func TestConfigureDropsLaterRaise(t *testing.T) {
	t.Run("a configured subject drops its other ids", func(t *testing.T) {
		s := newStore()
		s.Report(CodeProvider, "keep", true, nil)
		s.Report(CodeProviderData, "gone", true, nil)
		s.Report(CodeSource, "sonarr", true, nil)
		s.Configure(SubjectProvider, []string{"keep", "keep"})
		got := active(s)
		if _, ok := got[condKey{CodeProviderData, "gone"}]; ok {
			t.Error("an id outside the configured set survived Configure")
		}
		if _, ok := got[condKey{CodeProvider, "keep"}]; !ok {
			t.Error("a configured id was cleared")
		}
		s.Report(CodeProvider, "gone", true, nil)
		if _, ok := active(s)[condKey{CodeProvider, "gone"}]; ok {
			t.Error("a later raise outside the configured set was kept")
		}
		s.Report(CodeSource, "radarr", true, nil)
		if len(active(s)) != 3 {
			t.Errorf("conditions %v; a subject never configured must accept any id", active(s))
		}
		if _, configured := s.Conditions(); !slices.Equal(configured[string(SubjectProvider)], []string{"keep"}) || len(configured) != 1 {
			t.Errorf("configured %v, want provider [keep] alone", configured)
		}
	})
	faults := []struct {
		name string
		act  func(*Store)
	}{
		{"configuring an unknown subject", func(s *Store) { s.Configure("bogus", nil) }},
		{"configuring no subject", func(s *Store) { s.Configure("", nil) }},
		{"reporting an unknown code", func(s *Store) { s.Report("bogus", "", true, nil) }},
		{"reporting an id on a code with no subject", func(s *Store) { s.Report(CodeJobRecords, "x", true, nil) }},
		{"reporting no id on a code with a subject", func(s *Store) { s.Report(CodeSource, "", true, nil) }},
	}
	for _, f := range faults {
		t.Run(f.name, func(t *testing.T) {
			rec := capture.Default(t)
			s := newStore()
			s.Report(CodeJobRecords, "", true, nil)
			s.Report(CodeProvider, "gone", true, nil)
			before, seq := s.Snapshot()
			f.act(s)
			after, seq2 := s.Snapshot()
			if seq2 != seq || len(after.Conditions) != len(before.Conditions) {
				t.Errorf("a fault changed the store: seq %d to %d, conditions %v to %v", seq, seq2, before.Conditions, after.Conditions)
			}
			if rec.CountLevel(slog.LevelError, "") != 1 {
				t.Errorf("logged %q, want one ERROR", rec.Messages())
			}
		})
	}
}

func TestConditionsAreCopies(t *testing.T) {
	s := newStore()
	s.Configure(SubjectSource, []string{"tv"})
	s.Report(CodePendingWrites, "", true, failed(1))
	conds, configured := s.Conditions()
	conds[0].Facts.SetNumber(FactWaitingCount, 9)
	configured[string(SubjectSource)][0] = "movies"
	again, configuredAgain := s.Conditions()
	if v, _ := again[0].Facts.Number(FactWaitingCount); v != 1 || configuredAgain[string(SubjectSource)][0] != "tv" {
		t.Errorf("a caller's edit reached the store: waiting_count %v, configured %v", v, configuredAgain)
	}
}

func TestCodesHoldHTTPServerConditions(t *testing.T) {
	for _, c := range httpserver.ConditionCodes() {
		i := slices.IndexFunc(Codes, func(o health.Code) bool { return o.Name == c.Name })
		if i < 0 || Codes[i].Subject != c.Subject || Codes[i].Level != c.Level {
			t.Errorf("Codes lacks httpserver's %s as declared", c.Name)
		}
	}
	for _, code := range []ConditionCode{CodeTLSRootExpiring, CodeTLSReissueFailed, CodeTLSLeafFileUnwritten, CodeTLSCandidateRootInvalid} {
		if codeOf(code) == nil {
			t.Errorf("%s is not in Codes", code)
		}
	}
	if c := codeOf(CodeTLSRootExpiring); c != nil && !slices.EqualFunc(c.Facts, []string{FactNotAfterAt, FactRootFingerprint}, func(f health.FactSpec, n string) bool { return f.Name == n }) {
		t.Errorf("tls_root_expiring's facts %v, want %s and %s", c.Facts, FactNotAfterAt, FactRootFingerprint)
	}
}

// TestTake: what a library says takes the place of what it said before, and of no other's. A
// reading that moves is there and wakes nobody.
func TestTake(t *testing.T) {
	s := newStore()
	s.Report(CodeJobRecords, "", true, nil)
	low := func(free float64) []health.Condition {
		c := health.Condition{Code: sqlitestore.CondDiskLow, ID: "subflux", Level: health.LevelWarning, Since: time.Now()}
		c.Facts.SetNumber("disk_free_bytes", free)
		return []health.Condition{c}
	}
	moved := func(what string, want bool, conditions int, act func()) {
		t.Helper()
		_, before := s.Snapshot()
		act()
		if _, after := s.Snapshot(); (after != before) != want || len(active(s)) != conditions {
			t.Errorf("%s: told %v, %d conditions; want %v, %d", what, after != before, len(active(s)), want, conditions)
		}
	}
	codes := sqlitestore.ConditionCodes()
	moved("it begins", true, 2, func() { s.Take(codes, low(10)) })
	moved("its reading moves", false, 2, func() { s.Take(codes, low(5)) })
	if n, _ := active(s)[condKey{sqlitestore.CondDiskLow, "subflux"}].Facts.Number("disk_free_bytes"); n != 5 {
		t.Errorf("the reading is %v, want the newest", n)
	}
	moved("nobody can ask", false, 2, func() { s.Take(codes, nil, sqlitestore.CondDiskLow) })
	moved("it ends", true, 1, func() { s.Take(codes, nil) })
}

func TestEachCodeHasASentence(t *testing.T) { healthtest.CheckDetail(t, Codes, Detail) }
