package app

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/access/accessdb"
	"github.com/cplieger/go/core/lifecycle"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/health/v2"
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
	"github.com/cplieger/subflux/internal/status"
)

// stores are the key file, the open databases and the sections in them.
type stores struct {
	keys     *sealed.KeyFile
	library  *statedb.Store
	accounts *sqlitestore.DB
	settings *settings.Sections
	signIn   *accounts.Settings
	backups  *statedb.Backups
	// shutOut reports whether nobody can sign in, nil while the accounts serve nobody.
	shutOut func() bool
	// locked is why nothing sealed opens, one of the codes of the key file with its facts.
	// Then keys holds no key, so nothing is sealed under another one either.
	locked status.ConditionCode
	facts  health.Facts
	// unusable is why the key file that is there cannot be used.
	unusable error
	// keyFile is what lay at the key file's path then, nil for nothing.
	keyFile fs.FileInfo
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
	defer func() {
		if rerr != nil {
			rerr = errors.Join(rerr, s.close())
		}
	}()
	if s.keys, err = openKeys(ctx, paths.Keys); errors.Is(err, errRunning) {
		return nil, err
	} else if err != nil {
		s.keys, s.locked, s.unusable = &sealed.KeyFile{}, status.CodeKeyFileUnusable, err
		s.facts.SetText(status.FactReason, health.Text(sealed.UnusableReason(err)))
	}
	c, err := s.config(paths, sites)
	if err != nil {
		return nil, err
	}
	c.Kept, c.Signs = before, []string{paths.Keys, filepath.Join(paths.Place, "subflux-*.db"), filepath.Join(paths.Place, "*", "subflux-*.db")}
	if s.backups, err = c.Backups(paths.Backups, func() *statedb.Store { return s.library }); err != nil {
		return nil, err
	}
	s.backups.CarryOut(ctx)
	if s.library, err = statedb.Open(ctx, c); err != nil {
		return nil, err
	}
	if s.library.Lost() {
		go s.sayLost(ctx, paths.Store) // a folder that does not answer holds no start up
	}
	if s.accounts, err = s.library.Accounts(); err != nil {
		return nil, err
	}
	if err := s.checkKey(ctx, paths.Keys); err != nil {
		return nil, err
	}
	return s, nil
}

// sayLost says in the log what is left of the databases that were in folder.
func (s *stores) sayLost(ctx context.Context, folder string) {
	left, err := s.library.Left(ctx)
	slog.Error("store.library.lost", "detail", "there were no databases, though subflux ran here before or a folder for backups cannot be read, so these are empty ones and no backup is made; bring a backup back, or confirm the settings to go on with nothing",
		"folder", folder, "left", left, "unread", sqlitestore.PlaceOf(err), "error", errtext.Line(err))
}

// checkKey holds the key file at path against what the databases have sealed, and makes
// one where nothing is.
func (s *stores) checkKey(ctx context.Context, path string) error {
	if s.keyFile, _ = os.Stat(path); s.locked != "" {
		slog.Error("store.key.unusable", "detail", "the key file is there and cannot be used, so no stored password or key opens and subflux goes on without them; once it is put right, subflux starts again by itself",
			"file", path, "reason", sealed.UnusableReason(s.unusable), "error", errtext.Line(s.unusable), "", errtext.Detail(s.unusable))
		return nil
	}
	keys := s.keys.Sealer()
	k, err := s.library.CheckKey(ctx, keys)
	switch there := keys.KeyIDs().Current != ""; {
	case there && k.Foreign:
		s.locked = status.CodeKeyFileForeign
		slog.Error("store.key.foreign", "detail", "the key file belongs to another subflux, so no stored password or key opens and subflux goes on without them; put its own key file back, and it starts again by itself", "file", path)
		return s.keys.Close() // so that nothing is sealed with it
	case there && !k.Newer.IsZero():
		s.locked = status.CodeKeyFileOlder
		s.facts.SetInstant(status.FactLaterKeyAt, k.Newer)
		slog.Error("store.key.older", "detail", "the key file is an older one and a later one is missing, so what was sealed since then does not open and subflux goes on without its stored passwords and keys; put the later file back, and it starts again by itself", "file", path, "later_key_at", k.Newer)
		return s.keys.Close()
	case there:
		if err != nil {
			slog.Warn("store.key.unchecked", "detail", "could not check whether the key file is the right one, so subflux goes on with it", "file", path, "error", errtext.Line(err), "", errtext.Detail(err))
		}
		return nil
	case err == nil && k.Sealed == 0:
		if err = s.keys.Create(ctx); err != nil {
			return errtext.Errorf("could not make the key file: %w", err)
		}
		_, err = s.library.CheckKey(ctx, keys) // notes it before anything is sealed with it
		return err
	default:
		s.locked = status.CodeKeyFileMissing
		slog.Error("store.key.missing", "detail", "the key file is gone, so no stored password or key opens and subflux goes on without them; put the file back, and subflux starts again by itself, or give it up with `subflux admin new-key`", "file", path)
		return nil
	}
}

