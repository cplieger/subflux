package app

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/access"
	"github.com/cplieger/subflux/internal/accounts"
)

// TestEveryCall: each call that the running subflux describes is asked from outside by
// nobody, by a key with every right but the one it names, and by a key with that right alone.
// A call for a person refuses each key. The description is the server's own, so a new call is
// in this test as soon as it is there.
func TestEveryCall(t *testing.T) {
	b := sourcesBoot(t, nil)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b.jar = jar
	owner(t, b)
	manages := []string{access.RightOwner, access.RightUsers, access.RightAPIKeys} // no key made on the server has them
	var rights []string
	for _, r := range accounts.Rights() {
		if !slices.Contains(manages, r.Name) {
			rights = append(rights, r.Name)
		}
	}
	key := func(label string, has func(right string) bool) string {
		args := []string{"create-key", "--label", label, "somebody@home"}
		for _, r := range rights {
			if has(r) {
				args = append(args, "--right", r)
			}
		}
		return onServer(t, b, args...)
	}
	all, alone, without := key("all", func(string) bool { return true }), map[string]string{}, map[string]string{}
	for _, right := range rights {
		alone[right] = key(right, func(r string) bool { return r == right })
		without[right] = key("no "+right, func(r string) bool { return r != right })
	}
	b.jar = nil
	status, doc := askAPI(t, b, "/api/openapi.json", "")
	text, err := json.Marshal(doc["paths"])
	if err != nil || status != http.StatusOK {
		t.Fatalf("the description = %d, %v", status, err)
	}
	var paths map[string]map[string]struct {
		Name     string                `json:"operationId"`
		Security []map[string][]string `json:"security"`
	}
	if err := json.Unmarshal(text, &paths); err != nil {
		t.Fatal(err)
	}
	client := bundleClient(t, b)
	wildcard := regexp.MustCompile(`\{[^}]*\}`)
	tried := map[string]int{}
	for path, calls := range paths {
		for method, call := range calls {
			method, path := strings.ToUpper(method), wildcard.ReplaceAllString(path, "1")
			ask := func(key string) (int, string) {
				req, err := http.NewRequestWithContext(t.Context(), method, "https://"+b.addr+path, strings.NewReader("{}"))
				if err != nil {
					t.Fatal(err)
				}
				req.Header = http.Header{"Content-Type": {"application/json"}, "Wire-Version": {"1.0"}, "Sec-Fetch-Site": {"same-origin"}}
				if key != "" {
					req.Header.Set("Authorization", "Bearer "+key)
				}
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = resp.Body.Close() }()
				var refusal struct {
					Code string `json:"code"`
				}
				if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
					_ = json.NewDecoder(resp.Body).Decode(&refusal) // an answer that is none has no code
				}
				return resp.StatusCode, refusal.Code
			}
			wants := func(who, key string, status int, code string) {
				t.Helper()
				if s, c := ask(key); s != status || c != code {
					t.Errorf("%s for %s = %d %q, want %d %q", call.Name, who, s, c, status, code)
				}
			}
			if len(call.Security) == 0 {
				tried["everybody"]++
				if _, code := ask(""); code == "auth_required" {
					t.Errorf("%s is for everybody and asks for a sign-in", call.Name)
				}
				continue
			}
			wants("nobody", "", http.StatusUnauthorized, "auth_required")
			i := slices.IndexFunc(call.Security, func(s map[string][]string) bool { _, ok := s["key"]; return ok })
			if i < 0 {
				tried["people"]++
				wants("a key with every right", all, http.StatusForbidden, "person_required")
				continue
			}
			tried["keys"]++
			for _, right := range call.Security[i]["key"] {
				if slices.Contains(manages, right) {
					wants("a key with the other rights", all, http.StatusForbidden, "auth_right_required")
					continue
				}
				wants("a key without "+right, without[right], http.StatusForbidden, "auth_right_required")
				if s, c := ask(alone[right]); s == http.StatusUnauthorized || c == "auth_right_required" || c == "person_required" {
					t.Errorf("%s for a key with %s = %d %q, want it let through", call.Name, right, s, c)
				}
			}
		}
	}
	if tried["everybody"] == 0 || tried["people"] == 0 || tried["keys"] == 0 {
		t.Errorf("tried %v calls, want some of each kind", tried)
	}
	t.Logf("tried %v", tried)
}
