package provider

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync/atomic"

	"github.com/cplieger/go/keyenc"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/panicguard"
)

// maxMsg bounds a Failure's Msg once the wrapper returns it.
const maxMsg = 256

const redactMark = "[redacted]"

// Build checks cfg against e, makes e's Client over robots, which every
// Client built for e's provider must share, and proxy (nil dials direct), sends
// each request through pace (nil for none),
// calls e.New and wraps the adapter. Every error the wrapped Search, Fetch or
// Test returns leaves it as a *Failure (any other error classed by
// transportFailure) whose Msg is one line of at most 256 bytes with cfg's
// Secret values redacted, but a *Skipped returned before any request, which
// passes through; every Search answer is bounded as MaxAnswer's block says.
// The wrapped adapter implements Tester exactly when e.New's does.
func Build(e Entry, cfg Config, robots *Robots, proxy func(*http.Request) (*url.URL, error), pace func(http.RoundTripper) http.RoundTripper) (Adapter, error) { //nolint:gocritic // hugeParam: the Client keeps its own copy of the row
	if cfg.ID != e.ID {
		return nil, errtext.Errorf("the settings of provider %s were given to provider %s", errtext.Own(string(cfg.ID)), errtext.Own(string(e.ID)))
	}
	if e.UserAgent != "" && !e.Exception {
		return nil, errtext.Errorf("provider %s sets its own User-Agent but is not an exception", errtext.Own(string(e.ID)))
	}
	var secrets []string
	credentialed := false
	for i := range e.Schema.Fields {
		f := &e.Schema.Fields[i]
		if _, ok := cfg.Values[f.Key]; !ok {
			return nil, errtext.Errorf("the settings of provider %s have no value for %s", errtext.Own(string(e.ID)), errtext.Own(f.Key))
		}
		if f.Kind == formschema.Secret {
			credentialed = true
			if s := cfg.Values.Secret(f.Key); s != "" {
				secrets = append(secrets, s)
			}
		}
	}
	if len(cfg.Values) != len(e.Schema.Fields) {
		return nil, errtext.Errorf("the settings of provider %s have %d values for %d fields", errtext.Own(string(e.ID)), len(cfg.Values), len(e.Schema.Fields))
	}
	a, err := e.New(newClient(&e, credentialed, robots, sha256.Sum256([]byte(Credential(&e, &cfg))), secrets, proxy, pace), cfg.Values)
	if err != nil {
		msg := errtext.Redact(errtext.Say("%w", err), maxMsg, redactMark, secrets...)
		return nil, errtext.Errorf("provider %s could not start: %s", errtext.Own(string(e.ID)), msg)
	}
	w := &wrapped{inner: a, id: e.ID, secrets: secrets}
	if t, ok := a.(Tester); ok {
		return &testable{wrapped: w, tester: t}, nil
	}
	return w, nil
}

// Credential is the keyenc join of e's Secret and Required String values in
// c, in schema order, "" for an entry with none: what tells one credential's
// state from another's.
func Credential(e *Entry, c *Config) string {
	var parts []string
	for _, f := range e.Schema.Fields {
		switch {
		case f.Kind == formschema.Secret:
			parts = append(parts, c.Values.Secret(f.Key))
		case f.Kind == formschema.String && f.Required:
			parts = append(parts, c.Values.String(f.Key))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return keyenc.Join(parts...)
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

func (w *wrapped) Search(ctx context.Context, q Query) ([]Candidate, error) { //nolint:gocritic // hugeParam: Adapter takes the Query by value, so concurrent adapters never share one
	ctx, sent := counting(ctx)
	var cands []Candidate
	err := w.guard(func() (err error) { cands, err = w.inner.Search(ctx, q); return err })
	return w.bound(cands), w.fail(ctx, err, sent)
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
	return panicguard.Run(slog.Default(), "the provider adapter panicked", call, "provider", w.id)
}

// fail is the one redaction point: every failure, whoever made it, leaves
// the wrapper here.
func (w *wrapped) fail(ctx context.Context, err error, sent *atomic.Int64) error {
	if err == nil {
		return nil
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

// bound drops the malformed candidates, then keeps the first MaxAnswer, and
// logs one line counting what it dropped or cut.
func (w *wrapped) bound(cands []Candidate) []Candidate {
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
		c.Release, cr = BoundText(c.Release)
		c.Title, ct = BoundText(c.Title)
		if cr || ct {
			cut++
		}
		out = append(out, c)
	}
	if overMax+badToken+overCovers+cut > 0 {
		slog.Warn("provider answer bounded", "provider", w.id,
			"dropped_over_max", overMax, "dropped_ref", badToken, "dropped_covers", overCovers, "names_cut", cut)
	}
	return out
}
