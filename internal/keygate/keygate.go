// Package keygate keeps subflux from sending a key again and again to a server that
// refuses it. After the first refusal nothing is sent for 5 minutes, after the second for
// 30, and the third ends it, across a restart too, until somebody saves or tests the
// connection.
package keygate

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cplieger/go/callgate"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/errtext"
)

// Gates are the gates of the servers. The nil Gates let every call through.
type Gates struct {
	set callgate.Set
	cfg callgate.Config
	mu  sync.Mutex // held to look for a gate and to add it
}

// New keeps the keys that are not sent any more in store.
func New(store callgate.DisableStore, log *slog.Logger) *Gates {
	return &Gates{cfg: callgate.Config{Service: "server", Disables: store, Logger: log, Classify: func(err error) callgate.Answer {
		if e, ok := errors.AsType[refusal](err); ok && e.KeyRefused() {
			return callgate.Answer{Kind: callgate.Refused, Status: http.StatusUnauthorized}
		}
		return callgate.Answer{Kind: callgate.OK} // whatever else fails says nothing about the key
	}}}
}

// refusal is a client's error that knows whether the server refused the key.
type refusal interface {
	error
	KeyRefused() bool
}

// name is a server's in its Set, which takes no hyphen; no id has a colon.
func name(kind, id string) string {
	return kind + "/" + strings.ReplaceAll(strings.ToLower(id), "-", ":")
}

// Key is a server's key at its gate. The nil Key lets every call through.
type Key struct{ bound *callgate.Binding }

// Key puts key at the gate of the server id of kind.
func (g *Gates) Key(ctx context.Context, kind, id string, key masked.Secret) (*Key, error) {
	if g == nil || key.IsZero() {
		return nil, nil
	}
	gate, err := g.gate(kind, id)
	if err != nil {
		return nil, err
	}
	return &Key{bound: gate.Bind(ctx, key)}, nil
}

func (g *Gates) gate(kind, id string) (*callgate.Gate, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	at := name(kind, id)
	if gate, ok := g.set.Get(at); ok {
		return gate, nil
	}
	gate, err := g.set.Add(at, g.cfg)
	if err != nil {
		return nil, errtext.Errorf("could not watch the key of %s: %w", errtext.Own(id), err)
	}
	return gate, nil
}

// Forget lets key be sent to the server again.
func (g *Gates) Forget(ctx context.Context, kind, id string, key masked.Secret) error {
	if g == nil || key.IsZero() {
		return nil
	}
	gate, err := g.gate(kind, id)
	if err == nil {
		err = gate.Forget(ctx, key)
	}
	if err != nil {
		return errtext.Errorf("could not let the key of %s be sent again: %w", errtext.Own(id), err)
	}
	return nil
}

// NotSentError is the answer to a call that was not sent.
type NotSentError struct {
	// Until is when the key is tried again, zero when somebody has to save or test it.
	Until time.Time
	// Unread says that nobody knows whether the key was refused before, since the store
	// cannot be read.
	Unread bool
}

func (e *NotSentError) Error() string { return e.Said().String() }

// Said names no time, which is in the condition.
func (e *NotSentError) Said() errtext.Said {
	if e.Unread {
		return errtext.Say("subflux cannot read whether the key was refused before, so it does not send it")
	}
	if e.Until.IsZero() {
		return errtext.Say("the key was refused three times, so it is not sent any more: save or test the connection to try it again")
	}
	return errtext.Say("the key was refused, so subflux waits before it sends it again")
}

// Waits reports whether err is a refused key, so that what was asked for can be asked
// again once somebody has put it right.
func Waits(err error) bool {
	if _, ok := errors.AsType[*NotSentError](err); ok {
		return true
	}
	e, ok := errors.AsType[refusal](err)
	return ok && e.KeyRefused()
}

// Refused reports whether err is a refused key, which one that nobody can read the state
// of is not.
func Refused(err error) bool {
	unsent, ok := errors.AsType[*NotSentError](err)
	return Waits(err) && (!ok || !unsent.Unread)
}

// Call runs call, and does not while the key waits.
func (k *Key) Call(ctx context.Context, call func() error) error {
	if k == nil {
		return call()
	}
	err := k.bound.Call(ctx, callgate.Held, func(context.Context) error { return call() })
	r, ok := errors.AsType[*callgate.RefusedError](err)
	if !ok {
		return err
	}
	st := k.bound.State()
	return &NotSentError{Until: r.Until, Unread: st.Code != callgate.StateCredentialDisabled && st.Status == 0}
}

// RetryAt is when a refused key is tried again, zero for one that is not refused or not
// sent any more.
func (k *Key) RetryAt() time.Time {
	if k == nil {
		return time.Time{}
	}
	if st := k.bound.State(); st.Code == callgate.StateCredentialWait {
		return st.Until
	}
	return time.Time{}
}
