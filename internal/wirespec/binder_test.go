package wirespec_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirespec"
)

// TestKeyedRowsTakeAPIKeys: every Keyed row names the api_key scheme alone,
// and every other row that is not Public takes the session and the API key.
func TestKeyedRowsTakeAPIKeys(t *testing.T) {
	for _, ep := range derived(t).Endpoints {
		want := []string{"session", "api_key"}
		switch {
		case ep.Access.Class == httpwire.Public:
			want = nil
		case ep.Keyed:
			want = []string{"api_key"}
		}
		if !slices.Equal(ep.Access.Schemes, want) {
			t.Errorf("%s accepts %v, want %v", ep.Name, ep.Access.Schemes, want)
		}
	}
}

// TestResyncBatchBoundedBeforeHandler: the binder refuses a files.resync
// body over syncsched.MaxBatch files by ResyncFiles' Count before the
// handler runs, so Resync never meets ErrBatchTooLarge from the API. The
// row is served alone, unkeyed and public, over a placeholder document the
// binder never reads, since only its body type is under test.
func TestResyncBatchBoundedBeforeHandler(t *testing.T) {
	ep := *row(t, wirespec.Table(), "files.resync")
	ep.Keyed, ep.Status, ep.Response, ep.Access, ep.Owners = false, 0, nil, httpwire.Access{Class: httpwire.Public}, nil
	ran := false
	api, err := httpwire.New(tableOf(ep), []httpwire.Binding{
		httpwire.Bind("files.resync", func(context.Context, httpwire.Call[httpwire.None, httpwire.None, wirespec.ResyncRequest, httpwire.None]) (httpwire.None, error) {
			ran = true
			return httpwire.None{}, nil
		}),
	}, httpwire.WithSchema([]byte("{}")))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	post := func(n int) (*httptest.ResponseRecorder, httpwire.Envelope) {
		t.Helper()
		file := wirespec.ResyncFile{
			Ref:     wirespec.FileRefDoc{Name: "a.en.srt", InstanceID: statedb.InstanceID(1)},
			Version: wirespec.FileTag(mediawrite.Expectation{Generation: 1}),
		}
		body, err := json.Marshal(wirespec.ResyncRequest{Files: slices.Repeat([]wirespec.ResyncFile{file}, n), Method: timing.MethodReference})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/files/resync", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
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
	if rec, e := post(syncsched.MaxBatch); rec.Code != http.StatusNoContent || !ran {
		t.Fatalf("a batch of %d answered %d %s, ran %v; want 204 from the handler", syncsched.MaxBatch, rec.Code, e.Code, ran)
	}
	ran = false
	rec, e := post(syncsched.MaxBatch + 1)
	if rec.Code != http.StatusBadRequest || e.Code != httpwire.CodeInvalidBody || ran {
		t.Errorf("a batch of %d answered %d %s, ran %v; want 400 invalid_body before the handler", syncsched.MaxBatch+1, rec.Code, e.Code, ran)
	}
}
