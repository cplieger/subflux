package providertest

import (
	"testing"

	"github.com/cplieger/subflux/internal/provider"
)

// Config decodes values, a YAML mapping of e's settings ("" for none), by
// e's schema into an enabled Config, failing t on a parse or field error.
func Config(e provider.Entry, a provider.Account) provider.Config {
	return provider.Config{ID: e.ID, Enabled: true, Account: a}
}

// Build is provider.Build over Config(e, acc), failing t on its error.
func Build(t testing.TB, e provider.Entry, acc provider.Account) provider.Adapter {
	t.Helper()
	a, err := provider.Build(e, Config(e, acc), new(provider.Robots), nil)
	if err != nil {
		t.Fatalf("providertest.Build: %v", err)
	}
	return a
}
