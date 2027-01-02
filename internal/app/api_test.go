package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/totp"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
)

// owner makes the first account through the API, as a person does at the first
// start: with the code the server shows.
func owner(t *testing.T, b *booted) {
	t.Helper()
	code := onServer(t, b, "setup-token")
	body := `{"token":"` + code + `","username":"somebody@home","password":"a long enough sentence for a test"}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+b.addr+"/api/auth/setup/password", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Wire-Version", "1.0")
	resp, err := bundleClient(t, b).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if answer, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("the first owner = %d %s, %v", resp.StatusCode, answer, err)
	}
	b.hint = resp.Header.Get("Account-Hint")
}

// onServer runs a command for the accounts in the container, and answers the
// secret it prints.
func onServer(t *testing.T, b *booted, args ...string) string {
	t.Helper()
	var out, said bytes.Buffer
	if code := accessadmin.Run(t.Context(), accessadmin.Command{Program: "subflux", Socket: b.paths.Socket, Args: args, Stdout: &out, Stderr: &said}); code != 0 {
		t.Fatalf("subflux admin %q = %d, %s", args, code, said.String())
	}
	return strings.TrimSpace(out.String())
}

// apiKey is a new key of the owner with rights, made on the server.
func apiKey(t *testing.T, b *booted, rights ...string) string {
	t.Helper()
	args := []string{"create-key", "--label", strings.Join(rights, " and "), "somebody@home"}
	for _, r := range rights {
		args = append(args, "--right", r)
	}
	return onServer(t, b, args...)
}

// askAPI is GET path of b's API with key, none when it is empty.
func askAPI(t *testing.T, b *booted, path, key string) (int, map[string]any) {
	t.Helper()
	return sendAPI(t, b, http.MethodGet, path, key, "")
}

// sendAPI sends body to a call of b's API as a program does.
func sendAPI(t *testing.T, b *booted, method, path, key, body string, header ...string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, "https://"+b.addr+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Wire-Version", "1.0")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if b.jar != nil {
		req.Header.Set("Account-Expect", b.hint)
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	req.Host = req.Header.Get("Host") // "" is the address
	if path == "/api/sources" {
		req.Header.Set("Idempotency-Key", `"`+rand.Text()+`"`)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := bundleClient(t, b).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if b.jar != nil {
		b.hint = resp.Header.Get("Account-Hint")
	}
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, doc
	}
	if err := json.Unmarshal(answer, &doc); err != nil {
		t.Fatalf("%s %s = %d %q: %v", method, path, resp.StatusCode, answer, err)
	}
	return resp.StatusCode, doc
}

// saveSection puts value into the section at path, under the tag it has now.
func saveSection(t *testing.T, b *booted, path, key, value string) {
	t.Helper()
	got, was := askAPI(t, b, path, key)
	tag, _ := was["tag"].(string)
	if tag == "" {
		t.Fatalf("GET %s = %d %v", path, got, was)
	}
	if status, doc := sendAPI(t, b, http.MethodPut, path, key, `{"value":`+value+`}`, "If-Match", `"`+tag+`"`); status != http.StatusOK || doc["tag"] == tag {
		t.Fatalf("PUT %s = %d %v", path, status, doc)
	}
}

// TestSetupAtHome: a new install is set up from home without a code, until a backup is
// there, which may hold people. It may be put there while subflux waits.
func TestSetupAtHome(t *testing.T) {
	for name, folder := range map[string]func(*Paths) string{
		"in subflux's own folder": func(p *Paths) string { return p.Backups },
		"on a share":              func(p *Paths) string { return filepath.Join(p.Place, "nas") },
	} {
		t.Run(name, func(t *testing.T) {
			b := boot(t, nil, nil)
			asks := func() any {
				_, state := askAPI(t, b, "/api/auth/state", "")
				return state["setup_token_required"]
			}
			if got := asks(); got != false {
				t.Errorf("a new one: setup_token_required = %v", got)
			}
			at := filepath.Join(folder(&b.paths), "subflux-20261201T010000Z.db")
			if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o700), os.WriteFile(at, []byte("SQLite format 3\x00 and cut off"), 0o600)); err != nil {
				t.Fatal(err)
			}
			if got := asks(); got != true {
				t.Errorf("beside a backup: setup_token_required = %v", got)
			}
		})
	}
}

// TestSettingsMove: what a person has set up goes to another machine in a file, the
// sources and media servers too, and only the keys have to be given again.
func TestSettingsMove(t *testing.T) {
	const paths = `"path_mappings":[{"from":"/tv","to":"/media/tv"}]`
	from := sourcesBoot(t, nil)
	owner(t, from)
	key := apiKey(t, from, access.RightSettings, access.RightConnections)
	saveSection(t, from, "/api/settings/scan", key, `{"change_interval_ms":60000,"whole_interval_ms":86400000}`)
	for path, body := range map[string]string{
		"/api/sources":       `{"id":"shows","type":"sonarr","url":"http://127.0.0.1:9","api_key":"0123456789abcdef0123456789abcdef","enabled":true,"exclude_tags":["mine"],` + paths + `}`,
		"/api/media-servers": `{"id":"player","type":"jellyfin","url":"http://127.0.0.1:9","api_key":"0123456789abcdef0123456789abcdef","enabled":false,` + paths + `}`,
	} {
		if status, doc := sendAPI(t, from, http.MethodPost, path, key, body, "Idempotency-Key", `"`+rand.Text()+`"`); status != http.StatusCreated {
			t.Fatalf("POST %s = %d %v", path, status, doc)
		}
	}
	_, file := askAPI(t, from, "/api/settings/export", key)
	text, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(text), "0123456789abcdef") {
		t.Error("the file holds a key")
	}

	to := sourcesBoot(t, nil)
	owner(t, to)
	key = apiKey(t, to, access.RightSettings, access.RightConnections)
	for range 2 { // the second time everything is there
		if status, doc := sendAPI(t, to, http.MethodPost, "/api/settings/import", key, string(text)); status != http.StatusOK {
			t.Fatalf("import = %d %v", status, doc)
		}
	}
	for path, want := range map[string]string{
		"/api/sources/shows":        "map[from:/tv to:/media/tv]] true [mine]",
		"/api/media-servers/player": "map[from:/tv to:/media/tv]] false <nil>",
	} {
		_, got := askAPI(t, to, path, key)
		if got["url"] != "http://127.0.0.1:9" || got["api_key"] != "again" || fmt.Sprint(got["path_mappings"], got["enabled"], got["exclude_tags"]) != "["+want {
			t.Errorf("%s = %v, want it as it was, waiting for its key", path, got)
		}
	}
	if _, scan := askAPI(t, to, "/api/settings/scan", key); fmt.Sprint(scan["value"]) != "map[change_interval_ms:60000 whole_interval_ms:8.64e+07]" {
		t.Errorf("the timetable = %v", scan["value"])
	}
	wrong := strings.Replace(string(text), `"kind":"sonarr"`, `"kind":"lidarr"`, 1)
	wrong = strings.Replace(wrong, `"id":"shows"`, `"id":"other"`, 1)
	if status, doc := sendAPI(t, to, http.MethodPost, "/api/settings/import", key, wrong); status != http.StatusBadRequest || !strings.Contains(fmt.Sprint(doc["fields"]), "sources[0].type") {
		t.Errorf("a source of no known type = %d %v, want it named by its place", status, doc)
	}
}

// TestSetupAfterReset: accounts somebody has reset are not for the first who comes,
// also at home.
func TestSetupAfterReset(t *testing.T) {
	paths := testPaths(t, t.TempDir())
	if err := openAll(t, paths).close(); err != nil {
		t.Fatal(err)
	}
	var out, said bytes.Buffer
	if code := StoreCommand(t.Context(), &paths, []string{"reset", "accounts"}, &out, &said); code != 0 {
		t.Fatalf("store reset accounts = %d, %s %s", code, out.String(), said.String())
	}
	asked := func(t *testing.T, b *booted) {
		t.Helper()
		if _, state := askAPI(t, b, "/api/auth/state", ""); state["setup_token_required"] != true {
			t.Errorf("%v, want the code asked for", state)
		}
	}
	t.Run("what the reset replaced is there", func(t *testing.T) {
		asked(t, boot(t, nil, func(c *Config) { c.Paths = paths }))
	})
	t.Run("only a library is left", func(t *testing.T) {
		b := boot(t, func(s *stores) { statedbtest.AddSources(t, s.library, "tv") }, nil)
		if _, state := askAPI(t, b, "/api/auth/state", ""); state["setup_token_required"] != false {
			t.Errorf("%v, want no code asked for at home", state)
		}
	})
}

// TestSecurityCalls: how people sign in is an owner's to change, in person.
func TestSecurityCalls(t *testing.T) {
	b := sourcesBoot(t, nil)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b.jar = jar
	owner(t, b)
	key := apiKey(t, b, access.RightSettings)
	b.jar = nil
	if status, doc := askAPI(t, b, "/api/signin/reach", key); status != http.StatusForbidden || doc["code"] != "person_required" {
		t.Errorf("with a key = %d %v, want 403 person_required", status, doc["code"])
	}
	b.jar = jar
	if _, doc := askAPI(t, b, "/api/signin/reach", ""); fmt.Sprint(doc["value"]) != "map[address: names:[] trusted_proxies:[]]" {
		t.Errorf("before anybody saved = %v, want empty lists", doc["value"])
	}
	saveSection(t, b, "/api/signin/reach", "", `{"address":"","names":["subflux.example"],"trusted_proxies":[]}`)
	if !eventually(func() bool {
		code, _, _ := get(t, bundleClient(t, b), "https://"+b.addr+"/", "subflux.example")
		return code == http.StatusOK
	}) {
		t.Fatal("the name is not in force")
	}
	_, reach := askAPI(t, b, "/api/signin/reach", "")
	jar.SetCookies(&url.URL{Scheme: "https", Host: "subflux.example"}, jar.Cookies(&url.URL{Scheme: "https", Host: b.addr}))
	if status, doc := sendAPI(t, b, http.MethodPut, "/api/signin/reach", "", `{"value":{"address":"","names":[],"trusted_proxies":[]}}`,
		"If-Match", `"`+reach["tag"].(string)+`"`, "Host", "subflux.example"); status != http.StatusBadRequest || !strings.Contains(fmt.Sprint(doc["fields"]), "name_in_use") {
		t.Errorf("the name of the request itself taken away = %d %v, want name_in_use", status, doc)
	}
	_, was := askAPI(t, b, "/api/signin/single_sign_on", "")
	sso := `{"value":{"issuer":"https://login.example","client_id":"subflux","provider_name":"Login","allowed_groups":[],"enabled":true,"auto_provision":false,"ask_hourly":true},"secrets":{"client_secret":"a-secret"}}`
	if status, doc := sendAPI(t, b, http.MethodPut, "/api/signin/single_sign_on", "", sso, "If-Match", `"`+was["tag"].(string)+`"`); status != http.StatusBadRequest || !strings.Contains(fmt.Sprint(doc["fields"]), "address_missing") {
		t.Errorf("single sign-on without an address = %d %v, want address_missing", status, doc)
	}
	saveSection(t, b, "/api/signin/reach", "", `{"address":"https://subflux.example","names":["subflux.example"],"trusted_proxies":[]}`)
	bare := strings.Replace(sso, `,"secrets":{"client_secret":"a-secret"}`, "", 1)
	if status, doc := sendAPI(t, b, http.MethodPut, "/api/signin/single_sign_on", "", bare, "If-Match", `"`+was["tag"].(string)+`"`); status != http.StatusBadRequest || !strings.Contains(fmt.Sprint(doc["fields"]), "secrets.client_secret") {
		t.Errorf("single sign-on without its secret = %d %v, want the secret asked for", status, doc)
	}
	if status, doc := sendAPI(t, b, http.MethodPost, "/api/signin/reach/check", "", `{"value":{"address":"https://subflux.example","names":["subflux.example"],"trusted_proxies":["`+ownAddress(t)+`"]}}`); status != http.StatusOK || !strings.Contains(fmt.Sprint(doc["warnings"]), "proxy_is_gateway") {
		t.Errorf("an address of the host as a proxy = %d %v, want a warning", status, doc)
	}
	if status, doc := sendAPI(t, b, http.MethodPost, "/api/auth/sso/apply", "", `{"mode":"alongside"}`); status/100 != 2 {
		t.Errorf("both ways to sign in, chosen as the guide says = %d %v", status, doc)
	}
	_, changes := askAPI(t, b, "/api/signin/changes", "")
	if items, _ := changes["items"].([]any); len(items) != 2 || !strings.Contains(fmt.Sprint(items[0]), "somebody@home") {
		t.Errorf("the history = %v, want the two saves and who made them", changes)
	}
}

// TestOwnerMovesASource: an owner who has just signed in gives a source another address and
// keeps its key, and a program with the right to connect does not.
func TestOwnerMovesASource(t *testing.T) {
	logs := &syncBuffer{}
	b := boot(t, nil, func(c *Config) { c.Orders, c.LogOutput = tvdbOnly, logs })
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b.jar = jar
	owner(t, b)
	program := apiKey(t, b, access.RightConnections)
	const at = `"type":"sonarr","path_mappings":[],"enabled":false,"url":"http://`
	_, added := sendAPI(t, b, http.MethodPost, "/api/sources", "", `{"id":"tv","api_key":"a-key",`+at+`one.invalid"}`)
	move := func(key string) (int, map[string]any) {
		return sendAPI(t, b, http.MethodPut, "/api/sources/tv", key, `{`+at+`two.invalid"}`, "If-Match", fmt.Sprintf("%q", added["tag"]))
	}
	b.jar = nil
	if status, doc := move(program); status != http.StatusBadRequest || !strings.Contains(fmt.Sprint(doc["fields"]), "api_key") {
		t.Errorf("a program = %d %v, want the key asked for", status, doc)
	}
	b.jar = jar
	signedIn := func(earlier time.Duration) {
		if err := b.stores.accounts.Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, err := tx.ExecContext(ctx, "update access_sessions set auth_time = auth_time - ?1, step_up_time = step_up_time - ?1", earlier.Milliseconds())
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	signedIn(time.Hour)
	if status, doc := move(""); status != http.StatusForbidden || doc["code"] != "auth_recent_auth_required" {
		t.Errorf("the owner, an hour after the sign-in = %d %v, want it asked for again", status, doc)
	}
	if strings.Contains(logs.String(), "connection.key.moved") {
		t.Error("the log says that the key goes elsewhere, and nothing was saved")
	}
	signedIn(-time.Hour)
	if status, doc := move(""); status != http.StatusOK || doc["api_key"] != "usable" || doc["url"] != "http://two.invalid" {
		t.Errorf("the owner = %d %v, want the new address and the key kept", status, doc)
	}
	if _, line, _ := strings.Cut(logs.String(), `"connection.key.moved"`); !strings.Contains(line, `"address":"http://two.invalid"`) || !strings.Contains(line, `"by":"`) {
		t.Errorf("the log says %q, want the new address and who", line)
	}
}

// TestAPI: a program with a key sees what its rights show, from a new install to
// one that reads its library.
func TestAPI(t *testing.T) {
	srv := arrtest.Load(t, filepath.Join("..", "mediasource", "sonarr", "testdata", "v5-api-v5"))
	b := sourcesBoot(t, nil)
	owner(t, b)
	view := apiKey(t, b, access.RightView)
	if status, doc := askAPI(t, b, "/api/settings/backups", view); status != http.StatusOK || doc["value"].(map[string]any)["nightly"] != 7.0 {
		t.Errorf("whoever may look asks when backups are made and how many stay: %d %v", status, doc)
	}
	for _, c := range []struct {
		name, path, key string
		status          int
		code            string
	}{
		{"nobody", "/api/readiness", "", http.StatusUnauthorized, "auth_required"},
		{"a key that is none", "/api/readiness", "subflux_nothing", http.StatusUnauthorized, "auth_key_invalid"},
		{"a key without the right", "/api/reach/exposure", view, http.StatusForbidden, "auth_right_required"},
		{"a source there is not", "/api/sources/tv", apiKey(t, b, access.RightView, access.RightConnections), http.StatusNotFound, "source_unknown"},
		{"the description, for everybody", "/api/openapi.json", "", http.StatusOK, ""},
		{"the state of the sign-in, for everybody", "/api/auth/state", "", http.StatusOK, ""},
		{"a page of a person, for a key", "/api/auth/me", view, http.StatusForbidden, "person_required"},
		{"the list of the APIs", "/.well-known/api-catalog", "", http.StatusOK, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			status, doc := askAPI(t, b, c.path, c.key)
			code, _ := doc["code"].(string)
			if status != c.status || code != c.code {
				t.Errorf("GET %s = %d %q, want %d %q", c.path, status, code, c.status, c.code)
			}
		})
	}
	ready := func() map[string]any {
		_, doc := askAPI(t, b, "/api/readiness", view)
		return doc
	}
	if got := ready(); got["languages"] != "missing" || got["sources"] != "missing" || got["sites"] != "missing" || got["address"] != "missing" {
		t.Errorf("a new install is %v, want all of it missing", got)
	}
	set, manage := apiKey(t, b, access.RightSettings), apiKey(t, b, access.RightConnections)
	saveSection(t, b, "/api/settings/languages", set, `{"default":[{"tag":"en","variants":["standard"],"hi_counts":false}],"tagged":[],"rules":[],"close_varieties":false}`)
	if status, doc := sendAPI(t, b, http.MethodPost, "/api/settings/search/check", set, `{"value":{"min_fit_by_target":{"fr":"exact"},"scan_delay_ms":5000,"upgrades":true,"upgrade_window_days":7,"longest_wait_days":90,"min_fit":"other"}}`); status != http.StatusOK || !strings.Contains(fmt.Sprint(doc["fields"]), "target_unconfigured") {
		t.Errorf("a least fit for a language nobody wants = %d %v, want it refused at the language", status, doc)
	}
	if status, _ := askAPI(t, b, "/api/settings/languages", manage); status != http.StatusForbidden {
		t.Errorf("the settings with the right for connections alone = %d, want 403", status)
	}
	source := `"type":"sonarr","url":"` + srv.URL() + `","path_mappings":[],"enabled":true`
	if status, doc := sendAPI(t, b, http.MethodPost, "/api/sources/test", manage, `{"api_key":"a-key",`+source+`}`); status != http.StatusOK || doc["ok"] != true {
		t.Errorf("trying a source = %d %v", status, doc)
	}
	status, added := sendAPI(t, b, http.MethodPost, "/api/sources", manage, `{"id":"tv","api_key":"a-key",`+source+`}`)
	if status != http.StatusCreated {
		t.Fatalf("adding a source = %d %v", status, added)
	}
	if status, doc := askAPI(t, b, "/api/sources/tv", manage); status != http.StatusOK || doc["tag"] != added["tag"] || doc["api_key"] != "usable" {
		t.Errorf("the source is stored as %d %v, want the tag %v", status, doc, added["tag"])
	}
	if !eventually(func() bool { got := ready(); return got["languages"] == "ready" && got["sources"] == "ready" }) {
		t.Errorf("with a language and a source it is %v", ready())
	}
	first := func(path, field string) any { // the first value of field in a list
		_, doc := askAPI(t, b, path, view)
		items, _ := doc["items"].([]any)
		for _, it := range items {
			if v := it.(map[string]any)[field]; v != nil {
				return v
			}
		}
		return nil
	}
	if !eventually(func() bool { return first("/api/library/roots", "key") != nil }) {
		t.Fatal("the library stays empty")
	}

	// One title alone has languages, and nothing is wanted for the others.
	title := "/api/library/roots/" + first("/api/library/roots", "key").(string)
	saveSection(t, b, "/api/settings/languages", set, `{"default":[],"tagged":[],"rules":[],"close_varieties":false}`)
	if status, doc := sendAPI(t, b, http.MethodPost, title+"/set-languages", set, `{"languages":[{"tag":"fr","variants":["standard"],"hi_counts":true}]}`); status != http.StatusOK {
		t.Fatalf("languages for one title = %d %v", status, doc)
	}
	if status, doc := sendAPI(t, b, http.MethodPost, "/api/settings/search/check", set, `{"value":{"min_fit_by_target":{"fr":"exact"},"scan_delay_ms":5000,"upgrades":true,"upgrade_window_days":7,"longest_wait_days":90,"min_fit":"other"}}`); status != http.StatusOK || strings.Contains(fmt.Sprint(doc["fields"]), "target_unconfigured") {
		t.Errorf("a least fit for the language of one title = %d %v, want it taken", status, doc)
	}
	if !eventually(func() bool { return ready()["languages"] == "missing" }) {
		t.Errorf("with no general language it is %v", ready())
	}
	search := apiKey(t, b, access.RightView, accounts.RightGetSubtitles)
	if status, doc := sendAPI(t, b, http.MethodPost, fmt.Sprint("/api/instances/", first(title+"/items?limit=200", "instance"), "/candidates"), search, `{"target":"fr"}`); status != http.StatusOK {
		t.Errorf("a search by hand for that title = %d %v", status, doc)
	}
}

