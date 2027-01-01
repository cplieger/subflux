package providercalls

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
)

// Probe runs fn, a connection test of credential, Interactive in the provider's
// slots under the Test deadline. It is no binding: a disabled credential or a
// cooldown never refuses it, and it feeds no ladder, health or live pause; a
// live Search or Test pause refuses it with a *BackoffError, and its
// RateLimited answer pauses Test only, or every op when Failure.Whole is set. A
// pass resets the credential's ladder; when the stored record is credential's
// it is deleted first (cleared true), admitting live bindings of it at once. A
// failed fn, record read, delete or Verify returns its error.
func (f *Funnel) Probe(ctx context.Context, id provider.ProviderID, credential string, fn func(context.Context) error) (cleared bool, err error) {
	p := f.provider(id)
	defer func() { f.metrics.count(id, Test, err) }()
	if err := p.admitProbe(); err != nil {
		return false, err
	}
	if err := p.waitProbe(ctx); err != nil {
		return false, err
	}
	defer p.slots.release()
	if err := p.admitProbe(); err != nil {
		return false, err
	}
	if err := f.runOp(ctx, id, Test, fn); err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if fail := (*provider.Failure)(nil); errors.As(err, &fail) && fail.Kind == provider.RateLimited {
			ops := []Op{Test}
			if fail.Whole {
				// The site refused subflux's address, not the draft
				// credential.
				ops = []Op{Search, Fetch, Test}
			}
			p.mu.Lock()
			f.ratePause(p, fail, ops...)
			p.mu.Unlock()
		}
		return false, err
	}
	return f.probePassed(ctx, p, credential)
}

// waitProbe takes a slot, for which a test waits as long as for its answer.
func (p *providerState) waitProbe(ctx context.Context) error {
	wait, cancel := context.WithTimeout(ctx, Test.deadline())
	defer cancel()
	err := p.slots.acquire(wait, Interactive)
	if err != nil && ctx.Err() == nil {
		return &provider.Failure{Kind: provider.Transient, Cause: httpclient.CauseTimeout, Msg: errtext.Say("subflux is busy with other calls to this site")}
	}
	return err
}

func (p *providerState) admitProbe() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	until := p.paused[Search]
	if p.paused[Test].After(until) {
		until = p.paused[Test]
	}
	if until.After(time.Now()) {
		return &BackoffError{Provider: p.id, Until: until}
	}
	return nil
}

// Resume ends the waits subflux has set for id itself, after failures and after a
// refused credential, so the next search asks it again. A pause the site asked for
// stays, and so does a credential it has refused three times.
func (f *Funnel) Resume(id provider.ProviderID) {
	p := f.provider(id)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.coolUntil, p.window = time.Time{}, nil
	for _, c := range p.creds {
		if !c.disabled {
			c.authUntil = time.Time{}
		}
	}
	if latest := p.lookup(p.latest); latest == nil || !latest.disabled {
		f.clear(p)
	}
	f.publish(p)
}

func (f *Funnel) probePassed(ctx context.Context, p *providerState, credential string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec, found, err := f.db.CredentialDisable(ctx, string(p.id))
	if err != nil {
		return false, err
	}
	cleared := false
	if found {
		match, err := f.hasher.Verify(ctx, rec.Fingerprint, credential)
		if err != nil {
			return false, err
		}
		if match {
			if err := f.db.DeleteCredentialDisable(ctx, string(p.id)); err != nil {
				slog.Error("site.record.undeleted", "detail", "that the site refused its credentials is still stored, and could not be deleted", "site", p.id, "error", errtext.Line(err), "", errtext.Detail(err))
				return false, err
			}
			p.setDisabled(nil, "")
			f.clear(p)
			cleared = true
		}
	}
	if c := p.lookup(sha256.Sum256([]byte(credential))); c != nil {
		c.failures, c.authUntil = 0, time.Time{}
	}
	f.publish(p)
	return cleared, nil
}
