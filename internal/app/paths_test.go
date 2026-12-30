package app_test

import (
	"os"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/app"
)

func TestPathsFrom(t *testing.T) {
	type vars map[string]string
	for name, c := range map[string]struct {
		set                 vars
		store, keys, socket string
	}{
		"nothing_set": {store: "/data/sqlite-live", keys: "/data/keys/subflux.key", socket: "/data/admin/admin.sock"},
		"folder":      {set: vars{"DATA_DIR": "/srv/state/"}, store: "/srv/state/sqlite-live", keys: "/srv/state/keys/subflux.key", socket: "/srv/state/admin/admin.sock"},
		"all":         {set: vars{"DATA_DIR": "/srv/state", "KEY_PATH": "/srv/key", "ADMIN_SOCKET": "/srv/sock/s"}, store: "/srv/state/sqlite-live", keys: "/srv/key", socket: "/srv/sock/s"},
	} {
		t.Run(name, func(t *testing.T) {
			p := app.PathsFrom(func(n string) string { return c.set[n] })
			if p.Store != c.store || p.Keys != c.keys || p.Socket != c.socket {
				t.Errorf("databases %q, key %q, socket %q; want %q, %q, %q", p.Store, p.Keys, p.Socket, c.store, c.keys, c.socket)
			}
		})
	}
}

// A relative path would lie wherever the process was started, which in a container is a
// place that goes with it.
func TestPathsFrom_relativeRefused(t *testing.T) {
	for _, name := range []string{"DATA_DIR", "KEY_PATH", "ADMIN_SOCKET"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(t.TempDir())
			set := map[string]string{"DATA_DIR": dir, "ADMIN_SOCKET": dir + "/s"}
			set[name] = "state"
			paths := app.PathsFrom(func(n string) string { return set[n] })
			if err := app.Run(t.Context(), app.Config{Paths: paths}); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("Run = %v, want a refusal that names %s", err, name)
			}
			var stdout, stderr strings.Builder
			if code := app.StoreCommand(t.Context(), &paths, []string{"check"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), name) {
				t.Errorf("store check = %d, %q; want 1 and a line that names %s", code, stderr.String(), name)
			}
			for _, d := range []string{".", dir} {
				if left, err := os.ReadDir(d); err != nil || len(left) > 0 {
					t.Errorf("the refused start left %v, %v", left, err)
				}
			}
		})
	}
}