// placeSealer seals the places in the lists, which end with this process while the key
// file is gone.
func (s *stores) placeSealer() *sealed.Sealer {
	if s.locked != "" {
		return sealed.NewEphemeral()
	}
	return s.keys.Sealer()
}

// newKey is accessadmin.Config.NewKey over the key file at path.
func (s *stores) newKey(ctx context.Context, path string) (sealedValues int, rerr error) {
	if _, err := os.Lstat(path); err == nil || s.locked == "" { // opening it would write it again
		return 0, accessadmin.ErrKeyThere
	}
	k, err := s.library.CheckKey(ctx, &sealed.Sealer{})
	if err != nil {
		return 0, errtext.Errorf("could not count what is sealed: %w", err)
	}
	keys, err := openKeys(ctx, path)
	if err != nil {
		return 0, err
	}
	defer func() { rerr = errors.Join(rerr, keys.Close()) }()
	if err := keys.Create(ctx); errors.Is(err, sealed.ErrKeyExists) {
		return 0, accessadmin.ErrKeyThere
	} else if err != nil {
		return 0, errtext.Errorf("could not make the key file: %w", err)
	}
	if err := s.library.NewKey(ctx, keys.Sealer()); err != nil { // the next start would take the file for a stranger's
		return 0, errors.Join(err, os.Remove(path))
	}
	return k.Sealed, nil
}

// keyWatch starts subflux again, through again, once another file lies at path than the
// one that locks it, or the one that could not be used can be.
func (s *stores) keyWatch(path string, again func()) []lifecycle.Part {
	if s.locked == "" {
		return nil
	}
	return []lifecycle.Part{{Name: "key file", Run: func(ctx context.Context) error {
		return putRight(ctx, func() bool {
			if s.locked == status.CodeKeyFileUnusable {
				keys, err := openKeys(ctx, path)
				return err == nil && keys.Close() == nil
			}
			now, _ := os.Stat(path)
			was := s.keyFile
			if was == nil || now == nil {
				return now != nil
			}
			return !os.SameFile(was, now) || was.Size() != now.Size() || !was.ModTime().Equal(now.ModTime())
		}, again)
	}}}
}

// sayLocked raises why nothing sealed opens, if so. path is where the key file has to be.
func (s *stores) sayLocked(st *status.Store, path string) {
	if s.locked == "" {
		return
	}
	s.facts.SetText(status.FactPath, health.Text(path))
	st.Report(s.locked, "", true, s.facts)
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
		Chosen: s.settings.All, SignIn: s.signIn.All, KeepAll: s.keepAll,
		KeyGone: func() bool { return s.keyGone(paths.Keys) },
	}, nil
}

// keepAll reports that no backup may go: nobody can sign in to stop that, or perhaps nobody,
// since the codes of an authenticator app need the key file.
func (s *stores) keepAll() bool { return s.locked != "" || s.shutOut == nil || s.shutOut() }

