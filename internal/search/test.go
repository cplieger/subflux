package search

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/providercalls"
)

// Fault is why a provider's login does not work.
type Fault uint8

// The faults; the zero value is none.
const (
	FaultRefused Fault = iota + 1
	FaultPaused
	FaultUnreached
)

// Tested is what a test of a login came to, with a sentence for a person.
type Tested struct {
	Message string
	Fault   Fault
}

// Test checks cfg's credential for e's provider through f.Probe, never
// touching a live engine. Its error is subflux's own failure, such as a
// credential record or Verify error.
func Test(ctx context.Context, f *providercalls.Funnel, e provider.Entry, cfg provider.Config) (Tested, error) {
	a, err := provider.Build(e, cfg, f.Robots(), f.Proxy())
	if err != nil {
		return Tested{}, errtext.Errorf("could not build the %s provider: %w", errtext.Own(string(e.ID)), err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		defer cancel()
		closeAdapter(cctx, slog.Default(), &e, a)
	}()
	tester, has := a.(provider.Tester)
	if !has {
		return Tested{Message: "no credentials to check"}, nil
	}
	cleared, err := f.Probe(ctx, e.ID, provider.Credential(&e, &cfg.Account), tester.Test)
	var (
		backoff *providercalls.BackoffError
		fail    *provider.Failure
	)
	switch {
	case err == nil && cleared:
		return Tested{Message: "re-enabled"}, nil
	case err == nil:
		return Tested{Message: "connected"}, nil
	case errors.As(err, &backoff):
		return Tested{"rate limited until " + backoff.Until.UTC().Format(time.RFC3339), FaultPaused}, nil
	case errors.As(err, &fail) && fail.Kind == provider.Auth:
		return Tested{"the credentials were rejected", FaultRefused}, nil
	case errors.As(err, &fail):
		return Tested{"could not reach the service: " + fail.Msg.String(), FaultUnreached}, nil
	}
	return Tested{}, errtext.Errorf("could not test the %s provider: %w", errtext.Own(string(e.ID)), err)
}
