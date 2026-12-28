package app

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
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
func sendAPI(t *testing.T, b *booted, method, path, key, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, "https://"+b.addr+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Wire-Version", "1.0")
	}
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
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(answer, &doc); err != nil {
		t.Fatalf("%s %s = %d %q: %v", method, path, resp.StatusCode, answer, err)
	}
	return resp.StatusCode, doc
}

// TestAPI: a program with a key sees what its rights show, from a new install to
// one that reads its library.
func TestAPI(t *testing.T) {
	srv := arrtest.Load(t, filepath.Join("..", "mediasource", "sonarr", "testdata", "v5-api-v5"))
	b := sourcesBoot(t, nil)
	owner(t, b)
	view := apiKey(t, b, access.RightView)
	for _, c := range []struct {
		name, path, key string
		status          int
		code            string
	}{
		{"nobody", "/api/readiness", "", http.StatusUnauthorized, "auth_required"},
		{"a key that is none", "/api/readiness", "sfx_nothing", http.StatusUnauthorized, "auth_key_invalid"},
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
	en, _ := language.Parse("en")
	put(t, b.stores.library.DB(), b.Settings.Languages, func(l *language.Settings) {
		l.Default = []language.Wanted{{Tag: en, Variants: []language.Variant{language.Standard}}}
	})
	manage := apiKey(t, b, access.RightConnections)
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
	if !eventually(func() bool {
		_, doc := askAPI(t, b, "/api/library/roots", view)
		items, _ := doc["items"].([]any)
		return len(items) > 0
	}) {
		t.Error("the library stays empty")
	}
}
