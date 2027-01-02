package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/status"
)

// TestBackupCalls: a key starts a backup, somebody signed in chooses its folder and
// brings it back, and subflux starts again with what was in it.
func TestBackupCalls(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := sourcesBoot(t, nil)
	b.jar = jar
	owner(t, b)
	key := apiKey(t, b, access.RightSettings, access.RightView)
	share := filepath.Join(b.paths.Place, "nas")
	if err := os.MkdirAll(share, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, doc := sendAPI(t, b, http.MethodPost, "/api/backups/move", "", `{"folder":"nas"}`); code/100 != 2 {
		t.Fatalf("the folder = %d %v", code, doc)
	}

	b.jar = nil
	if code, doc := sendAPI(t, b, http.MethodPost, "/api/backups/restore", key, `{"run":"any"}`); code != http.StatusForbidden || doc["code"] != "person_required" {
		t.Errorf("a key that brings one back = %d %v, want 403 person_required", code, doc["code"])
	}
	saveSection(t, b, "/api/settings/general", key, `{"time_zone":"Europe/Paris"}`)
	if _, state := askAPI(t, b, "/api/backups/state", key); state["time_zone"] != "Europe/Paris" {
		t.Errorf("the hour of the backups is one in %v, want the zone just saved", state["time_zone"])
	}
	if _, now := askAPI(t, b, "/api/status", key); now["time_zone"] != "Europe/Paris" {
		t.Errorf("the status says the zone %v, want the one just saved", now["time_zone"])
	}
	saveSection(t, b, "/api/settings/backups", key, `{"hour":4,"nightly":8,"by_hand":7,"by_key":3}`)
	if _, state := askAPI(t, b, "/api/backups/state", key); fmt.Sprint(state["settings"]) != "map[by_hand:7 by_key:3 hour:4 nightly:8]" {
		t.Errorf("the state of the backups says %v, want what was just saved", state["settings"])
	}
	for _, folder := range []string{"", "nas"} {
		if code, doc := sendAPI(t, b, http.MethodPost, "/api/backups/move", key, `{"folder":"`+folder+`"}`); code/100 != 2 {
			t.Errorf("a key that chooses the folder %q = %d %v, want it taken", folder, code, doc)
		}
	}
	_, now := askAPI(t, b, "/api/settings/backups", key)
	if code, doc := sendAPI(t, b, http.MethodPut, "/api/settings/backups", key, `{"value":{"hour":4,"nightly":2,"by_hand":7,"by_key":3}}`, "If-Match", fmt.Sprintf("%q", now["tag"])); code != http.StatusForbidden || doc["code"] != "person_required" {
		t.Errorf("a key that keeps fewer = %d %v, want 403 person_required, since some would be deleted", code, doc["code"])
	}
	code, made := sendAPI(t, b, http.MethodPost, "/api/backups/make", key, "")
	attempt, _ := made["attempt"].(string)
	if code != http.StatusAccepted || attempt == "" {
		t.Fatalf("a backup by a key = %d %v", code, made)
	}
	b.jar = jar // a key may not ask this often
	if hasCondition(b.Status, status.CodeUnconfirmed) {
		t.Error("a new subflux asks somebody to confirm settings that nobody has made")
	}
	saveSection(t, b, "/api/settings/backups", "", `{"hour":3,"nightly":7,"by_hand":7,"by_key":3}`)
	if !eventually(func() bool {
		_, made = askAPI(t, b, "/api/backups/attempts/"+attempt, "")
		return made["ended"] != nil
	}) || made["failed"] != nil || len(copies(t, share)) < 2 {
		t.Fatalf("the attempt ended as %v with %q in the chosen folder", made, copies(t, share))
	}
	saveSection(t, b, "/api/settings/general", "", `{"time_zone":"Asia/Tokyo"}`)

	code, asked := sendAPI(t, b, http.MethodPost, "/api/backups/restore", "", `{"run":"`+made["run"].(string)+`"}`)
	if code != http.StatusAccepted {
		t.Fatalf("bringing it back = %d %v", code, asked)
	}
	if err := b.wait(t); err != nil {
		t.Fatalf("Run = %v, want an end that Docker starts again after", err)
	}
	again := boot(t, nil, func(c *Config) { c.Paths, c.Orders = b.paths, tvdbOnly })
	again.jar, again.hint = jar, b.hint
	_, state := askAPI(t, again, "/api/backups/state", "")
	change, _ := state["change"].(map[string]any)
	if change["ended"] == nil || change["refused"] != nil || change["asked"] != asked["asked"] || change["by"] != "somebody@home" {
		t.Errorf("the state says %v, want it done for whoever asked at %v", change, asked["asked"])
	}
	if _, general := askAPI(t, again, "/api/settings/general", ""); general["value"].(map[string]any)["time_zone"] != "Europe/Paris" {
		t.Errorf("the settings are %v, want as in the backup", general["value"])
	}

	facts, waits := conditionFacts(again.Status, status.CodeUnconfirmed)
	if text := fmt.Sprint(facts); !waits || !strings.Contains(text, "deletes") {
		t.Errorf("after the restore %v waits for a yes (%v), want deleting old backups alone", text, waits)
	}
	_, list := askAPI(t, again, "/api/settings/sections", "")
	if code, doc := sendAPI(t, again, http.MethodPost, "/api/settings/confirm", "", "", "If-Match", `"`+list["tag"].(string)+`"`); code != http.StatusNoContent {
		t.Errorf("saying that the settings are right = %d %v", code, doc)
	}
	if !eventually(func() bool { return !hasCondition(again.Status, status.CodeUnconfirmed) }) {
		t.Error("the condition stays after the yes")
	}

	if err := os.Rename(share, filepath.Join(t.TempDir(), "away")); err != nil { // a backup may be on its way into it
		t.Fatal(err)
	}
	again.jar = nil
	if code, doc := askAPI(t, again, "/api/backups/runs", key); code != http.StatusConflict || doc["code"] != "backup_folder_gone" {
		t.Errorf("the list without its share = %d %v, want 409 backup_folder_gone", code, doc["code"])
	}
	if hasCondition(again.Status, sqlitestore.CondUnreadable) {
		t.Error("a share that is away counts as a fault of the database")
	}
}

// TestRestoreShowsSettings: a backup brought back on the command line ends with the
// settings that count from then on, and with no secret.
func TestRestoreShowsSettings(t *testing.T) {
	b := sourcesBoot(t, nil)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b.jar = jar
	owner(t, b)
	if code, doc := sendAPI(t, b, http.MethodPost, "/api/sources", "", `{"id":"tv","api_key":"made-up-sentinel","type":"sonarr","path_mappings":[],"enabled":false,"url":"http://one.invalid"}`); code != http.StatusCreated {
		t.Fatalf("a source = %d %v", code, doc)
	}
	saveSection(t, b, "/api/settings/general", "", `{"time_zone":"Europe/Paris"}`)
	stop := func(b *booted) {
		t.Helper()
		b.cancel()
		if err := b.wait(t); err != nil {
			t.Fatal(err)
		}
	}
	stop(b)
	command := func(args ...string) string {
		t.Helper()
		var out, said strings.Builder
		if code := StoreCommand(t.Context(), &b.paths, args, &out, &said); code != 0 {
			t.Fatalf("store %q = %d: %s", args, code, said.String())
		}
		return out.String()
	}
	command("backup")
	library := slices.DeleteFunc(copies(t, b.paths.Backups), func(name string) bool { return strings.Contains(filepath.Base(name), "accounts") })
	if len(library) == 0 {
		t.Fatal("there is no backup of the library")
	}
	again := boot(t, nil, func(c *Config) { c.Paths, c.Orders = b.paths, tvdbOnly })
	again.jar, again.hint = jar, b.hint
	saveSection(t, again, "/api/settings/general", "", `{"time_zone":"Asia/Tokyo"}`)
	stop(again)
	shows := func(said, zone, other string) {
		t.Helper()
		if !strings.Contains(said, zone) || strings.Contains(said, other) || !strings.Contains(said, "reach") || strings.Contains(said, "made-up-sentinel") {
			t.Errorf("the command ends with %s\nwant the time zone %s, how subflux is reached, and no key", said, zone)
		}
	}
	shows(command("restore", filepath.Base(slices.Max(library))), "Europe/Paris", "Asia/Tokyo")
	shows(command("back"), "Asia/Tokyo", "Europe/Paris")
}

// TestRestoredAccountsGetBackups: after the accounts came from a backup, where nobody can sign
// in, the nightly backups go on and no older one is removed.
func TestRestoredAccountsGetBackups(t *testing.T) {
	b := boot(t, nil, nil)
	owner(t, b)
	if !b.Accounts.SetUp(t.Context()) || b.Accounts.ShutOut() {
		t.Error("nobody can sign in after the setup")
	}
	b.cancel()
	if err := b.wait(t); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) {
		t.Helper()
		var said strings.Builder
		if code := StoreCommand(t.Context(), &b.paths, args, io.Discard, &said); code != 0 {
			t.Fatalf("store %q = %d: %s", args, code, said.String())
		}
	}
	command("backup")
	lost, err := filepath.Glob(filepath.Join(b.paths.Store, "*accounts*.db*"))
	if err != nil || len(lost) == 0 {
		t.Fatalf("the files of the accounts are %q, %v", lost, err)
	}
	for _, file := range lost {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	made := slices.DeleteFunc(copies(t, b.paths.Backups), func(name string) bool { return !strings.Contains(filepath.Base(name), "accounts") })
	command("restore", filepath.Base(slices.Max(made)))
	again := boot(t, nil, func(c *Config) { c.Paths = b.paths })
	if !again.Accounts.SetUp(t.Context()) {
		t.Error("the nightly backups wait until somebody sets subflux up")
	}
	if !again.Accounts.ShutOut() {
		t.Error("the backups from before are removed by number, though nobody can sign in")
	}
}

// TestLossUntilChosen: empty databases in the place of lost ones count as that over a
// restart, and no backup is made, until somebody brings one back or confirms the settings.
func TestLossUntilChosen(t *testing.T) {
	was := healthTick
	healthTick = 20 * time.Millisecond
	t.Cleanup(func() { healthTick = was })
	for _, way := range []string{"a backup", "nothing"} {
		t.Run(way, func(t *testing.T) {
			signedIn := func(b *booted) {
				t.Helper()
				jar, err := cookiejar.New(nil)
				if err != nil {
					t.Fatal(err)
				}
				b.jar = jar
				owner(t, b)
			}
			stop := func(b *booted) {
				t.Helper()
				b.cancel()
				if err := b.wait(t); err != nil {
					t.Fatal(err)
				}
			}
			b := boot(t, nil, nil)
			signedIn(b)
			saveSection(t, b, "/api/settings/general", "", `{"time_zone":"Europe/Paris"}`)
			stop(b)
			if code := StoreCommand(t.Context(), &b.paths, []string{"backup"}, io.Discard, io.Discard); code != 0 {
				t.Fatalf("store backup = %d", code)
			}
			good := copies(t, b.paths.Backups)
			if err := os.RemoveAll(b.paths.Store); err != nil {
				t.Fatal(err)
			}
			same := func(c *Config) { c.Paths = b.paths }
			lost := func(b *booted) bool {
				return hasCondition(b.Status, sqlitestore.CondLost, "subflux") && hasCondition(b.Status, sqlitestore.CondLost, "accounts")
			}
			stop(boot(t, nil, same))
			again := boot(t, nil, same)
			if !eventually(func() bool { return lost(again) }) {
				t.Fatal("the next start takes the empty databases for the right ones, and nobody has said so")
			}
			signedIn(again)
			saveSection(t, again, "/api/settings/backups", "", `{"hour":4,"nightly":7,"by_hand":7,"by_key":3}`)
			if _, list := askAPI(t, again, "/api/settings/sections", ""); list["confirmed"] != false {
				t.Errorf("a save counts as the yes to go on with nothing: %v", list["confirmed"])
			}
			code, made := sendAPI(t, again, http.MethodPost, "/api/backups/make", "", "")
			if code != http.StatusAccepted {
				t.Fatalf("a backup by hand = %d %v", code, made)
			}
			if at := "/api/backups/attempts/" + made["attempt"].(string); !eventually(func() bool { _, made = askAPI(t, again, at, ""); return made["ended"] != nil }) || made["failed"] == nil {
				t.Errorf("a backup of the empty databases was made: %v", made)
			}
			if !lost(again) || !slices.Equal(copies(t, b.paths.Backups), good) {
				t.Errorf("lost: %v, with the backups %v, want it to stand until somebody has chosen, with %v", lost(again), copies(t, b.paths.Backups), good)
			}
			if way == "nothing" {
				_, list := askAPI(t, again, "/api/settings/sections", "")
				if code, doc := sendAPI(t, again, http.MethodPost, "/api/settings/confirm", "", "", "If-Match", `"`+list["tag"].(string)+`"`); code != http.StatusNoContent {
					t.Fatalf("confirm = %d %v", code, doc)
				}
				if !eventually(func() bool {
					return !hasCondition(again.Status, sqlitestore.CondLost, "subflux") && !hasCondition(again.Status, sqlitestore.CondLost, "accounts")
				}) {
					t.Error("the databases still count as lost after somebody has confirmed the settings")
				}
				return
			}
			_, list := askAPI(t, again, "/api/backups/runs", "")
			runs, _ := list["runs"].([]any)
			if len(runs) != 1 {
				t.Fatalf("the backups are %v, want the one from before", list)
			}
			run := runs[0].(map[string]any)
			words := func(agreed ...string) string {
				return fmt.Sprintf(`{"run":%q,"agreed":["%s"]}`, run["run"], strings.Join(agreed, `","`))
			}
			if code, doc := sendAPI(t, again, http.MethodPost, "/api/backups/restore", "", fmt.Sprintf(`{"run":%q}`, run["run"])); code != http.StatusConflict || doc["code"] != "backup_not_agreed" {
				t.Errorf("without a yes to other_store = %d %v", code, doc)
			}
			key := func(from, to string) {
				t.Helper()
				if err := os.Rename(from, to); err != nil {
					t.Fatal(err)
				}
			}
			key(again.paths.Keys, again.paths.Keys+".away")
			if code, doc := sendAPI(t, again, http.MethodPost, "/api/backups/restore", "", words("other_store")); code != http.StatusConflict || doc["code"] != "backup_key_file_gone" {
				t.Errorf("a start that would lose the key = %d %v", code, doc)
			}
			key(again.paths.Keys+".away", again.paths.Keys)
			if code, doc := sendAPI(t, again, http.MethodPost, "/api/backups/restore", "", words("other_store")); code != http.StatusAccepted {
				t.Fatalf("bringing the backup back = %d %v, it asks %v", code, doc, run["asks"])
			}
			if err := again.wait(t); err != nil {
				t.Fatal(err)
			}
			back := boot(t, nil, same)
			signIn := `{"username":"somebody@home","password":"a long enough sentence for a test"}`
			if back.jar = again.jar; back.Store.Lost() {
				t.Error("the databases still count as lost after a backup was brought back")
			}
			if code, doc := sendAPI(t, back, http.MethodPost, "/api/auth/login/password", "", signIn); code != http.StatusOK {
				t.Fatalf("signing in = %d %v", code, doc)
			}
			if code, general := askAPI(t, back, "/api/settings/general", ""); code != http.StatusOK || general["value"].(map[string]any)["time_zone"] != "Europe/Paris" {
				t.Errorf("after the restore the settings are %d %v", code, general)
			}
		})
	}
}

// TestKeyGone: a stop loses the key while nothing, another key or a damaged file is in its
// place, and a subflux that holds none has none to lose.
func TestKeyGone(t *testing.T) {
	paths, other := testPaths(t, t.TempDir()), testPaths(t, t.TempDir())
	s, strange := openAll(t, paths), openAll(t, other)
	t.Cleanup(func() { _ = errors.Join(s.close(), strange.close()) })
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	ours, theirs := read(paths.Keys), read(other.Keys)
	for _, c := range []struct {
		name string
		lies []byte
		gone bool
	}{{"its own file", ours, false}, {"none", nil, true}, {"another one", theirs, true}, {"a damaged one", []byte("no key"), true}, {"its own again", ours, false}} {
		if err := os.Remove(paths.Keys); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		if c.lies != nil {
			if err := os.WriteFile(paths.Keys, c.lies, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := s.keyGone(paths.Keys); got != c.gone {
			t.Errorf("%s: the key counts as gone: %v, want %v", c.name, got, c.gone)
		}
	}
	none := &stores{keys: &sealed.KeyFile{}}
	if none.keyGone(filepath.Join(t.TempDir(), "nothing")) {
		t.Error("a subflux without a key has one to lose")
	}
}

// TestBackupsHearThatNobodyCanSignIn: they then keep every backup, which the library writes
// down beside the databases.
func TestBackupsHearThatNobodyCanSignIn(t *testing.T) {
	paths := testPaths(t, t.TempDir())
	s := openAll(t, paths)
	t.Cleanup(func() { _ = s.close() })
	if _, err := newAccounts(t.Context(), &process{stores: s}, noProxies); err != nil {
		t.Fatal(err)
	}
	told := func() bool {
		s.backups.Due(t.Context(), time.Now(), 2)
		_, err := os.Stat(filepath.Join(paths.Store, "keep-all.json"))
		return err == nil
	}
	if told() {
		t.Error("every backup stays while people can sign in")
	}
	if err := s.accounts.Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := tx.ExecContext(ctx, "alter table access_users rename to lost")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !told() {
		t.Error("old backups go though nobody can sign in")
	}
}

// TestAMountThatCannotBeRead: a first start goes on beside a folder that may hold backups and
// cannot be read, and says that nobody knows whether subflux ran here before.
func TestAMountThatCannotBeRead(t *testing.T) {
	paths := testPaths(t, t.TempDir())
	if err := os.MkdirAll(paths.Place, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nas", filepath.Join(paths.Place, "nas")); err != nil { // leads to itself
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	b := boot(t, nil, func(c *Config) { c.Paths, c.LogOutput = paths, logs })
	if !b.Store.Lost() || !eventually(func() bool { return strings.Contains(logs.String(), `"unread":"`+filepath.Join(paths.Place, "nas")) }) {
		t.Errorf("the databases count as new: %v, and the log is %s", !b.Store.Lost(), logs)
	}
}

// TestBackupsOnAMount: with all of its own folder gone, backups in a folder below /backups
// say that subflux ran here before, and those of another app do not.
func TestBackupsOnAMount(t *testing.T) {
	for name, lost := range map[string]bool{"subflux-20270101T030000Z.db": true, "notes-20270101T030000Z.db": false} {
		paths := testPaths(t, t.TempDir())
		at := filepath.Join(paths.Place, "nas", name)
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte("SQLite format 3\x00"), 0o600); err != nil {
			t.Fatal(err)
		}
		logs := &syncBuffer{}
		b := boot(t, nil, func(c *Config) { c.Paths, c.LogOutput = paths, logs })
		named := func() bool { return strings.Contains(logs.String(), filepath.Dir(at)) }
		if b.Store.Lost() != lost || lost && !eventually(named) || !lost && named() {
			t.Errorf("beside %s the databases count as lost: %v, want %v, and the log names the folder", name, b.Store.Lost(), lost)
		}
	}
}
