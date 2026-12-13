package app

import (
	"context"

	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// newActivate makes a parsed configuration live: the store's activation,
// its auth record judged by guard's method guard, recorded in retired, then
// the condition subjects it configures, the trusted-proxy entries, so a Save
// returns with its proxies in force, and the writer's section.
func newActivate(store *statedb.Store, st *status.Store, writer *mediawrite.Writer, guard func() statedb.MethodGuard, retired *retirements, proxies *proxySet) activateFunc {
	return func(ctx context.Context, a settings.Active) error {
		act := activationOf(&a)
		act.Guard = guard()
		if err := store.Activate(ctx, act); err != nil {
			return err
		}
		retired.activated(act.Sources)
		retainSources(st, act.Sources)
		retainProviders(st, a.Providers)
		if err := proxies.apply(a.Server.TrustedProxies()); err != nil {
			return err
		}
		// Last, so a refused activation leaves the writer's section as it was.
		writer.SetConfig(a.Media)
		return nil
	}
}

// newActivateAuth is the auth half of a boot that is not Active: the auth
// section in force recorded alone, judged by guard's method guard.
func newActivateAuth(store *statedb.Store, guard func() statedb.MethodGuard) func(context.Context, accounts.Config) error {
	return func(ctx context.Context, c accounts.Config) error {
		return store.ActivateAuth(ctx, accounts.MethodRecord(c), guard())
	}
}

// activationOf is the part of a the store keys coverage on, and its auth
// record.
func activationOf(a *settings.Active) statedb.Activation {
	auth := accounts.MethodRecord(a.Auth)
	return statedb.Activation{Auth: &auth, Languages: a.Languages, Sources: sourceIDs(a), IgnoredCodecs: a.Embedded.Ignored()}
}

// retainProviders configures the enabled providers in cfgs as the
// provider subject, so a disabled or removed provider's conditions never
// outlive it and a later raise of one is dropped.
func retainProviders(st *status.Store, cfgs []provider.Config) {
	var ids []string
	for i := range cfgs {
		if cfgs[i].Enabled {
			ids = append(ids, string(cfgs[i].ID))
		}
	}
	st.Configure(status.SubjectProvider, ids)
}
