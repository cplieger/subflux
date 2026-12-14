package app

import (
	"context"
	"crypto/sha256"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// fakeCerts answers facts and counts its closes.
type fakeCerts struct {
	facts  httpserver.CertFacts
	closes atomic.Int32
}

func (f *fakeCerts) Facts() httpserver.CertFacts { return f.facts }

func (f *fakeCerts) Close() error {
	f.closes.Add(1)
	return nil
}

func TestTLSConditionsFromFacts(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	notAfter := time.Date(2035, 3, 1, 12, 0, 0, 0, time.UTC)
	since := time.Date(2034, 12, 1, 12, 0, 0, 0, time.UTC)
	fp := sha256.Sum256([]byte("root"))
	fake := &fakeCerts{facts: httpserver.CertFacts{RootNotAfter: notAfter, RootFingerprint: fp}}
	c := newTLSConditions(fake, st)
	codes := []status.ConditionCode{status.CodeTLSRootExpiring, status.CodeTLSReissueFailed, status.CodeTLSLeafFileUnwritten, status.CodeTLSCandidateRootInvalid}
	raised := func(t *testing.T, want status.ConditionCode) {
		t.Helper()
		for _, code := range codes {
			if got := hasCondition(st, code); got != (code == want) {
				t.Errorf("%s raised = %v, want %v", code, got, code == want)
			}
		}
	}
	t.Run("outside_every_window", func(t *testing.T) { raised(t, "") })

	fake.facts.RootFinalWindowSince = since
	c.report()
	t.Run("root_final_window", func(t *testing.T) {
		raised(t, status.CodeTLSRootExpiring)
		facts, _ := conditionFacts(st, status.CodeTLSRootExpiring)
		if at, ok := facts.Instant(status.FactNotAfterAt); !ok || !at.Equal(notAfter) {
			t.Errorf("not_after_at = %v, %v, want %v", at, ok, notAfter)
		}
		if got, ok := facts.Text(status.FactRootFingerprint); !ok || got != adminsock.FingerprintText(fp) {
			t.Errorf("root_fingerprint = %q, %v, want %q", got, ok, adminsock.FingerprintText(fp))
		}
	})

	for _, tc := range []struct {
		code status.ConditionCode
		set  func(*httpserver.CertFacts)
	}{
		{status.CodeTLSReissueFailed, func(f *httpserver.CertFacts) { f.ReissueFailedSince = since }},
		{status.CodeTLSLeafFileUnwritten, func(f *httpserver.CertFacts) { f.LeafFileUnwrittenSince = since }},
		{status.CodeTLSCandidateRootInvalid, func(f *httpserver.CertFacts) { f.CandidateInvalidSince = since }},
	} {
		fake.facts = httpserver.CertFacts{RootNotAfter: notAfter, RootFingerprint: fp}
		tc.set(&fake.facts)
		c.report()
		t.Run(string(tc.code), func(t *testing.T) { raised(t, tc.code) })
	}

	fake.facts = httpserver.CertFacts{RootNotAfter: notAfter, RootFingerprint: fp}
	c.report()
	t.Run("cleared", func(t *testing.T) { raised(t, "") })
}

func TestTLSConditionsCloseTheStoreAtTheEnd(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeCerts{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := newTLSConditions(fake, st).run(ctx); err != nil || fake.closes.Load() != 1 {
		t.Errorf("run at ctx end = %v with %d closes, want nil and 1", err, fake.closes.Load())
	}
}

// TestRootExpiryMetric reads the gauge over a booted root, which the store
// creates valid for ten years.
func TestRootExpiryMetric(t *testing.T) {
	var gather func(context.Context) ([]measure.Family, error)
	boot(t, "", func(c *Config) {
		c.Gather = func(g func(context.Context) ([]measure.Family, error)) { gather = g }
	})
	fams, err := gather(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f, ok := measure.Find(fams, "subflux_tls_root_expiry_seconds")
	if !ok || len(f.Samples) != 1 {
		t.Fatalf("subflux_tls_root_expiry_seconds = %+v, %v, want one sample", f, ok)
	}
	const day = 24 * 60 * 60
	if v := f.Samples[0].Value; v < 3649*day || v > 3651*day {
		t.Errorf("subflux_tls_root_expiry_seconds = %v, want between 3649 and 3651 days", v)
	}
}
