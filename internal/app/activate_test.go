package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/access/account"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

func TestActivateRetainsProviderAlerts(t *testing.T) {
	b := boot(t, validLanguages+"providers: {animetosho: {}, gestdown: {}}\n", nil)
	type cond struct {
		code status.ConditionCode
		id   string
	}
	conds := []cond{
		{status.CodeProvider, "animetosho"},
		{status.CodeProviderData, "animetosho"},
		{status.CodeProvider, "gestdown"},
		{status.CodeProviderData, "gestdown"},
	}
	for _, c := range conds {
		b.status.Report(c.code, c.id, true, nil)
	}
	saveText(t, b.svc, validLanguages+"providers: {animetosho: {enabled: false}, gestdown: {}}\n")
	want := map[cond]bool{conds[0]: false, conds[1]: false, conds[2]: true, conds[3]: true}
	for c, raised := range want {
		if got := hasCondition(b.status, c.code, c.id); got != raised {
			t.Errorf("after AnimeTosho's disabling, %v raised = %v, want %v", c, got, raised)
		}
	}
	for _, c := range conds[:2] {
		b.status.Report(c.code, c.id, true, nil)
		if hasCondition(b.status, c.code, c.id) {
			t.Errorf("a later raise of %v was kept", c)
		}
	}
}

// TestActivateRefusedOnceTheProxySetIsClosed: a Save activated after the
// proxy watch closed answers an error, so commit restores config.yaml, and
// the set keeps the entries it had.
func TestActivateRefusedOnceTheProxySetIsClosed(t *testing.T) {
	store, err := statedb.Open(filepath.Join(t.TempDir(), "subflux.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	refresher := mediarefresh.New(mediarefresh.Deps{Store: store, Logger: slog.Default()})
	writer := newLiveSources(refresher, mediawrite.Deps{Store: store, Alerts: st, Policy: store.Policy, Logger: slog.Default()}).writer
	proxies := newProxySet(t.Context(), []string{"192.0.2.7"}, st)
	if err := proxies.close(); err != nil {
		t.Fatal(err)
	}
	accept := func() statedb.MethodGuard {
		return func(context.Context, account.Tx, statedb.AuthMethodState, bool, statedb.AuthMethodState) error {
			return nil
		}
	}
	a, ok := loaded(t, "server: {trusted_proxies: [192.0.2.8]}\n"+validLanguages).Active()
	if !ok {
		t.Fatal("the fixture is not Active")
	}
	if err := newActivate(store, st, writer, accept, &retirements{}, proxies, newHostList(testCerts(t, a.Server), st, a.Server))(t.Context(), a); err == nil {
		t.Fatal("activate = nil after the proxy set closed, want its closed error")
	}
	if !slices.Equal(proxies.entries, []string{"192.0.2.7"}) {
		t.Errorf("entries %v, want the set's own [192.0.2.7]", proxies.entries)
	}
}
