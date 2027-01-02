package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/subflux/internal/accounts"
)

// damaged runs the subflux of b, which has ended, with some bytes written over its
// library, and answers what was in the file.
func damaged(t *testing.T, b *booted) (hurt *booted, ops string, whole []byte) {
	t.Helper()
	at := filepath.Join(b.paths.Store, "subflux.db")
	whole, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, append([]byte(strings.Repeat("no database ", 20)), whole[240:]...), 0o600); err != nil {
		t.Fatal(err)
	}
	shorten(t, &httpsAddr, freeAddr(t))
	shorten(t, &plainAddr, freeAddr(t))
	shorten(t, &outageRetry, 10*time.Millisecond)
	bound := make(chan string, 2)
	hurt = &booted{paths: b.paths, done: make(chan error, 1), hint: b.hint, addr: httpsAddr, plainAddr: plainAddr}
	cfg := Config{Paths: b.paths, LogOutput: io.Discard, OpsAddr: "127.0.0.1:0", Ops: func(a net.Addr) { bound <- a.String() }}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	go func() { hurt.done <- Run(ctx, cfg) }()
	t.Cleanup(func() { cancel(); _ = hurt.wait(t) })
	for range 2 { // the ports that only say why, then those that let people in
		select {
		case ops = <-bound:
		case err := <-hurt.done:
			hurt.done <- err
			t.Fatalf("Run = %v before its ports were open", err)
		}
	}
	return hurt, ops, whole
}

// TestSignInFollowed: what somebody saves before subflux listens for saves is put in
// force too.
func TestSignInFollowed(t *testing.T) {
	all := openAll(t, testPaths(t, t.TempDir()))
	t.Cleanup(func() { _ = all.close() })
	ctx, cancel := context.WithCancel(t.Context())
	applied, done := make(chan struct{}, 10), make(chan error, 1)
	go func() {
		done <- all.followSignIn(ctx, func(context.Context) error { applied <- struct{}{}; return nil })
	}()
	<-applied
	all.reach(t, accounts.Reach{Names: []string{"nas.lan"}, TrustedProxies: []string{}})
	<-applied
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// TestLibraryPutRight: subflux starts again by itself once somebody has put the damaged
// file right by hand.
func TestLibraryPutRight(t *testing.T) {
	b := boot(t, nil, nil)
	b.cancel()
	if err := b.wait(t); err != nil {
		t.Fatal(err)
	}
	hurt, _, whole := damaged(t, b)
	runs := func(while string) {
		t.Helper()
		time.Sleep(20 * outageRetry)
		select {
		case err := <-hurt.done:
			t.Fatalf("Run = %v while %s", err, while)
		default:
		}
	}
	runs("nobody has touched the file")
	if err := os.Rename(b.paths.Keys, b.paths.Keys+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.paths.Store, "subflux.db"), whole, 0o600); err != nil {
		t.Fatal(err)
	}
	runs("an end would lose the key")
	if err := os.Rename(b.paths.Keys+".away", b.paths.Keys); err != nil {
		t.Fatal(err)
	}
	if err := hurt.wait(t); err != nil {
		t.Fatalf("Run = %v, want an end that Docker starts again after", err)
	}
	boot(t, nil, func(c *Config) { c.Paths = b.paths })
}

