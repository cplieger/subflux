package providercalls

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/cplieger/go/httpclient"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/status"
)

const (
	apiHost  = "api.example.invalid"
	feedHost = "feed.example.invalid"
)

// getter is an adapter whose Search GETs its host through the Client.
type getter struct {
	c    provider.Client
	host string
}

func (g getter) Search(ctx context.Context, _ provider.Query) ([]provider.Candidate, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+g.host+"/search", http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := g.c.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, err = provider.ReadAll(resp, 1<<10)
	return nil, err
}

func (getter) Fetch(context.Context, provider.Ref) ([]byte, error) {
	return nil, provider.Fail(provider.Permanent, "getter fetches nothing")
}

// getterEntry is prov's entry over apiHost and feedHost, its adapter a
// getter of host.
func getterEntry(host string, quirk func(*http.Response, []byte) error) provider.Entry {
	return provider.Entry{
		ID: prov, Summary: "A provider the test builds.", Hosts: []string{apiHost, feedHost}, Quirk: quirk,
		New: func(c provider.Client, _ formschema.Values) (provider.Adapter, error) {
			return getter{c: c, host: host}, nil
		},
	}
}

func searchOf(a provider.Adapter) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := a.Search(ctx, provider.Query{})
		return err
	}
}

// counting answers every request with code and counts them.
func counting(sent *atomic.Int64, code int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent.Add(1)
		w.WriteHeader(code)
	})
}

// TestQuirkRateLimitPausesOnce: an answer the entry's Quirk reads as a rate
// limit pauses the provider after one request, and the next call sends none.
func TestQuirkRateLimitPausesOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent atomic.Int64
		ctx := providertest.Serve(t, t.Context(), counting(&sent, http.StatusTeapot), apiHost)
		quirk := func(resp *http.Response, _ []byte) error {
			if resp.StatusCode != http.StatusTeapot {
				return nil
			}
			return &provider.Failure{Kind: provider.RateLimited, Msg: "the site is throttled"}
		}
		search := searchOf(providertest.Build(t, getterEntry(apiHost, quirk), ""))
		b := newRig(t).f.Bind(prov, "", 0)

		err := b.Call(ctx, Search, Interactive, search)
		if f, ok := errors.AsType[*provider.Failure](err); !ok || f.Kind != provider.RateLimited || sent.Load() != 1 {
			t.Fatalf("first call: err %v after %d requests, want RateLimited after 1", err, sent.Load())
		}
		err = b.Call(ctx, Search, Interactive, search)
		if _, ok := errors.AsType[*BackoffError](err); !ok || sent.Load() != 1 {
			t.Errorf("second call: err %v after %d requests, want *BackoffError with none sent", err, sent.Load())
		}
	})
}

// TestProviderStateNamesDNSCause: a host that does not resolve is named in
// the provider's state once its failures trip the health cooldown.
func TestProviderStateNamesDNSCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		ctx := providertest.Unresolvable(t.Context(), feedHost)
		search := searchOf(providertest.Build(t, getterEntry(feedHost, nil), ""))
		b := r.f.Bind(prov, "", 0)
		var err error
		for range healthThreshold {
			err = b.Call(ctx, Search, Interactive, search)
		}
		if f, ok := errors.AsType[*provider.Failure](err); !ok || f.Cause != httpclient.CauseDNS {
			t.Errorf("last call: %v, want a DNS failure", err)
		}
		if s := r.providerState(t); s.Health != status.Degraded || s.Reason != feedHost+" does not resolve" {
			t.Errorf("state %+v; want the DNS cause", s)
		}
	})
}

func TestReleasedBindingSendsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent atomic.Int64
		ctx := providertest.Serve(t, t.Context(), counting(&sent, http.StatusNotFound), apiHost)
		search := searchOf(providertest.Build(t, getterEntry(apiHost, nil), ""))
		b := newRig(t).f.Bind(prov, "", 0)
		b.Release()
		if err := b.Call(ctx, Search, Automatic, search); !errors.Is(err, ErrReleased) || sent.Load() != 0 {
			t.Errorf("released: %v after %d requests; want ErrReleased and none", err, sent.Load())
		}
	})
}
