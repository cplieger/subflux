package app

import (
	"context"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/status"
)

// tlsRecheck is how often the certificate conditions re-read the store's
// facts. The store renews and re-issues on its own and tells the app
// nothing, so only the conditions lag, by at most this.
const tlsRecheck = 10 * time.Second

// certStore is the part of *httpserver.Certs the conditions read.
type certStore interface {
	Facts() httpserver.CertFacts
	Close() error
}

var _ certStore = (*httpserver.Certs)(nil)

// tlsConditions raises tls_root_expiring, tls_reissue_failed,
// tls_leaf_file_unwritten and tls_candidate_root_invalid from the
// certificate store's facts.
type tlsConditions struct {
	certs  certStore
	alerts *status.Store
}

// newTLSConditions reports the store's conditions once, so they hold from
// the first scrape.
func newTLSConditions(certs certStore, alerts *status.Store) *tlsConditions {
	c := &tlsConditions{certs: certs, alerts: alerts}
	c.report()
	return c
}

func (c *tlsConditions) report() {
	f := c.certs.Facts()
	expiring := !f.RootFinalWindowSince.IsZero()
	var root health.Facts
	if expiring {
		root.SetInstant(status.FactNotAfterAt, f.RootNotAfter)
		root.SetText(status.FactRootFingerprint, health.Text(adminsock.FingerprintText(f.RootFingerprint)))
	}
	c.alerts.Report(status.CodeTLSRootExpiring, "", expiring, root)
	c.alerts.Report(status.CodeTLSReissueFailed, "", !f.ReissueFailedSince.IsZero(), nil)
	c.alerts.Report(status.CodeTLSLeafFileUnwritten, "", !f.LeafFileUnwrittenSince.IsZero(), nil)
	c.alerts.Report(status.CodeTLSCandidateRootInvalid, "", !f.CandidateInvalidSince.IsZero(), nil)
}

// run re-reports the conditions every tlsRecheck until ctx ends, then closes
// the store; serve closes it itself only when it fails before run starts.
func (c *tlsConditions) run(ctx context.Context) error {
	t := time.NewTicker(tlsRecheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return c.certs.Close()
		case <-t.C:
			c.report()
		}
	}
}
