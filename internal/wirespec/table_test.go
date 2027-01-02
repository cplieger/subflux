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

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
	"github.com/cplieger/subflux/internal/wirespec/accountcalls"
)

// noGuardCodes is the guard's codes until subflux mounts one: none, so a
// union holds only the codes the row and its owners give.
func noGuardCodes(httpwire.Access) []errcode.Code { return nil }

// derived is the table with every row's union filled, failing t when
// Derive refuses it.
func derived(t *testing.T) *httpwire.Table {
	t.Helper()
	d, err := httpwire.Derive(table(t), noGuardCodes)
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

// own are tbl's rows without the calls of access, which its owner tests, and
// those for how people sign in, which TestSecurityInPerson does.
func own(tbl *httpwire.Table) []httpwire.Endpoint {
	return slices.DeleteFunc(slices.Clone(tbl.Endpoints), func(ep httpwire.Endpoint) bool {
		return strings.HasPrefix(ep.Name, "auth.") || strings.HasPrefix(ep.Name, "signin.")
	})
}

// TestSecurityInPerson: no key reads or changes how people sign in. Whoever manages
// users reads it, and an owner alone changes it, after a sign-in a moment ago.
func TestSecurityInPerson(t *testing.T) {
	n := 0
	for _, ep := range derived(t).Endpoints {
		if !strings.HasPrefix(ep.Name, "signin.") {
			continue
		}
		n++
		right := access.RightOwner
		if ep.Method == http.MethodGet {
			right = access.RightUsers
		}
		if a := ep.Access; !a.PersonOnly || a.Scope != right || !slices.Equal(a.Schemes, []string{accesswire.SchemeSession}) {
			t.Errorf("%s is for %+v, want a person with the right %s", ep.Name, a, right)
		}
		if changes := ep.Method == http.MethodPut || ep.Name == "signin.import"; changes && ep.Access.RecentAuth != httpwire.RecentFullSignIn {
			t.Errorf("%s asks for no recent sign-in", ep.Name)
		}
	}
	if n == 0 {
		t.Error("there are none")
	}
}

// TestSettingsRights: the settings ask for their right, and what holds an
// address or a key for that of the connections.
func TestSettingsRights(t *testing.T) {
	for _, ep := range derived(t).Endpoints {
		if strings.HasPrefix(ep.Name, "settings.") && ep.Access.Scope != access.RightSettings {
			t.Errorf("%s asks for %q", ep.Name, ep.Access.Scope)
		}
	}
}

func TestTableDerives(t *testing.T) {
	derived(t)
}

func TestTableHasUpload(t *testing.T) {
	ep := row(t, table(t), "files.upload")
	switch {
	case ep.Method != http.MethodPost || ep.Path != "/instances/{instance}/files/upload":
		t.Errorf("files.upload is %s %s", ep.Method, ep.Path)
	case ep.Access.Class != httpwire.Scoped || ep.Access.Scope != accounts.RightGetSubtitles:
		t.Errorf("files.upload access %+v, want Scoped at get_subtitles", ep.Access)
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

var jobStarts = []string{"candidates.download", "history.fetch_again", "files.upload", "instances.search", "library.rescan", "library.search", "sources.scan", "files.sync", "files.resync"}

func TestJobStarts(t *testing.T) {
	tbl := derived(t)
	if tbl.Window != 24*time.Hour {
		t.Errorf("Window %v, want 24h", tbl.Window)
	}
	for _, ep := range own(tbl) {
		t.Run(ep.Name, func(t *testing.T) {
			if strings.HasSuffix(ep.Name, ".create") {
				if !ep.Keyed || ep.Status != http.StatusCreated {
					t.Errorf("keyed %v at %d, want a Keyed 201: sent again it makes no second one", ep.Keyed, ep.Status)
				}
				return
			}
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
	for _, ep := range own(table(t)) {
		verb := ep.Name[strings.LastIndexByte(ep.Name, '.')+1:]
		if slices.Contains(reservedVerbs, verb) {
			continue
		}
		if last := ep.Path[strings.LastIndexByte(ep.Path, '/')+1:]; last != strings.ReplaceAll(verb, "_", "-") {
			t.Errorf("%s's path %s ends in %q, not its verb", ep.Name, ep.Path, last)
		}
	}
}

// TestRights: what a call asks for beside seeing.
func TestRights(t *testing.T) {
	want := map[string]string{
		"instances.preview": accounts.RightWatch, "instances.speech": accounts.RightWatch, "files.delete": accounts.RightDeleteSubtitles, "files.never_again": accounts.RightDeleteSubtitles, "library.take_again": accounts.RightGetSubtitles, "files.correct_name": accounts.RightGetSubtitles, "files.choose": accounts.RightGetSubtitles, "sources.scan": access.RightSettings, "settings.metadata.test": access.RightSettings,
		"searches.pause": access.RightSettings, "searches.resume": access.RightSettings, "rounds.drop": access.RightSettings,
		"library.set_languages": access.RightSettings, "library.reset_languages": access.RightSettings,
		"files.delete_many": accounts.RightDeleteSubtitles, "sites.resume": access.RightConnections,
		"sources.root_folders": access.RightConnections, "reach.exposure": access.RightConnections,
	}
	for _, of := range []string{"sources.", "media_servers.", "sites."} {
		for _, verb := range []string{"get", "create", "save", "delete", "test"} {
			want[of+verb] = access.RightConnections
		}
	}
	delete(want, "sites.create")
	delete(want, "sites.delete")
	for _, name := range []string{
		"instances.search", "instances.candidates", "candidates.download", "history.fetch_again", "files.upload", "files.timing.save", "files.sync", "files.resync",
		"jobs.proposal", "jobs.apply_proposal", "jobs.cancel", "instances.set_lock", "instances.notify", "library.rescan", "library.search",
	} {
		want[name] = accounts.RightGetSubtitles
	}
	known := accounts.Rights()
	for _, ep := range own(table(t)) {
		asks := cmp.Or(want[ep.Name], access.RightView)
		if ep.Access.Class != httpwire.Scoped || ep.Access.Scope != asks {
			t.Errorf("%s asks for %q as %v, want %q", ep.Name, ep.Access.Scope, ep.Access.Class, asks)
		}
		if !slices.ContainsFunc(known, func(r account.Right) bool { return r.Name == ep.Access.Scope }) {
			t.Errorf("%s asks for %q, which nobody can give", ep.Name, ep.Access.Scope)
		}
		delete(want, ep.Name)
	}
	if len(want) > 0 {
		t.Errorf("no such calls: %v", want)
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
	for _, ep := range own(derived(t)) {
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
	owners := row(t, table(t), "jobs.cancel").Owners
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
	tbl := table(t)
	for _, ep := range own(tbl) {
		bare := ep
		bare.Codes = nil
		given := httpwire.Union(tbl, &bare, nil)
		for _, code := range ep.Codes {
			// Listed, invalid_body is the handler's to answer too.
			if slices.Contains(given, code) && code != httpwire.CodeInvalidBody {
				t.Errorf("%s lists %s, which its owners or features already give", ep.Name, code)
			}
		}
	}
}

func TestFileWritesTakeIfMatch(t *testing.T) {
	tbl := table(t)
	for _, name := range []string{"files.timing.save", "files.delete"} {
		if !row(t, tbl, name).IfMatch {
			t.Errorf("%s is not an IfMatch row", name)
		}
	}
	if q := row(t, tbl, "files.delete").Query; q != nil {
		t.Errorf("files.delete takes query %v, want none", q)
	}
	var withVersion []string
	for _, ep := range own(tbl) {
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
	for _, ep := range own(table(t)) {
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
