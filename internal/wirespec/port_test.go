package wirespec_test

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirecodes"
	"github.com/cplieger/subflux/internal/wirespec"
	"go.yaml.in/yaml/v4"
)

// serveOne serves ep alone, public and unkeyed, through b over a placeholder
// document the binder never reads, and answers req's recorder and, on a
// refusal, its envelope.
func serveOne(t *testing.T, ep httpwire.Endpoint, b httpwire.Binding, req *http.Request) (*httptest.ResponseRecorder, httpwire.Envelope) {
	t.Helper()
	ep.Keyed, ep.Status, ep.Access, ep.PersonActions = false, 0, httpwire.Access{Class: httpwire.Public}, nil
	if ep.Response == reflect.TypeFor[wirespec.JobDoc]() {
		ep.Response = nil
	}
	api, err := httpwire.New(tableOf(ep), []httpwire.Binding{b}, httpwire.WithSchema([]byte("{}")))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	var e httpwire.Envelope
	if rec.Code >= 400 {
		if e, err = httpwire.DecodeEnvelope(rec.Body.Bytes()); err != nil {
			t.Fatalf("body %q: %v", rec.Body, err)
		}
	}
	return rec, e
}

// tableOf is a table serving rows alone, describing each area they use,
// since Derive refuses an area no row is in.
func tableOf(rows ...httpwire.Endpoint) *httpwire.Table {
	tbl := &httpwire.Table{Catalog: wirecodes.Catalog, Prefix: "/api", Endpoints: rows}
	for _, ep := range rows {
		area, _, _ := strings.Cut(ep.Name, ".")
		if !slices.ContainsFunc(tbl.Areas, func(a httpwire.Area) bool { return a.Name == area }) {
			tbl.Areas = append(tbl.Areas, httpwire.Area{Name: area, Description: "Rows under test."})
		}
	}
	return tbl
}

func jsonRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	return req
}

// fieldsOf is e's fields as path and code pairs.
func fieldsOf(e httpwire.Envelope) [][2]string {
	var out [][2]string
	for _, f := range e.Fields {
		out = append(out, [2]string{f.Path, string(f.Code)})
	}
	return out
}