// TestDamagedLibrary: with a damaged library people still sign in, see what is wrong and
// bring a backup back; every other call says why, and the ops port says that subflux is
// unwell but can be reached.
func TestDamagedLibrary(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := boot(t, nil, nil)
	b.jar = jar
	owner(t, b)
	key := apiKey(t, b, access.RightSettings, access.RightView)
	saveSection(t, b, "/api/settings/general", "", `{"time_zone":"Europe/Paris"}`)
	var code int
	var made map[string]any
	if !eventually(func() bool { // the first start makes one meanwhile
		code, made = sendAPI(t, b, http.MethodPost, "/api/backups/make", "", "")
		return code != http.StatusConflict
	}) || code != http.StatusAccepted {
		t.Fatalf("a backup = %d %v", code, made)
	}
	attempt := made["attempt"].(string)
	if !eventually(func() bool {
		_, made = askAPI(t, b, "/api/backups/attempts/"+attempt, "")
		return made["ended"] != nil
	}) || made["failed"] != nil {
		t.Fatalf("the backup ended as %v", made)
	}
	b.cancel()
	if err := b.wait(t); err != nil {
		t.Fatal(err)
	}
	hurt, opsAt, _ := damaged(t, b)
	if hurt.jar, err = cookiejar.New(nil); err != nil {
		t.Fatal(err)
	}
	if code, doc := sendAPI(t, hurt, http.MethodPost, "/api/auth/login/password", "", `{"username":"somebody@home","password":"a long enough sentence for a test"}`); code != http.StatusOK {
		t.Fatalf("signing in = %d %v", code, doc)
	}
	person, hint := hurt.jar, hurt.hint
	for _, as := range []string{"", key} {
		if hurt.jar = person; as != "" {
			hurt.jar = nil
		}
		code, doc := askAPI(t, hurt, "/api/status", as)
		if conditions, _ := doc["conditions"].([]any); code != http.StatusOK || !slices.ContainsFunc(conditions, func(c any) bool { return c.(map[string]any)["code"] == "store_unreadable" }) {
			t.Errorf("GET /api/status = %d %v, want 200 with the condition of the store", code, doc)
		}
	}
	for _, call := range []string{"GET /api/library/roots", "POST /api/sources", "PUT /api/settings/general", "POST /api/backups/settings", "GET /api/status/other"} {
		method, path, _ := strings.Cut(call, " ")
		if code, doc := sendAPI(t, hurt, method, path, "", "{}"); code != http.StatusServiceUnavailable || doc["code"] != "store_damaged" {
			t.Errorf("%s = %d %v, want 503 store_damaged", call, code, doc)
		}
	}
	plain := func(url string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := bundleClient(t, hurt).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	for _, c := range []struct {
		url, says string
		code      int
	}{
		{"https://" + hurt.addr + "/", "the database is damaged", http.StatusServiceUnavailable},
		{"https://" + hurt.addr + "/library", "bring a backup back", http.StatusServiceUnavailable},
		{"https://" + hurt.addr + "/api/version", "", http.StatusOK},
		{"https://" + hurt.addr + "/api/openapi.json", "backups.restore", http.StatusOK},
		{"http://" + opsAt + "/healthz", `"reasons":["store_unreadable: `, http.StatusServiceUnavailable},
		{"http://" + opsAt + "/readyz", "", http.StatusOK},
		{"http://" + opsAt + "/metrics", `subflux_condition{code="store_unreadable",id="subflux"} 1`, http.StatusOK},
	} {
		if code, body := plain(c.url); code != c.code || !strings.Contains(body, c.says) || strings.Contains(body, b.paths.Store) {
			t.Errorf("GET %s = %d %s, want %d with %q and no path", c.url, code, body, c.code, c.says)
		}
	}

	hurt.jar, hurt.hint = person, hint
	run, _ := made["run"].(string)
	for _, path := range []string{"/api/backups/runs", "/api/backups/state"} {
		if code, doc := askAPI(t, hurt, path, ""); code != http.StatusOK {
			t.Errorf("GET %s = %d %v", path, code, doc)
		}
	}
	_, list := askAPI(t, hurt, "/api/backups/runs", "")
	runs, _ := list["runs"].([]any)
	at := slices.IndexFunc(runs, func(r any) bool { return r.(map[string]any)["run"] == run })
	if at < 0 {
		t.Fatalf("the backup %s is not among %v", run, list)
	}
	asks := runs[at].(map[string]any)["asks"].([]any) // a person says yes to each
	if !slices.Contains(asks, any("today_unreadable:subflux")) {
		t.Errorf("the backup asks %v, want a yes to what cannot be read today", asks)
	}
	words, err := json.Marshal(map[string]any{"run": run, "agreed": asks})
	if err != nil {
		t.Fatal(err)
	}
	if code, asked := sendAPI(t, hurt, http.MethodPost, "/api/backups/restore", "", string(words)); code != http.StatusAccepted {
		t.Fatalf("bringing a backup back = %d %v", code, asked)
	}
	if err := hurt.wait(t); err != nil {
		t.Fatalf("Run = %v, want an end that Docker starts again after", err)
	}
	again := boot(t, nil, func(c *Config) { c.Paths = b.paths })
	again.jar, again.hint = hurt.jar, hurt.hint
	if code, general := askAPI(t, again, "/api/settings/general", ""); code != http.StatusOK || general["value"].(map[string]any)["time_zone"] != "Europe/Paris" {
		t.Errorf("after the restore the settings are %d %v", code, general)
	}
}
