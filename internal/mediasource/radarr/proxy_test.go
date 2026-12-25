package radarr_test

import (
	"testing"

	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
	"github.com/cplieger/subflux/internal/mediasource/radarr"
	"github.com/cplieger/subflux/internal/proxytest"
)

// probeAt probes a Radarr entry at https://target, whatever it answers.
func probeAt(t *testing.T, target string, deps mediasource.Deps) {
	t.Helper()
	a, err := radarr.Kind.New(arrtest.Config(t, "Radarr", "https://"+target, ""), deps)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = a.Probe(t.Context())
}

func TestProbeSendsThroughTheProxyItIsGiven(t *testing.T) {
	t.Run("HTTPS_PROXY", func(t *testing.T) {
		rig := proxytest.New(t, nil)
		probeAt(t, rig.Target, mediasource.Deps{Proxy: rig.Func(t, "")})
		rig.WantProxied(t, rig.Target)
	})
	t.Run("NO_PROXY naming the target dials direct", func(t *testing.T) {
		rig := proxytest.New(t, nil)
		probeAt(t, rig.Target, mediasource.Deps{Proxy: rig.Func(t, rig.Host())})
		rig.WantDirect(t)
	})
}

func TestProbeDialsDirectWithNoProxyWhateverTheEnvironment(t *testing.T) {
	if target, ok := proxytest.ChildTarget(); ok {
		probeAt(t, target, mediasource.Deps{})
		return
	}
	rig := proxytest.New(t, nil)
	rig.RunWithEnvironmentProxy(t)
	rig.WantDirect(t)
}
