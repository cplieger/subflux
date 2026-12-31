package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/wirespec/accountcalls"
)

// operation is what the tests read of one OpenAPI operation.
type operation struct {
	ID          string          `json:"operationId"`
	Idempotency json.RawMessage `json:"x-idempotency"`
	Responses   map[string]any  `json:"responses"`
	Parameters  []parameter     `json:"parameters"`
}

type parameter struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
}

// written generates into an empty folder and answers its files by path.
func written(t *testing.T) map[string][]byte {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"docs", "internal/wirespec"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir("../..")
	if err := generate(t.Context(), root); err != nil {
		t.Fatalf("generate = %v", err)
	}
	files := map[string][]byte{}
	tree := os.DirFS(root)
	err := fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files[path], err = fs.ReadFile(tree, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestGenerate(t *testing.T) {
	files := written(t)

	t.Run("writes the document and the reference, each for the binary and for readers", func(t *testing.T) {
		var paths []string
		for path := range files {
			paths = append(paths, path)
		}
		slices.Sort(paths)
		want := []string{"docs/api-reference.gen.md", "docs/openapi.json", "internal/wirespec/openapi.gen.json", "internal/wirespec/reference.gen.html"}
		if !slices.Equal(paths, want) {
			t.Errorf("wrote %q, want %q", paths, want)
		}
		if !slices.Equal(files["docs/openapi.json"], files["internal/wirespec/openapi.gen.json"]) {
			t.Error("the published document differs from the served one")
		}
	})

	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(files["docs/openapi.json"], &doc); err != nil {
		t.Fatal(err)
	}
	ops := map[string]operation{}
	for _, item := range doc.Paths {
		for method, raw := range item {
			var op operation
			if err := json.Unmarshal(raw, &op); err != nil {
				t.Fatalf("%s: %v", method, err)
			}
			ops[op.ID] = op
		}
	}

	if _, ok := ops["auth.login.password"]; !ok {
		t.Error("the document lacks the calls for signing in")
	}
	if page := string(files["docs/api-reference.gen.md"]); strings.Contains(page, "/api/auth/login/password") || !strings.Contains(page, "/api/reference") {
		t.Error("the page for GitHub has the calls of the sign-in, or does not say where they are")
	}
	if n := len(files["docs/api-reference.gen.md"]); n > 512<<10 {
		t.Errorf("the page for GitHub has %d bytes; over 512 KB it is shown as plain text", n)
	}

	for _, ep := range table(t).Endpoints {
		t.Run(ep.Name, func(t *testing.T) {
			op, ok := ops[ep.Name]
			if !ok {
				t.Fatal("the document lacks the call")
			}
			asks := slices.ContainsFunc(op.Parameters, func(p parameter) bool {
				return p.Name == "Idempotency-Key" && p.Required
			})
			if asks != ep.Keyed || (op.Idempotency != nil) != ep.Keyed {
				t.Errorf("the document asks for an Idempotency-Key: %v, with x-idempotency: %v; want %v for both", asks, op.Idempotency != nil, ep.Keyed)
			}
			if _, ok := op.Responses["202"]; ok != (ep.Status == http.StatusAccepted) {
				t.Errorf("the document names status 202: %v, want it for a call that starts a job", ok)
			}
		})
	}
}

// table is subflux's table with the calls for the accounts.
func table(t testing.TB) *httpwire.Table {
	t.Helper()
	tbl, stop, err := accountcalls.Table(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return tbl
}
