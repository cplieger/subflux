package app

import (
	"context"
	"log/slog"
	"slices"
	"strconv"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// newActivate makes a parsed configuration live under its authority list
// (hostList.apply): the store's activation, its auth record judged by
// guard's method guard, recorded in retired, then the condition subjects it
// configures, the trusted-proxy entries (in force on return while the proxy
// watch runs; proxySet.apply owns the shutdown case), and the writer's
// section. Nothing after store.Activate may fail: the store has taken the
// activation, and an error would make the Save attempt to restore
// config.yaml over it.
func newActivate(store *statedb.Store, st *status.Store, writer *mediawrite.Writer, guard func() statedb.MethodGuard, retired *retirements, proxies *proxySet, hosts *hostList) activateFunc {
	return func(ctx context.Context, a settings.Active) error {
		return hosts.apply(a.Server, func() error {
			act := activationOf(&a)
			act.Guard = guard()
			if err := store.Activate(ctx, act); err != nil {
				return err
			}
			retired.activated(act.Sources)
			retainSources(st, act.Sources)
			retainProviders(st, a.Providers)
			proxies.apply(a.Server.TrustedProxies())
			// Last, so an activation the store refused leaves the writer's
			// section as it was.
			writer.SetConfig(a.Media)
			return nil
		})
	}
}

// hostList is the authority list in force on the product ports: certs' live
// list, the aliases it was built from, and the host_list_refused condition
// of each refused alias. Settings activations, which run one at a time, are
// its only writers.
type hostList struct {
	certs   *httpserver.Certs
	alerts  *status.Store
	aliases []string
}

// newHostList is the list srv's authorities opened certs with.
func newHostList(certs *httpserver.Certs, alerts *status.Store, srv settings.Server) *hostList {
	h := &hostList{certs: certs, alerts: alerts, aliases: srv.AuthorityAliases()}
	_, refused := srv.Authorities()
	h.report(refused)
	return h
}

// apply runs persist under srv's authority list: directly when its aliases
// are the live ones, else through certs.Save, which re-issues the serving
// certificate and publishes the list only once persist returns nil. An error
// from persist, or from Save before it, is returned with nothing changed; a
// Save error after it is the serving certificate file's write, with the new
// list live, so apply logs it and returns nil.
func (h *hostList) apply(srv settings.Server, persist func() error) error {
	aliases := srv.AuthorityAliases()
	if slices.Equal(aliases, h.aliases) {
		return persist()
	}
	a, refused := srv.Authorities()
	var persisted bool
	var perr error
	err := h.certs.Save(a, func() error {
		perr = persist()
		persisted = perr == nil
		return perr
	})
	switch {
	case perr != nil:
		return perr
	case err != nil && !persisted:
		return err
	case err != nil:
		slog.Warn("the serving certificate file could not be written; the new certificate is served, and the next renewal tries again: check that subflux can write its TLS folder",
			"error", errtext.Line(err), "error_type", errtext.Type(err))
	}
	h.aliases = aliases
	h.report(refused)
	return nil
}

// report raises host_list_refused for each alias position refused names,
// every position of the live aliases a configured host_entry id.
func (h *hostList) report(refused httpserver.AuthorityRefusals) {
	ids := make([]string, len(h.aliases))
	for i := range h.aliases {
		ids[i] = "alias." + strconv.Itoa(i)
	}
	h.alerts.Configure(status.SubjectHostEntry, ids)
	for i, id := range ids {
		h.alerts.Report(status.CodeHostListRefused, id, slices.Contains(refused.Aliases, i), nil)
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
