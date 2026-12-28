package wirespec_test

import (
	"cmp"
	"encoding/base64"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

// noGuardCodes is the guard's codes until subflux mounts one: none, so a
// union holds only the codes the row and its owners give.
func noGuardCodes(httpwire.Access) []errcode.Code { return nil }

// derived is the table with every row's union filled, failing t when
// Derive refuses it.
func derived(t *testing.T) *httpwire.Table {
	t.Helper()
	d, err := httpwire.Derive(wirespec.Table(), noGuardCodes)
	if err != nil {
		t.Fatalf("Derive: %v", err)
	}
	return d
}

func row(t *testing.T, tbl *httpwire.Table, name string) *httpwire.Endpoint {
	t.Helper()
	i := slices.IndexFunc(tbl.Endpoints, func(ep httpwire.Endpoint) bool { return ep.Name == name })
	if i < 0 {
		t.Fatalf("the table has no %s row", name)
	}
	return &tbl.Endpoints[i]
}

func TestTableDerives(t *testing.T) {
	derived(t)
}

func TestTableHasUpload(t *testing.T) {
	ep := row(t, wirespec.Table(), "files.upload")
	switch {
	case ep.Method != http.MethodPost || ep.Path != "/instances/{instance}/files/upload":
		t.Errorf("files.upload is %s %s", ep.Method, ep.Path)
	case ep.Access.Class != httpwire.Scoped || ep.Access.Scope != "operate":
		t.Errorf("files.upload access %+v, want Scoped at operate", ep.Access)
	case !ep.Keyed || ep.Status != http.StatusAccepted || ep.Response != reflect.TypeFor[wirespec.JobDoc]():
		t.Errorf("files.upload keyed %v at %d answering %v, want a Keyed 202 JobDoc", ep.Keyed, ep.Status, ep.Response)
	case len(ep.Owners) != 3 || ep.Owners[0].Name != "sqlitestore" || !slices.Equal(ep.Owners[1:], []*httpwire.Owner{search.Owner, status.Owner}):
		t.Errorf("files.upload owners %v, want the store, search, then status", ep.Owners)
	case ep.MaxBody != 13_398_872:
		t.Errorf("files.upload MaxBody %d, want 13,398,872", ep.MaxBody)
	}
	if !strings.Contains(ep.Description, "at most 10,000,000 bytes") {
		t.Errorf("files.upload's description does not state its decoded cap: %q", ep.Description)
	}
	if lo, hi := wirespec.UploadBytes(nil).Bytes(); lo != 4 || hi != 13_333_336 {
		t.Errorf("UploadBytes.Bytes = %d, %d, want 4, 13,333,336", lo, hi)
	}
	var u wirespec.UploadBytes
	if err := u.UnmarshalText(base64.StdEncoding.AppendEncode(nil, make([]byte, 10_000_000))); err != nil {
		t.Errorf("10,000,000 decoded bytes refused: %v", err)
	}
	if err := u.UnmarshalText(base64.StdEncoding.AppendEncode(nil, make([]byte, 10_000_001))); err == nil {
		t.Error("10,000,001 decoded bytes accepted")
	}
}

var jobStarts = []string{"candidates.download", "files.upload", "instances.search", "library.rescan", "sources.scan", "files.sync", "files.resync"}

func TestJobStarts(t *testing.T) {
	tbl := derived(t)
	if tbl.Window != 24*time.Hour {
		t.Errorf("Window %v, want 24h", tbl.Window)
	}
	for _, ep := range tbl.Endpoints {
		t.Run(ep.Name, func(t *testing.T) {
			if !slices.Contains(jobStarts, ep.Name) {
				if ep.Keyed {
					t.Error("Keyed, but not a job start")
				}
				if !slices.Contains(ep.Errors, httpwire.CodeIdempotencyKeyUnsupported) {
					t.Error("its union lacks idempotency_key_unsupported")
				}
				return
			}
			if !ep.Keyed || ep.Method != http.MethodPost || ep.Status != http.StatusAccepted ||
				ep.Response != reflect.TypeFor[wirespec.JobDoc]() {
				t.Errorf("keyed %v, %s at %d answering %v; want a Keyed POST 202 JobDoc",
					ep.Keyed, ep.Method, ep.Status, ep.Response)
			}
		})
	}
}

// reservedVerbs is app API layer guide rule 1.1's verbs, each held to a
// shape of its own; any other verb is a custom method.
var reservedVerbs = []string{"list", "get", "create", "save", "delete", "start", "cancel", "stream"}

// TestCustomMethodPathEndsInVerb: rule 1.1 ends a custom method's path in
// its verb with each _ written as -, which Derive does not check.
func TestCustomMethodPathEndsInVerb(t *testing.T) {
	for _, ep := range wirespec.Table().Endpoints {
		verb := ep.Name[strings.LastIndexByte(ep.Name, '.')+1:]
		if slices.Contains(reservedVerbs, verb) {
			continue
		}
		if last := ep.Path[strings.LastIndexByte(ep.Path, '/')+1:]; last != strings.ReplaceAll(verb, "_", "-") {
			t.Errorf("%s's path %s ends in %q, not its verb", ep.Name, ep.Path, last)
		}
	}
}

func TestAdminSetPinned(t *testing.T) {
	var admin []string
	for _, ep := range wirespec.Table().Endpoints {
		if ep.Access.Scope == "admin" {
			admin = append(admin, ep.Name)
		}
	}
	slices.Sort(admin)
	want := []string{"settings.get", "settings.save", "settings.schemas", "settings.test", "sources.health", "sources.root_folders", "sources.scan"}
	if !slices.Equal(admin, want) {
		t.Errorf("admin rows %v, want %v", admin, want)
	}
}

func TestOwnerCodesListed(t *testing.T) {
	tbl := derived(t)
	for name, code := range map[string]errcode.Code{
		"instances.preview":    "media_root_unavailable",
		"files.delete":         httpwire.CodeStaleVersion,
		"instances.search":     "instance_unknown",
		"instances.candidates": "target_unconfigured",
		"library.rescan":       "scan_capacity",
		"jobs.cancel":          "job_not_cancellable",
		"library.roots":        httpwire.CodeCursorInvalid,
		"settings.save":        "activation_failed",
	} {
		if !slices.Contains(row(t, tbl, name).Errors, code) {
			t.Errorf("%s's union lacks %s", name, code)
		}
	}
}

// TestJobNotOwnedOnCancelOnly: job_not_owned is Cancel's refusal, so no
// other derived row declares it.
func TestJobNotOwnedOnCancelOnly(t *testing.T) {
	var rows []string
	for _, ep := range derived(t).Endpoints {
		if slices.Contains(ep.Errors, "job_not_owned") {
			rows = append(rows, ep.Name)
		}
	}
	if !slices.Equal(rows, []string{"jobs.cancel"}) {
		t.Errorf("rows declaring job_not_owned %v, want only jobs.cancel", rows)
	}
}

// TestCancelRowMapsCancelRefusals: each refusal Cancel returns resolves,
// through the jobs.cancel row's own owners, to the code that row answers.
func TestCancelRowMapsCancelRefusals(t *testing.T) {
	owners := row(t, wirespec.Table(), "jobs.cancel").Owners
	for err, want := range map[error]errcode.Code{
		status.ErrJobNotOwned:    "job_not_owned",
		status.ErrUnknownJob:     "job_unknown",
		status.ErrNotCancellable: "job_not_cancellable",
	} {
		var got errcode.Code
		for _, o := range owners {
			if i := slices.IndexFunc(o.Codes, func(c httpwire.OwnerCode) bool { return errors.Is(err, c.Err) }); i >= 0 {
				got = o.Codes[i].Code
				break
			}
		}
		if got != want {
			t.Errorf("jobs.cancel answers %v as %q, want %q", err, got, want)
		}
	}
}

func TestListedCodesOwned(t *testing.T) {
	tbl := wirespec.Table()
	for _, ep := range tbl.Endpoints {
		bare := ep
		bare.Codes = nil
		given := httpwire.Union(tbl, &bare, nil)
		for _, code := range ep.Codes {
			if slices.Contains(given, code) {
				t.Errorf("%s lists %s, which its owners or features already give", ep.Name, code)
			}
		}
	}
}

func TestFileWritesTakeIfMatch(t *testing.T) {
	tbl := wirespec.Table()
	for _, name := range []string{"files.timing.save", "files.delete", "settings.save"} {
		if !row(t, tbl, name).IfMatch {
			t.Errorf("%s is not an IfMatch row", name)
		}
	}
	if q := row(t, tbl, "files.delete").Query; q != nil {
		t.Errorf("files.delete takes query %v, want none", q)
	}
	var withVersion []string
	for _, ep := range tbl.Endpoints {
		for _, typ := range []reflect.Type{ep.Params, ep.Query, ep.Request, ep.Response} {
			walk(typ, map[reflect.Type]bool{}, func(f reflect.StructField) {
				if f.Name == "Expect" {
					t.Errorf("%s reaches a field Expect of type %v", ep.Name, f.Type)
				}
				if f.Type == reflect.TypeFor[wirespec.Version]() && !slices.Contains(withVersion, ep.Name) {
					withVersion = append(withVersion, ep.Name)
				}
			})
		}
	}
	for _, name := range []string{"library.item.get", "files.timing.save", "files.render", "files.sync", "files.resync", "jobs.proposal"} {
		if !slices.Contains(withVersion, name) {
			t.Errorf("%s carries no file version", name)
		}
	}
}

func TestNoOpsOrUIRows(t *testing.T) {
	for _, ep := range wirespec.Table().Endpoints {
		if ep.Name == "meta.health" || ep.Name == "meta.metrics" {
			t.Errorf("the table holds the ops row %s", ep.Name)
		}
		switch ep.Path {
		case "/healthz", "/api/health", "/metrics", "/":
			t.Errorf("%s serves %s, an ops or UI path", ep.Name, ep.Path)
		}
	}
}

func TestBodyCaps(t *testing.T) {
	tbl := derived(t)
	for name, want := range map[string]int{
		"files.timing.save":   256 << 10,
		"files.render":        256 << 10,
		"files.resync":        1 << 20,
		"settings.save":       1 << 20,
		"settings.test":       1 << 20,
		"files.upload":        13_398_872,
		"candidates.download": 64 << 10,
	} {
		if got := cmp.Or(row(t, tbl, name).MaxBody, tbl.MaxBody); got != want {
			t.Errorf("%s MaxBody %d, want %d", name, got, want)
		}
	}
}

// walk calls f on every struct field reachable from typ.
func walk(typ reflect.Type, seen map[reflect.Type]bool, f func(reflect.StructField)) {
	if typ == nil || seen[typ] {
		return
	}
	seen[typ] = true
	switch typ.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		walk(typ.Elem(), seen, f)
	case reflect.Struct:
		for field := range typ.Fields() {
			f(field)
			walk(field.Type, seen, f)
		}
	default:
		// no other kind reaches a struct field
	}
}
