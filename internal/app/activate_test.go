package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/access/account"
	"github.com/cplieger/subflux/internal/accountdb"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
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

// TestActivateCommitsOnceTheProxySetIsClosed: a Save that lands after the
// proxy watch closed, during shutdown, commits whole. The store has already
// taken the activation by the time the proxies are applied, so refusing
// there would leave config.yaml restored over a store that kept the new
// sources; with nothing serving, the saved entries take effect at the next
// start and the closed set keeps the entries it had.
func TestActivateCommitsOnceTheProxySetIsClosed(t *testing.T) {
	store := statedbtest.Open(t)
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
	accept := func() accountdb.MethodGuard {
		return func(context.Context, account.Tx, accountdb.AuthMethodState, bool, accountdb.AuthMethodState) error {
			return nil
		}
	}
	a, ok := loaded(t, "server: {trusted_proxies: [192.0.2.8]}\n"+validLanguages).Active()
	if !ok {
		t.Fatal("the fixture is not Active")
	}
	accts, err := accountdb.Open(filepath.Join(t.TempDir(), "accounts.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = accts.Close() })
	if err := newActivate(store, accts, st, writer, accept, &retirements{}, proxies, newHostList(testCerts(t, a.Server), st, a.Server))(t.Context(), a); err != nil {
		t.Fatalf("activate after the proxy set closed = %v, want nil: the store already took it", err)
	}
	if !slices.Equal(proxies.entries, []string{"192.0.2.7"}) {
		t.Errorf("entries %v, want the set's own [192.0.2.7]", proxies.entries)
	}
}