var rowName = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*(\.[a-z][a-z0-9]*(_[a-z0-9]+)*)+$`)

// TestRowNamesSnakeCase: every row is named area.snake_name, and each row
// once named in camelCase serves under its snake name alone.
func TestRowNamesSnakeCase(t *testing.T) {
	tbl := wirespec.Table()
	for _, ep := range tbl.Endpoints {
		if !rowName.MatchString(ep.Name) {
			t.Errorf("row %q is not area.snake_name", ep.Name)
		}
	}
	for camel, snake := range map[string]string{
		"instances.setLock":   "instances.set_lock",
		"files.setTiming":     "files.timing.save",
		"sources.rootFolders": "sources.root_folders",
		"mediaServers.list":   "media_servers.all",
	} {
		if slices.ContainsFunc(tbl.Endpoints, func(ep httpwire.Endpoint) bool { return ep.Name == camel }) {
			t.Errorf("the table still holds %s", camel)
		}
		if !slices.ContainsFunc(tbl.Endpoints, func(ep httpwire.Endpoint) bool { return ep.Name == snake }) {
			t.Errorf("the table has no %s row", snake)
		}
	}
	i := slices.IndexFunc(tbl.Endpoints, func(ep httpwire.Endpoint) bool { return ep.Name == "instances.set_lock" })
	if i < 0 {
		return
	}
	ran := false
	rec, e := serveOne(t, tbl.Endpoints[i], httpwire.Bind("instances.set_lock",
		func(_ context.Context, c httpwire.Call[wirespec.LockParams, httpwire.None, wirespec.LockRequest, httpwire.None]) (httpwire.None, error) {
			ran = c.Body.Locked
			return httpwire.None{}, nil
		}), jsonRequest(http.MethodPost, "/api/instances/7/locks/en/standard/set-lock", `{"locked":true}`))
	if rec.Code != http.StatusNoContent || !ran {
		t.Errorf("instances.set_lock answered %d %s, ran %v; want 204 from the handler", rec.Code, e.Code, ran)
	}
}

// TestSettingsRefusalAnswersInvalidBody: a settings refusal answers
// settings.save and settings.test as 400 invalid_body, each refused field
// in errcode's shape with its field code: a cross-field rule and an unknown
// key of the auth section, a map key of the search section as an element,
// and a refusal of the whole document as no field.
func TestSettingsRefusalAnswersInvalidBody(t *testing.T) {
	auth := parseNode(t, "session_idle_timeout: 2h\nsession_absolute_timeout: 1h\nbogus: 1\n")
	_, authErrs := accounts.ParseConfig(auth)
	_, searchErrs := search.ParseConfig(parseNode(t, "min_fit_by_target: {pt-BR: exact}\n"), language.Policy{})
	fields := slices.Concat(authErrs, searchErrs,
		[]formschema.FieldError{{Message: "config.yaml would be larger than 1 MiB"}})
	refusal := &formschema.RefusedError{Fields: fields}
	want := [][2]string{{"auth.bogus", "unknown"}, {"auth.session_absolute_timeout", "range"}, {"search.min_fit_by_target[pt-BR]", "enum"}}
	tbl := wirespec.Table()
	for _, name := range []string{"settings.save", "settings.test"} {
		t.Run(name, func(t *testing.T) {
			ep := *row(t, tbl, name)
			var b httpwire.Binding
			target, body := "/api/settings", `{"document":{},"unchanged":[]}`
			if name == "settings.save" {
				b = httpwire.Bind(name, func(context.Context, httpwire.Call[httpwire.None, httpwire.None, wirespec.SettingsSaveRequest, httpwire.None]) (wirespec.SettingsSaved, error) {
					return wirespec.SettingsSaved{}, refusal
				})
			} else {
				target, body = "/api/settings/test", `{"entry":{},"unchanged":[],"section":"sources"}`
				b = httpwire.Bind(name, func(context.Context, httpwire.Call[httpwire.None, httpwire.None, wirespec.SettingsTestRequest, httpwire.None]) (wirespec.TestResult, error) {
					return wirespec.TestResult{}, refusal
				})
			}
			req := jsonRequest(ep.Method, target, body)
			if ep.IfMatch {
				req.Header.Set("If-Match", `"r"`)
			}
			rec, e := serveOne(t, ep, b, req)
			got := fieldsOf(e)
			slices.SortFunc(got, func(a, b [2]string) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
			if rec.Code != http.StatusBadRequest || e.Code != httpwire.CodeInvalidBody || !slices.Equal(got, want) {
				t.Errorf("answered %d %s with fields %v; want 400 invalid_body with %v", rec.Code, e.Code, got, want)
			}
			if slices.Contains(row(t, derived(t), name).Errors, "settings_invalid") {
				t.Errorf("%s's union still holds settings_invalid", name)
			}
		})
	}
	if _, ok := wirecodes.Catalog.Lookup("settings_invalid"); ok {
		t.Error("the catalog still holds settings_invalid")
	}
}

func parseNode(t *testing.T, text string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Content[0]
}

// TestNullOptionalMemberRefused: a null on files.timing.save's optional
// timing member answers invalid_body at that member before the handler.
func TestNullOptionalMemberRefused(t *testing.T) {
	tbl := wirespec.Table()
	i := slices.IndexFunc(tbl.Endpoints, func(ep httpwire.Endpoint) bool { return ep.Path == "/instances/{instance}/files/{name}/timing" })
	if i < 0 {
		t.Fatal("the table has no file timing row")
	}
	ep := tbl.Endpoints[i]
	ran := false
	req := jsonRequest(http.MethodPut, "/api/instances/7/files/a.en.srt/timing", `{"timing":null,"proposal":"00000000000000000000000000000000"}`)
	req.Header.Set("If-Match", `"`+string(wirespec.FileTag(mediawrite.Expectation{Generation: 1}))+`"`)
	rec, e := serveOne(t, ep, httpwire.Bind(ep.Name,
		func(context.Context, httpwire.Call[wirespec.FileParams, httpwire.None, wirespec.TimingRequest, httpwire.None]) (wirespec.FileDoc, error) {
			ran = true
			return wirespec.FileDoc{}, nil
		}), req)
	if rec.Code != http.StatusBadRequest || e.Code != httpwire.CodeInvalidBody || ran || !slices.Equal(fieldsOf(e), [][2]string{{"timing", "malformed"}}) {
		t.Errorf("a null timing answered %d %s with fields %v, ran %v; want 400 invalid_body at timing malformed before the handler", rec.Code, e.Code, fieldsOf(e), ran)
	}
}

// TestTimingShapeRefusedAtTheBinder: a timing that lacks a member of its kind
// or holds another kind's answers invalid_body at that member before the
// handler.
func TestTimingShapeRefusedAtTheBinder(t *testing.T) {
	const segments = `[{"from_ms":0,"to_ms":500,"offset_ms":1},{"from_ms":500,"to_ms":0,"offset_ms":2}]`
	for name, c := range map[string]struct {
		body string
		want [2]string
	}{
		"no kind":                       {`{}`, [2]string{"timing.kind", "union"}},
		"an unknown kind":               {`{"kind":"warp"}`, [2]string{"timing.kind", "union"}},
		"an identity with ms":           {`{"kind":"identity","ms":0}`, [2]string{"timing.ms", "union"}},
		"a shift without ms":            {`{"kind":"shift"}`, [2]string{"timing.ms", "required"}},
		"a shift with a scale":          {`{"kind":"shift","ms":1,"scale":1}`, [2]string{"timing.scale", "union"}},
		"a shift past 6 h":              {`{"kind":"shift","ms":21600001}`, [2]string{"timing.ms", "range"}},
		"a linear without offset_ms":    {`{"kind":"linear","scale":1.05}`, [2]string{"timing.offset_ms", "required"}},
		"a linear with segments":        {`{"kind":"linear","scale":1.05,"offset_ms":0,"segments":` + segments + `}`, [2]string{"timing.segments", "union"}},
		"a piecewise without a scale":   {`{"kind":"piecewise","segments":` + segments + `}`, [2]string{"timing.scale", "required"}},
		"a piecewise with offset_ms":    {`{"kind":"piecewise","scale":1,"offset_ms":0,"segments":` + segments + `}`, [2]string{"timing.offset_ms", "union"}},
		"a piecewise without segments":  {`{"kind":"piecewise","scale":1}`, [2]string{"timing.segments", "required"}},
		"a piecewise with one segment":  {`{"kind":"piecewise","scale":1,"segments":[{"from_ms":0,"to_ms":0,"offset_ms":1}]}`, [2]string{"timing.segments", "range"}},
		"a segment that starts at -1 s": {`{"kind":"piecewise","scale":1,"segments":[{"from_ms":-1000,"to_ms":0,"offset_ms":1},{"from_ms":0,"to_ms":0,"offset_ms":1}]}`, [2]string{"timing.segments[0].from_ms", "range"}},
	} {
		t.Run(name, func(t *testing.T) {
			set, ran := *row(t, wirespec.Table(), "files.timing.save"), false
			req := jsonRequest(http.MethodPut, "/api/instances/7/files/a.en.srt/timing", `{"timing":`+c.body+`,"proposal":"00000000000000000000000000000000"}`)
			req.Header.Set("If-Match", `"`+string(wirespec.FileTag(mediawrite.Expectation{Generation: 1}))+`"`)
			rec, e := serveOne(t, set, httpwire.Bind(set.Name,
				func(context.Context, httpwire.Call[wirespec.FileParams, httpwire.None, wirespec.TimingRequest, httpwire.None]) (wirespec.FileDoc, error) {
					ran = true
					return wirespec.FileDoc{}, nil
				}), req)
			if rec.Code != http.StatusBadRequest || e.Code != httpwire.CodeInvalidBody || ran || !slices.Equal(fieldsOf(e), [][2]string{c.want}) {
				t.Errorf("answered %d %s with fields %v, ran %v; want 400 invalid_body with %v before the handler", rec.Code, e.Code, fieldsOf(e), ran, c.want)
			}
		})
	}
}

// TestUnchangedBindsAsSet: settings.save's and settings.test's unchanged
// paths reach the handler sorted with their repeats dropped, so the same
// set binds the same in any order.
func TestUnchangedBindsAsSet(t *testing.T) {
	tbl := wirespec.Table()
	want := wirespec.SecretPaths{"providers.a.api_key", "sources[0].api_key"}
	for _, order := range []string{
		`["sources[0].api_key","providers.a.api_key"]`,
		`["providers.a.api_key","sources[0].api_key","providers.a.api_key"]`,
	} {
		var got wirespec.SecretPaths
		save := httpwire.Bind("settings.save", func(_ context.Context, c httpwire.Call[httpwire.None, httpwire.None, wirespec.SettingsSaveRequest, httpwire.None]) (wirespec.SettingsSaved, error) {
			got = c.Body.Unchanged
			return wirespec.SettingsSaved{Mode: settings.ModeActive}, nil
		})
		req := jsonRequest(http.MethodPut, "/api/settings", `{"document":{},"unchanged":`+order+`}`)
		req.Header.Set("If-Match", `"r"`)
		rec, e := serveOne(t, *row(t, tbl, "settings.save"), save, req)
		if rec.Code != http.StatusOK || !slices.Equal(got, want) {
			t.Errorf("settings.save with %s answered %d %s and bound %v, want 200 and %v", order, rec.Code, e.Code, got, want)
		}
		got = nil
		test := httpwire.Bind("settings.test", func(_ context.Context, c httpwire.Call[httpwire.None, httpwire.None, wirespec.SettingsTestRequest, httpwire.None]) (wirespec.TestResult, error) {
			got = c.Body.Unchanged
			return wirespec.TestResult{OK: true}, nil
		})
		rec, e = serveOne(t, *row(t, tbl, "settings.test"), test, jsonRequest(http.MethodPost, "/api/settings/test", `{"entry":{},"section":"sources","unchanged":`+order+`}`))
		if rec.Code != http.StatusOK || !slices.Equal(got, want) {
			t.Errorf("settings.test with %s answered %d %s and bound %v, want 200 and %v", order, rec.Code, e.Code, got, want)
		}
	}
}

// ownerCodes is every owner's sentinel and the code it answers.
var ownerCodes = []struct {
	owner *httpwire.Owner
	codes map[error]errcode.Code
}{
	{statedb.Owner, map[error]errcode.Code{statedb.ErrNotLockable: "not_lockable"}},
	{status.Owner, map[error]errcode.Code{
		status.ErrKeyReused: httpwire.CodeIdempotencyKeyReused, status.ErrJobCapacity: "job_capacity", status.ErrJobUnrecorded: "job_unrecorded",
		status.ErrUnknownJob: "job_unknown", status.ErrNotCancellable: "job_not_cancellable",
	}},
	{status.CancelOwner, map[error]errcode.Code{status.ErrJobNotOwned: "job_not_owned"}},
	{mediawrite.Owner, map[error]errcode.Code{
		mediawrite.ErrInvalidRef: httpwire.CodeNotFound, mediawrite.ErrExpectation: httpwire.CodeStaleVersion, mediawrite.ErrPathPending: "write_pending",
		mediawrite.ErrOutsideRoot: "outside_root", mediawrite.ErrRootUnavailable: "media_root_unavailable", mediawrite.ErrOrderUnavailable: "order_unavailable",
	}},
	{timing.Owner, map[error]errcode.Code{timing.ErrTimingInvalid: "timing_invalid", timing.ErrFormatUnsupported: "format_unsupported"}},
	{search.Owner, map[error]errcode.Code{
		search.ErrVariantUnserved: "variant_unserved", search.ErrCandidateUnknown: "candidate_unknown", search.ErrSearchCapacity: "search_capacity",
		search.ErrInstanceUnknown: "instance_unknown", search.ErrTargetUnconfigured: "target_unconfigured", search.ErrOrderUnavailable: "order_unavailable",
	}},
	{scan.Owner, map[error]errcode.Code{scan.ErrScanCapacity: "scan_capacity"}},
	{syncsched.Owner, map[error]errcode.Code{
		syncsched.ErrSyncCapacity: "sync_capacity", syncsched.ErrPreviewCapacity: "preview_capacity", syncsched.ErrPreviewRange: "preview_range",
	}},
	{settings.Owner, map[error]errcode.Code{settings.ErrActivation: "activation_failed", settings.ErrClosed: "settings_closing", settings.ErrConflict: httpwire.CodeStaleVersion}},
}

// TestOwnerCodesAnswer: each owner sentinel, wrapped as a handler passes it
// on, answers its code through a row listing that owner, and each owner
// maps no sentinel beyond the ones listed here.
func TestOwnerCodesAnswer(t *testing.T) {
	for _, oc := range ownerCodes {
		t.Run(oc.owner.Name, func(t *testing.T) {
			var sentinels int
			for _, c := range oc.owner.Codes {
				if c.Err != nil {
					sentinels++
				}
			}
			if sentinels != len(oc.codes) {
				t.Errorf("the owner maps %d sentinels, want %d", sentinels, len(oc.codes))
			}
			for sentinel, want := range oc.codes {
				ep := httpwire.Endpoint{Name: "probe.run", Method: http.MethodGet, Path: "/probe/run", Owners: []*httpwire.Owner{oc.owner}, Summary: "Probe", Description: "Answers the owner sentinel it is given."}
				rec, e := serveOne(t, ep, httpwire.Bind("probe.run", func(context.Context, httpwire.Call[httpwire.None, httpwire.None, httpwire.None, httpwire.None]) (httpwire.None, error) {
					return httpwire.None{}, fmt.Errorf("a call failed: %w", sentinel)
				}), httptest.NewRequest(http.MethodGet, "/api/probe/run", nil))
				if e.Code != want {
					t.Errorf("%v answered %d %s, want %s", sentinel, rec.Code, e.Code, want)
				}
			}
		})
	}
}
