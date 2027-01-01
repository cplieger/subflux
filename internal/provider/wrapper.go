package provider

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/panicguard"
	"github.com/cplieger/subflux/internal/provider/archive"
)

// maxMsg bounds a Failure's Msg once the wrapper returns it.
const maxMsg = 256

const redactMark = "[redacted]"

// Build makes e's Client over robots, which every Client built for e's
// provider must share, and proxy (nil dials direct), calls e.New and wraps the
// adapter. Every error the wrapped Search, Fetch or Test returns leaves it as a
// *Failure (any other error classed by transportFailure) whose Msg is one line
// of at most 256 bytes with cfg's secrets redacted, but a *Skipped returned
// before any request and archive.ErrReader, which pass through; every Search
// answer is bounded as MaxAnswer's block says. The wrapped adapter implements
// Tester exactly when e.New's does.
func Build(e Entry, cfg Config, robots *Robots, proxy func(*http.Request) (*url.URL, error)) (Adapter, error) {
	switch {
	case cfg.ID != e.ID:
		return nil, errtext.Errorf("the settings of provider %s were given to provider %s", errtext.Own(string(cfg.ID)), errtext.Own(string(e.ID)))
	case e.UserAgent != "" && !e.Exception:
		return nil, errtext.Errorf("provider %s sets its own User-Agent but is not an exception", errtext.Own(string(e.ID)))
	case !e.Complete(&cfg.Account):
		return nil, errtext.Errorf("provider %s has no whole login", errtext.Own(string(e.ID)))
	}
	var secrets []string
	for _, s := range []masked.Secret{cfg.Account.Password, cfg.Account.APIKey} {
		if !s.IsZero() {
			secrets = append(secrets, s.Reveal())
		}
	}
	a := e.New(newClient(&e, e.Login != NoLogin, robots, sha256.Sum256([]byte(Credential(&e, &cfg.Account))), secrets, proxy), cfg.Account)
	w := &wrapped{inner: a, id: e.ID, secrets: secrets}
	if t, ok := a.(Tester); ok {
		return &testable{wrapped: w, tester: t}, nil
	}
	return w, nil
}

type wrapped struct {
	inner   Adapter
	id      ProviderID
	secrets []string
}

type testable struct {
	*wrapped
	tester Tester
}

// Close closes the wrapped adapter when it is a Closer.
func (w *wrapped) Close(ctx context.Context) error {
	if c, ok := w.inner.(Closer); ok {
		return w.guard(func() error { return c.Close(ctx) })
	}
	return nil
}

func (w *testable) Test(ctx context.Context) error {
	ctx, sent := counting(ctx)
	return w.fail(ctx, w.guard(func() error { return w.tester.Test(ctx) }), sent)
}

func counting(ctx context.Context) (context.Context, *atomic.Int64) {
	n := new(atomic.Int64)
	return context.WithValue(ctx, sentKey{}, n), n
}

// Allowance is what the wrapped adapter's site still gives, if that is Rationed.
func (w *wrapped) Allowance() (a Allowance) {
	if r, ok := w.inner.(Rationed); ok {
		a = r.Allowance()
	}
	if !a.Until.After(time.Now()) {
		return Allowance{}
	}
	return a
}

func (w *wrapped) Search(ctx context.Context, q Query) ([]Candidate, error) {
	ctx, sent := counting(ctx)
	var cands []Candidate
	err := w.guard(func() (err error) { cands, err = w.inner.Search(ctx, q); return err })
	return w.bound(cands, &q), w.fail(ctx, err, sent)
}

func (w *wrapped) Fetch(ctx context.Context, ref Ref) ([]byte, error) {
	ctx, sent := counting(ctx)
	var p []byte
	err := w.guard(func() (err error) { p, err = w.inner.Fetch(ctx, ref); return err })
	if err != nil {
		return nil, w.fail(ctx, err, sent)
	}
	return p, nil
}

// guard runs call, one adapter call, under panicguard.
func (w *wrapped) guard(call func() error) error {
	return panicguard.Run(slog.Default(), "provider.adapter.panicked", call, "provider", w.id)
}

// fail is the one redaction point: every failure, whoever made it, leaves
// the wrapper here.
func (w *wrapped) fail(ctx context.Context, err error, sent *atomic.Int64) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, archive.ErrReader) {
		return archive.ErrReader // this machine's fault, not the provider's
	}
	if s := (*Skipped)(nil); errors.As(err, &s) {
		cause := errtext.Redact(s.Cause, maxSkipCause, redactMark, w.secrets...)
		if sent.Load() == 0 {
			return &Skipped{Cause: cause}
		}
		return &Failure{Kind: Permanent, Msg: w.redact(errtext.Say("skipped after a request: %s", cause))}
	}
	var out Failure
	if f := (*Failure)(nil); errors.As(err, &f) {
		out = *f
	} else {
		out = *transportFailure(ctx, "", err)
	}
	out.Msg = w.redact(out.Msg)
	return &out
}

func (w *wrapped) redact(s errtext.Said) errtext.Said {
	return errtext.Redact(s, maxMsg, redactMark, w.secrets...)
}

// bound drops the malformed candidates of the answer to q, then keeps the first
// MaxAnswer, and logs one line counting what it dropped or cut.
func (w *wrapped) bound(cands []Candidate, q *Query) []Candidate {
	var overMax, badToken, overCovers, cut int
	out := make([]Candidate, 0, min(len(cands), MaxAnswer))
	for i := range cands {
		c := cands[i]
		switch tok := c.Ref.Token(); {
		case tok == "" || len(tok) > MaxRefToken:
			badToken++
			continue
		case len(c.Covers) > MaxCovers:
			overCovers++
			continue
		}
		if len(out) == MaxAnswer {
			overMax++
			continue
		}
		var cr, ct bool
		c.File, _ = BoundText(c.File)
		c.Release, cr = BoundText(c.Release)
		c.Title, ct = BoundText(c.Title)
		if cr || ct {
			cut++
		}
		out = append(out, c)
	}
	q.HadMore(overMax > 0)
	if overMax+badToken+overCovers+cut > 0 {
		slog.Warn("provider.answer.cut", "provider", w.id,
			"dropped_over_max", overMax, "dropped_ref", badToken, "dropped_covers", overCovers, "names_cut", cut)
	}
	return out
}
