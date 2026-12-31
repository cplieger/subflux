package app

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/access/accessdb"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/buildinfo"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/server"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
)

// stores are the key file, the open databases and the sections in them.
type stores struct {
	keys     *sealed.KeyFile
	library  *statedb.Store
	accounts *sqlitestore.DB
	settings *settings.Sections
	signIn   *accounts.Settings
	backups  *statedb.Backups
}

// hasDatabases reports whether a database, or what goes with one, is in the folder of
// them, or may be: a folder that cannot be read counts as one with a database.
func hasDatabases(paths *Paths) bool {
	files, err := os.ReadDir(paths.Store)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	return slices.ContainsFunc(files, func(f fs.DirEntry) bool { return strings.Contains(f.Name(), ".db") })
}

// openStores opens all of it or nothing, and makes what is not there, but no database
// when some were there before.
func openStores(ctx context.Context, paths *Paths, sites []provider.Entry, before bool) (_ *stores, rerr error) {
	s := &stores{}
	var err error
	var made bool
	defer func() {
		if rerr != nil {
			rerr = errors.Join(rerr, dropUnusedKey(paths, made), s.close())
		}
	}()
	found := hasDatabases(paths)
	if s.keys, made, err = openKeys(ctx, paths.Keys); err != nil {
		return nil, err
	}
	c, err := s.config(paths, sites)
	if err != nil {
		return nil, err
	}
	c.Kept = before
	if !made {
		c.Signs = []string{paths.Keys}
	}
	if s.backups, err = c.Backups(paths.Backups, func() *statedb.Store { return s.library }); err != nil {
		return nil, err
	}
	s.backups.CarryOut(ctx)
	if s.library, err = statedb.Open(ctx, c); err != nil {
		return nil, err
	}
	if s.library.Lost() {
		slog.Error("store.library.lost", "detail", "the databases are gone, though subflux ran here before, so it begins empty; bring a backup back in the first setup, or stop subflux and use `subflux store restore`", "folder", paths.Store)
	}
	if made && found {
		slog.Warn("store.key.lost", "detail", "the key file is gone, so a new one is made and every stored password and key has to be given again and no authenticator app works; if you have a copy, stop subflux and put it back", "file", paths.Keys)
	}
	if s.accounts, err = s.library.Accounts(); err != nil {
		return nil, errtext.Errorf("could not open the accounts: %w", err)
	}
	return s, nil
}

// config describes the databases under s's key.
func (s *stores) config(paths *Paths, sites []provider.Entry) (c statedb.Config, err error) {
	keys := s.keys.Sealer()
	if s.settings, err = settings.New(keys, sites); err != nil {
		return c, err
	}
	if s.signIn, err = accounts.NewSettings(keys); err != nil {
		return c, err
	}
	return statedb.Config{
		Dir: paths.Store, Version: buildinfo.Version(), Answer: server.JobAnswer, Keys: keys,
		Settings: []sqlitestore.Part{s.settings.All.Part(), settingsapi.Part()}, Accounts: []sqlitestore.Part{accessdb.Part(), s.signIn.All.Part()},
	}, nil
}

// dropUnusedKey removes the key file when this process has made it and no database came
// of it. Alone in the folder it would say that subflux ran here before.
func dropUnusedKey(paths *Paths, made bool) error {
	if !made || hasDatabases(paths) {
		return nil
	}
	return os.Remove(paths.Keys)
}

// keysWait bounds the wait for the key file, which a running subflux holds until
// it has ended.
var keysWait = 5 * time.Second

var errRunning = errtext.New("subflux is running on these files already; stop it first")

// openKeys opens the key file at path, and makes one where none is. Under a new
// key every stored password and key has to be given again.
func openKeys(ctx context.Context, path string) (keys *sealed.KeyFile, made bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, keysWait)
	defer cancel()
	keys, err = sealed.OpenKeyFile(ctx, path, sealed.WithLogger(slog.Default()))
	if errors.Is(err, sealed.ErrKeyFileInUse) {
		return nil, false, errRunning
	}
	if err != nil {
		return nil, false, errtext.Errorf("could not open the key file: %w", err)
	}
	if keys.Sealer().KeyIDs().Current != "" {
		return keys, false, nil
	}
	if err := keys.Create(ctx); err != nil {
		return nil, false, errtext.Errorf("could not make the key file: %w", errors.Join(err, keys.Close()))
	}
	return keys, true, nil
}

// AllowHosts puts names in the place of the further names subflux answers for. The
// address stays: passkeys and single sign-on hang on it.
func (s *stores) AllowHosts(ctx context.Context, names []string) error {
	return s.changeReach(ctx, adminsock.AllowedHosts, func(r *accounts.Reach) { r.Names = append([]string{}, names...) })
}

// TrustProxies puts proxies in the place of the trusted ones.
func (s *stores) TrustProxies(ctx context.Context, proxies []string) error {
	return s.changeReach(ctx, adminsock.TrustedProxies, func(r *accounts.Reach) { r.TrustedProxies = append([]string{}, proxies...) })
}

func (s *stores) changeReach(ctx context.Context, by adminsock.Command, change func(*accounts.Reach)) error {
	err := s.accounts.Save(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := s.signIn.Reach.Change(ctx, tx, "subflux admin "+by.String(), func(r *accounts.Reach) error {
			change(r)
			return nil
		})
		return err
	})
	if err != nil {
		return errtext.Errorf("could not change how subflux is reached: %w", err)
	}
	return nil
}

// timeZone is the one of the settings, and the container's while they cannot be read.
func (s *stores) timeZone(ctx context.Context) *time.Location {
	var zone *time.Location
	err := s.library.DB().Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (err error) {
		zone, err = s.settings.TimeZone(ctx, tx)
		return err
	})
	if err != nil {
		return time.Local //nolint:gosmopolitan // as before the setting
	}
	return zone
}

// closeTimeout bounds the end of a database whose reads do not.
const closeTimeout = 5 * time.Second

func (s *stores) close() error { return s.end(context.Background()) }

// end is close within what is left of ctx.
func (s *stores) end(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, closeTimeout)
	defer cancel()
	var errs []error
	if s.library != nil {
		errs = append(errs, s.library.Close(ctx))
	}
	if s.keys != nil {
		errs = append(errs, s.keys.Close())
	}
	return errors.Join(errs...)
}
