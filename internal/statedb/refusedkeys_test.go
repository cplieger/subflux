package statedb

import (
	"testing"
	"time"

	"github.com/cplieger/go/callgate"
)

// TestRefusedKeys: a refused key is kept under its server until it is forgotten.
func TestRefusedKeys(t *testing.T) {
	s := newStore(t)
	r := callgate.Record{At: time.UnixMilli(1_700_000_000_000).UTC(), Fingerprint: "one", Reason: callgate.DisableRepeated, Status: 401}
	for _, server := range []string{"server/source/tv", "server/source/films"} {
		if err := s.PutDisable(t.Context(), server, r); err != nil {
			t.Fatal(err)
		}
	}
	kept := func(server string) []callgate.Record {
		t.Helper()
		got, err := s.Disables(t.Context(), server)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := kept("server/source/tv"); len(got) != 1 || !got[0].At.Equal(r.At) || got[0].Fingerprint != "one" || got[0].Reason != r.Reason || got[0].Status != 401 {
		t.Errorf("kept %+v, want %+v", got, r)
	}
	if err := s.DeleteDisable(t.Context(), "server/source/tv", "one"); err != nil {
		t.Fatal(err)
	}
	if tv, films := kept("server/source/tv"), kept("server/source/films"); len(tv) != 0 || len(films) != 1 {
		t.Errorf("%d and %d are left, want 0 and 1", len(tv), len(films))
	}
}