// keysWait bounds the wait for the key file, which a running subflux holds until
// it has ended.
var keysWait = 5 * time.Second

var errRunning = errtext.New("subflux is running on these files already; stop it first, but only with its key file in its place, or the key is lost")

// openKeys opens the key file at path, which holds no key where none is.
func openKeys(ctx context.Context, path string) (*sealed.KeyFile, error) {
	ctx, cancel := context.WithTimeout(ctx, keysWait)
	defer cancel()
	keys, err := sealed.OpenKeyFile(ctx, path, sealed.WithLogger(slog.Default()))
	if errors.Is(err, sealed.ErrKeyFileInUse) {
		return nil, errRunning
	}
	if err != nil {
		return nil, errtext.Errorf("could not open the key file: %w", errtext.Wrap(err, keyWords))
	}
	return keys, nil
}

// keyGone reports whether subflux holds a key that is not in its place at path, so that it
// is lost once subflux ends.
func (s *stores) keyGone(path string) bool {
	ours := s.keys.Sealer().KeyIDs().Current
	if ours == "" {
		return false
	}
	there, err := readKey(path)
	return err != nil || there != ours
}

// readKey names the key that lies at path now.
func readKey(path string) (string, error) {
	ctx, stop := context.WithTimeout(context.Background(), keysWait)
	defer stop()
	k, err := sealed.OpenKeyFileReadOnly(ctx, path, sealed.WithLogger(slog.New(slog.DiscardHandler)))
	if err != nil {
		return "", err
	}
	return k.KeyIDs().Current, nil
}

// keyWords are what a person reads for a key file that is there and cannot be used.
func keyWords(err error) (errtext.Said, bool) {
	switch {
	case errors.Is(err, sealed.ErrKeyFileFormat):
		return errtext.Say("it is damaged, so put a copy of it in its place"), true
	case errors.Is(err, sealed.ErrUnsafeKeyFile):
		return errtext.Say("it is a link or belongs to another user than subflux runs as"), true
	}
	return errtext.Said{}, false
}

// AllowHosts puts names in the place of the further names subflux answers for. The
// address stays: passkeys and single sign-on hang on it.
func (s *stores) AllowHosts(ctx context.Context, names []string) error {
	return s.changeReach(ctx, adminsock.AllowedHosts.String(), func(r *accounts.Reach) { r.Names = append([]string{}, names...) }, reachNames)
}

// TrustProxies puts proxies in the place of the trusted ones.
func (s *stores) TrustProxies(ctx context.Context, proxies []string) error {
	return s.changeReach(ctx, adminsock.TrustedProxies.String(), func(r *accounts.Reach) { r.TrustedProxies = append([]string{}, proxies...) }, reachProxies)
}

// addProxy trusts proxy too.
func (s *stores) addProxy(ctx context.Context, proxy string) error {
	return s.changeReach(ctx, "set-address", func(r *accounts.Reach) {
		if !slices.Contains(r.TrustedProxies, proxy) {
			r.TrustedProxies = append(r.TrustedProxies, proxy)
		}
	}, reachProxies)
}

// resetReach is accessadmin.Config.ResetReach. The address stays.
func (s *stores) resetReach(ctx context.Context) error {
	return s.changeReach(ctx, "reset-reach", func(r *accounts.Reach) { r.Names, r.TrustedProxies = []string{}, []string{} }, reachNames, reachProxies)
}

// The fields of accounts.Reach that a command on the server sets.
const (
	reachNames   = "names"
	reachProxies = "trusted_proxies"
)

// changeReach sets fields by change, also where nobody can read what is stored in them.
func (s *stores) changeReach(ctx context.Context, by string, change func(*accounts.Reach), fields ...string) error {
	err := s.accounts.Save(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := s.signIn.Reach.Repair(ctx, tx, "subflux admin "+by, func(r *accounts.Reach) error {
			change(r)
			return nil
		}, fields...)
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
