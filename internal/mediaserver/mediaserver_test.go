package mediaserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/jellyapi"
	"github.com/cplieger/plexapi/v4"
	"github.com/cplieger/subflux/internal/invented"
)

func serve(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func TestPlex(t *testing.T) {
	p := invented.NewPlex()
	p.Library("1", "movie", "/films")
	p.Library("2", "show", "/tv")
	p.Library("3", "movie", "/films/children")
	p.Library("4", "artist", "/films")
	p.Item("1", "10", "/films/A/A.mkv")
	p.Item("1", "11", "/films/children/B/B.mkv")
	p.Item("3", "31", "/films/children/B/B.mkv")
	p.Item("2", "20", "/tv/S/1x01-02.mkv")
	p.Item("2", "21", "/tv/S/1x01-02.mkv")
	server := serve(t, p)
	c, err := plexapi.New(server.URL, masked.NewSecret(invented.Key), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	s := Plex(c)
	if err := s.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, one := range []struct {
		video string
		want  error
		read  []string
	}{
		{"/films/A/A.mkv", nil, []string{"10"}},
		{"/films/children/B/B.mkv", nil, []string{"11", "31"}},
		{"/tv/S/1x01-02.mkv", nil, []string{"20", "21"}},
		{"/films/C/C.mkv", ErrNotYet, nil},
		{"/films2/A/A.mkv", ErrFolder, nil},
	} {
		if err := s.Tell(t.Context(), one.video); !errors.Is(err, one.want) {
			t.Errorf("%s: %v, want %v", one.video, err, one.want)
		}
		if got := p.Read(); !slices.Equal(got, one.read) {
			t.Errorf("%s: read again %q, want %q", one.video, got, one.read)
		}
	}
}

func TestJellyfin(t *testing.T) {
	var told []string
	server := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), invented.Key) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/Library/VirtualFolders":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"Name":"Films","CollectionType":"movies","ItemId":"00000000000000000000000000000101","Locations":["/films"]}]`))
		case "/Library/Media/Updated":
			var body struct {
				Updates []jellyapi.MediaUpdate `json:"Updates"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, u := range body.Updates {
				told = append(told, u.Path)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	c, err := jellyapi.New(server.URL, masked.NewSecret(invented.Key), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	s := Jellyfin(c)
	if err := errors.Join(s.Check(t.Context()), s.Tell(t.Context(), "/films/A/A.mkv")); err != nil {
		t.Fatal(err)
	}
	if err := s.Tell(t.Context(), "/tv/A/A.mkv"); !errors.Is(err, ErrFolder) {
		t.Errorf("%v, want ErrFolder", err)
	}
	if !slices.Equal(told, []string{"/films/A/A.mkv"}) {
		t.Errorf("told %q", told)
	}
}
