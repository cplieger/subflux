package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/cplieger/go/core/filesafe"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/status"
)

// reachHealth says which of the key file, the databases and the backups everybody on the
// machine can read. A group or a single user is somebody's choice, and where nobody can
// tell, as on many shares, nothing is said.
func reachHealth(st *status.Store, paths *Paths, backups func() *filesafe.Reach) func(context.Context) error {
	return func(context.Context) error {
		key, keyErr := keyReach(paths.Keys)
		store, storeErr := filesafe.CheckDataDir(paths.Store)
		for _, at := range []struct {
			id, kind string
			reach    *filesafe.Reach
			err      error
		}{{"key", "data", key, keyErr}, {"databases", "directory", store, storeErr}, {"backup_folder", "folder", backups(), nil}} {
			if at.err != nil {
				continue // the condition of the file itself says what is wrong
			}
			var facts health.Facts
			facts.SetText("path_kind", health.Text(at.kind))
			facts.SetText("grant", grant(at.reach))
			st.Report(status.CodeDataReachWide, at.id, everybody(at.reach), facts)
		}
		return nil
	}
}

// keyReach is who else can read the key file, nil when its folder keeps everybody out.
func keyReach(path string) (*filesafe.Reach, error) {
	dir, err := filesafe.CheckDataDir(filepath.Dir(path))
	if err != nil || !everybody(dir) {
		return nil, err
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return filesafe.CheckDataFile(f)
}

func everybody(r *filesafe.Reach) bool {
	return r.Anyone() && r.Kind != filesafe.ReachUnproven
}

// grant names what lets everybody in.
func grant(r *filesafe.Reach) health.Text {
	if r != nil && r.Principals&filesafe.PrincipalEveryone != 0 {
		return "acl_everyone"
	}
	return "other"
}
