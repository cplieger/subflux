package app

import (
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/access"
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
	if hasCondition(again.Status, status.CodeStore) {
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
