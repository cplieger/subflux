package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/go/core/filesafe"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// TestReachHealth: what everybody on the machine can read is said, and ends once its rights
// are put right. The key file counts only where its folder lets everybody in.
func TestReachHealth(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	paths := &Paths{Keys: filepath.Join(dir, "keys", "subflux.key"), Store: filepath.Join(dir, "store")}
	for _, d := range []string{filepath.Dir(paths.Keys), paths.Store} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(paths.Keys, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var backups *filesafe.Reach
	look := reachHealth(st, paths, func() *filesafe.Reach { return backups })
	open := &filesafe.Reach{Kind: filesafe.ReachDir, Principals: filesafe.PrincipalOtherBits}
	for _, c := range []struct {
		what             string
		keys, key, store os.FileMode
		backups          *filesafe.Reach
		want             []string
	}{
		{"all private", 0o700, 0o600, 0o700, nil, nil},
		{"the key file, in a private folder", 0o700, 0o644, 0o700, nil, nil},
		{"an open folder, and a private key file", 0o755, 0o600, 0o700, nil, nil},
		{"both open", 0o755, 0o644, 0o700, nil, []string{"key"}},
		{"a group can read them", 0o750, 0o640, 0o750, nil, nil},
		{"all of it", 0o755, 0o644, 0o755, open, []string{"backup_folder", "databases", "key"}},
		{"a share that does not tell", 0o700, 0o600, 0o700, &filesafe.Reach{Kind: filesafe.ReachUnproven}, nil},
		{"put right", 0o700, 0o600, 0o700, nil, nil},
	} {
		for path, mode := range map[string]os.FileMode{filepath.Dir(paths.Keys): c.keys, paths.Keys: c.key, paths.Store: c.store} {
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
		}
		backups = c.backups
		if err := look(t.Context()); err != nil {
			t.Fatal(err)
		}
		var got []string
		active, _ := st.Conditions()
		for _, a := range active {
			if a.Code == string(status.CodeDataReachWide) {
				got = append(got, a.ID)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}
