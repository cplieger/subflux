package providercalls

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// Op is what a call does at the provider.
type Op uint8

// The ops; Test is Probe's alone.
const (
	Search Op = iota + 1
	Fetch
	Test
)

var opNames = [...]string{Search: "search", Fetch: "fetch", Test: "test"}

func (o Op) String() string {
	if o >= Search && o <= Test {
		return opNames[o]
	}
	return fmt.Sprintf("Op(%d)", o)
}

// deadline is the op's own bound on its fn, under the caller's context.
func (o Op) deadline() time.Duration {
	switch o {
	case Search:
		return 30 * time.Second
	case Fetch:
		return 60 * time.Second
	default:
		return 20 * time.Second
	}
}

// Class orders waiters for a provider's in-flight slots.
type Class uint8

// The classes.
const (
	Automatic   Class = iota + 1 // the drainer: paced, refused while the provider cools down
	Interactive                  // a user's search, download or test: first in line, never paced
)

var (
	// ErrReleased refuses a call on a binding whose engine was replaced, so
	// it would run under settings no longer live.
	ErrReleased = errtext.New("providercalls: the binding's settings were replaced")
	// ErrCredentialDisabled refuses a call under a credential the provider
	// refused three times; a passing Probe of it lifts the refusal.
	ErrCredentialDisabled = errtext.New("providercalls: the credential is disabled")

	errBadCall = errtext.New("providercalls: Call takes Search or Fetch, Automatic or Interactive")
)

// BackoffError refuses a call, sending nothing, until the provider's pause,
// cooldown or credential wait lifts at Until.
type BackoffError struct {
	Until    time.Time
	Provider provider.ProviderID
}

func (e *BackoffError) Error() string { return e.Said().String() }

// Said names the provider by its registry id.
func (e *BackoffError) Said() errtext.Said {
	return errtext.Say("providercalls: %s backs off until %s", errtext.Own(string(e.Provider)), errtext.Own(e.Until.UTC().Format(time.RFC3339)))
}

// credentialHasher fingerprints a credential for its disable record and
// checks a credential against a stored fingerprint.
type credentialHasher interface {
	Hash(ctx context.Context, credential string) (string, error)
	Verify(ctx context.Context, fingerprint, credential string) (bool, error)
}

// Funnel holds every provider's call state; app builds one per process and
// every engine binds to it.
type Funnel struct {
	db        *statedb.Store
	hasher    credentialHasher
	status    *status.Store
	metrics   *funnelMetrics
	providers map[provider.ProviderID]*providerState
	proxy     func(*http.Request) (*url.URL, error)
	robots    provider.Robots
	mu        sync.Mutex
}

// Robots is the robots.txt state every adapter built for f's engines and
// Tests shares, so a fresh adapter keeps a host's hold and fresh verdict.
func (f *Funnel) Robots() *provider.Robots { return &f.robots }

// Proxy picks the proxy of each connection every adapter built for f's
// engines and Tests opens; nil dials direct.
func (f *Funnel) Proxy() func(*http.Request) (*url.URL, error) { return f.proxy }

// NewFunnel builds the funnel over the disable records in db, the hasher
// that fingerprints them, the status store its states are reported to and
// the process's outbound proxy. db, h and st are required, a nil one
// panics; a nil proxy dials direct.
func NewFunnel(db *statedb.Store, h credentialHasher, st *status.Store, proxy func(*http.Request) (*url.URL, error)) *Funnel {
	if db == nil || h == nil || st == nil {
		panic("providercalls: NewFunnel needs a state store, a hasher and a status store")
	}
	return &Funnel{db: db, hasher: h, status: st, proxy: proxy, metrics: newFunnelMetrics(), providers: map[provider.ProviderID]*providerState{}}
}

// Bind returns a binding for one provider's credential, as
// provider.Credential joins it, and makes it the provider's most recently
// bound. interval spaces the provider's Automatic calls
// (search.scan_delay); 0 or less is no spacing.
func (f *Funnel) Bind(id provider.ProviderID, credential string, interval time.Duration) *Binding {
	p := f.provider(id)
	digest := sha256.Sum256([]byte(credential))
	p.mu.Lock()
	p.credential(digest)
	p.latest = digest
	p.interval = max(interval, 0)
	p.mu.Unlock()
	return &Binding{f: f, p: p, credential: credential, digest: digest}
}

func (f *Funnel) provider(id provider.ProviderID) *providerState {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.providers[id]
	if !ok {
		p = newProviderState(id)
		f.providers[id] = p
	}
	return p
}