// TestWrongPasswordsOfOneClient: whoever tries passwords through the proxy is stopped, and
// the others behind the same proxy are not.
func TestWrongPasswordsOfOneClient(t *testing.T) {
	b := boot(t, behindProxy(t), nil)
	try := func(client string) int {
		return plainAsk{
			method: http.MethodPost, path: "/api/auth/login/password", host: "nas.lan", from: proxyPeer, body: []byte(`{"username":"ada@example.com","password":"wrong and made up"}`),
			header: http.Header{
				"X-Forwarded-Proto": {"https"}, "X-Forwarded-For": {client}, "Content-Type": {"application/json"}, "Wire-Version": {"1.0"}, "Sec-Fetch-Site": {"same-origin"},
			},
		}.send(t, b).code
	}
	var codes []int
	for len(codes) < 40 && !slices.Contains(codes, http.StatusTooManyRequests) {
		codes = append(codes, try("203.0.113.9"))
	}
	if codes[0] != http.StatusUnauthorized || !slices.Contains(codes, http.StatusTooManyRequests) {
		t.Fatalf("one client's tries = %v, want refusals and then a stop", codes)
	}
	if code := try("203.0.113.10"); code != http.StatusUnauthorized {
		t.Errorf("another client of the proxy = %d, want its own first try", code)
	}
}

