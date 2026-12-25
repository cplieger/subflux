package jellyfin

import (
	"testing"

	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/proxytest"
)

// foldersAt reads the folders of a Jellyfin entry at https://target, whatever
// it answers.
func foldersAt(t *testing.T, target string, deps mediasource.Deps) {
	t.Helper()
	a, err := Kind.New(jellyfinConfig(serverID, "https://"+target, testKey), deps)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = a.Folders(t.Context())
}

func TestFoldersSendsThroughTheProxyItIsGiven(t *testing.T) {
	t.Run("HTTPS_PROXY", func(t *testing.T) {
		rig := proxytest.New(t, nil)
		foldersAt(t, rig.Target, mediasource.Deps{Proxy: rig.Func(t, "")})
		rig.WantProxied(t, rig.Target)
	})
	t.Run("NO_PROXY naming the target dials direct", func(t *testing.T) {
		rig := proxytest.New(t, nil)
		foldersAt(t, rig.Target, mediasource.Deps{Proxy: rig.Func(t, rig.Host())})
		rig.WantDirect(t)
	})
}

func TestFoldersDialsDirectWithNoProxyWhateverTheEnvironment(t *testing.T) {
	if target, ok := proxytest.ChildTarget(); ok {
		foldersAt(t, target, mediasource.Deps{})
		return
	}
	rig := proxytest.New(t, nil)
	rig.RunWithEnvironmentProxy(t)
	rig.WantDirect(t)
}