// TestAStrangerThroughThePublishedPort: a request that this host hands on under an
// address of its own is nobody at home, so the first setup asks for the code.
func TestAStrangerThroughThePublishedPort(t *testing.T) {
	b := boot(t, nil, nil)
	for peer, want := range map[string]bool{"127.0.0.1": false, "192.168.7.20": false, ownAddress(t): true, "203.0.113.9": true} {
		st, err := b.Accounts.Account().State(t.Context(), account.Client{Host: "192.168.7.2:8374", Peer: netip.MustParseAddr(peer), Direct: true, Secure: true})
		if err != nil || st.SetupTokenRequired != want {
			t.Errorf("from %s the code is asked for: %v, %v; want %v", peer, st.SetupTokenRequired, err, want)
		}
	}
}

// TestFirstStartSaysWhatToDo: until somebody has an account the log says how to get one.
func TestFirstStartSaysWhatToDo(t *testing.T) {
	paths := testPaths(t, t.TempDir())
	for _, want := range []bool{true, false} {
		logs := &syncBuffer{}
		b := boot(t, nil, func(c *Config) { c.Paths, c.LogOutput = paths, logs })
		if said := strings.Contains(logs.String(), `"msg":"access.setup.open"`) && strings.Contains(logs.String(), "docker exec subflux /subflux admin setup-token"); said != want {
			t.Errorf("the log names the command: %v, want %v", said, want)
		}
		if want {
			owner(t, b)
		}
		b.cancel()
		if err := b.wait(t); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAStoredSectionThisVersionNoLongerTakes: what needs it is paused, and the log and a
// condition say so, until the section is saved again.
func TestAStoredSectionThisVersionNoLongerTakes(t *testing.T) {
	logs := &syncBuffer{}
	b := boot(t, func(s *stores) {
		if err := s.library.DB().Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, err := tx.ExecContext(ctx, "insert into settings_sections(name, body, tag, was, mark, who, at) values('scan', '{\"change_interval_ms\": 1, \"whole_interval_ms\": 1}', 'a', '', '', 'ada', 1)")
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}, func(c *Config) { c.LogOutput = logs })
	owner(t, b)
	key := apiKey(t, b, access.RightView, access.RightSettings)
	raised := func() bool {
		_, doc := askAPI(t, b, "/api/status", key)
		return strings.Contains(fmt.Sprint(doc["conditions"]), "code:settings_invalid")
	}
	if !raised() || !strings.Contains(logs.String(), `"sections":"scan"`) {
		t.Errorf("the condition is raised: %v; the log names the section: %v", raised(), strings.Contains(logs.String(), `"sections":"scan"`))
	}
	saveSection(t, b, "/api/settings/scan", key, `{"change_interval_ms": 30000, "whole_interval_ms": 86400000}`)
	if !eventually(func() bool { return !raised() }) {
		t.Error("the condition stays after a save")
	}
}

// TestTokenThatCannotBeSent: a token copied with something else in it is refused at the
// save and at the check before it.
func TestTokenThatCannotBeSent(t *testing.T) {
	b := boot(t, nil, nil)
	owner(t, b)
	key := apiKey(t, b, access.RightSettings)
	save := func(method, path, token string) (int, string) {
		_, was := askAPI(t, b, "/api/settings/metadata", key)
		tag, _ := was["tag"].(string)
		status, doc := sendAPI(t, b, method, path, key, `{"value":{},"secrets":{"tmdb_token":"`+token+`"}}`, "If-Match", `"`+tag+`"`)
		return status, fmt.Sprint(doc["fields"])
	}
	for _, token := range []string{"made-up token", `made-up\ntoken`, strings.Repeat("a", 2049)} {
		if status, fields := save(http.MethodPut, "/api/settings/metadata", token); status != http.StatusBadRequest || !strings.Contains(fields, "secrets.tmdb_token") {
			t.Errorf("%.20q = %d %s, want it refused at the token", token, status, fields)
		}
	}
	if status, fields := save(http.MethodPut, "/api/settings/metadata", "eyJ.made-up_token.0123456789=="); status != http.StatusOK {
		t.Errorf("a whole one = %d %s", status, fields)
	}
}

// TestDatabasesGone: an empty subflux in the place of one whose databases are gone says
// so in the log, and deletes no old backup before somebody has looked at the settings.
func TestDatabasesGone(t *testing.T) {
	remove := func(t *testing.T, paths *Paths) error {
		return errors.Join(openAll(t, *paths).close(), os.RemoveAll(paths.Store))
	}
	command := func(t *testing.T, paths *Paths) error {
		StoreCommand(t.Context(), paths, []string{"backups"}, io.Discard, io.Discard)
		return nil
	}
	for name, before := range map[string]func(*testing.T, *Paths) error{
		"a first start": nil, "a key without its databases": remove,
		"a first start after a command": command,
	} {
		t.Run(name, func(t *testing.T) {
			paths, gone := testPaths(t, t.TempDir()), name == "a key without its databases"
			if before != nil {
				if err := before(t, &paths); err != nil {
					t.Fatal(err)
				}
			}
			logs := &syncBuffer{}
			b := boot(t, nil, func(c *Config) { c.Paths, c.LogOutput = paths, logs })
			said := func() bool { return strings.Contains(logs.String(), "store.library.lost") }
			if !gone && said() || gone && !eventually(said) {
				t.Errorf("the log speaks of lost databases: %v, want %v", !gone, gone)
			}
			if waits := hasCondition(b.Status, status.CodeUnconfirmed); waits != gone {
				t.Errorf("the settings wait for a yes: %v, want %v", waits, gone)
			}
		})
	}
}

// TestSignInWithACode: whoever has an authenticator app signs in with the password and its
// code, and with neither alone.
func TestSignInWithACode(t *testing.T) {
	b := boot(t, nil, nil)
	browser := func() {
		t.Helper()
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		b.jar, b.hint = jar, ""
	}
	browser()
	owner(t, b)
	_, begun := sendAPI(t, b, http.MethodPost, "/api/auth/totp/begin", "", "")
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(fmt.Sprint(begun["text"]))
	if err != nil {
		t.Fatalf("%v: %v", begun, err)
	}
	send := func(path string, ticket any, step int64) (int, map[string]any) {
		t.Helper()
		return sendAPI(t, b, http.MethodPost, path, "", fmt.Sprintf(`{"ticket":%q,"code":%q}`, ticket, totp.Code(secret, step)))
	}
	if code, doc := send("/api/auth/totp/finish", begun["ticket"], totp.Step(time.Now())); code != http.StatusOK || doc["recovery_code"] == nil {
		t.Fatalf("adding the app = %d %v", code, doc)
	}
	browser()
	code, doc := sendAPI(t, b, http.MethodPost, "/api/auth/login/password", "", `{"username":"somebody@home","password":"a long enough sentence for a test"}`)
	pending, _ := doc["pending"].(map[string]any)
	if code != http.StatusOK || pending["next"] != "second_factor" {
		t.Fatalf("the password alone = %d %v, want it to ask for the code", code, doc)
	}
	if code, _ := askAPI(t, b, "/api/library/roots", ""); code != http.StatusUnauthorized {
		t.Errorf("before the code the library answers %d", code)
	}
	if code, doc := send("/api/auth/login/code", "made-up-sentinel", totp.Step(time.Now())+1); code == http.StatusOK {
		t.Errorf("the code alone signs in: %v", doc)
	}
	if code, doc := send("/api/auth/login/code", pending["ticket"], totp.Step(time.Now())-100); code == http.StatusOK {
		t.Errorf("an old code signs in: %v", doc)
	}
	if code, doc := send("/api/auth/login/code", pending["ticket"], totp.Step(time.Now())+1); code != http.StatusOK || doc["signed_in"] == nil {
		t.Fatalf("the code = %d %v", code, doc)
	}
	if code, doc := askAPI(t, b, "/api/library/roots", ""); code != http.StatusOK {
		t.Errorf("after the code the library answers %d %v", code, doc)
	}
}
