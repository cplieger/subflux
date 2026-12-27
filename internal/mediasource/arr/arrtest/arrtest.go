// Package arrtest serves a Sonarr's or Radarr's recorded answers to the
// adapters' tests, in process or over a socket, and checks a recording
// directory holds no credential.
package arrtest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/arrtest"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
	"go.yaml.in/yaml/v4"
)

// Key is the API key every test entry sends, and RotatedKey the one an
// entry sends after a test rotates it; placeholders, not credentials.
const (
	Key        = "test-key-arr"
	RotatedKey = "test-key-arr-rotated"
)

// Status is the source failure arr.Classify makes of an arr server answering
// code with message, its JSON body holding message too.
func Status(code int, message string) *mediasource.SourceError {
	return arr.Classify(&arrapi.StatusError{Code: code, Path: "/api/v3/system/status", Message: message, Body: `{"message":"` + message + `"}`})
}

// Config is an entry for app at url sending Key, decoded by arr.Schema as
// ParseConfigs would; publicURL "" leaves public_url unset.
func Config(t testing.TB, app, url, publicURL string) mediasource.Config {
	t.Helper()
	return config(t, app, url, publicURL, Key)
}

// RotatedConfig is Config at url sending RotatedKey.
func RotatedConfig(t testing.TB, app, url string) mediasource.Config {
	t.Helper()
	return config(t, app, url, "", RotatedKey)
}

func config(t testing.TB, app, url, publicURL, key string) mediasource.Config {
	t.Helper()
	doc := "url: " + url + "\napi_key: " + key + "\n"
	if publicURL != "" {
		doc += "public_url: " + publicURL + "\n"
	}
	var n yaml.Node
	if err := yaml.Unmarshal([]byte(doc), &n); err != nil {
		t.Fatal(err)
	}
	vals, errs := arr.Schema(app).Decode(n.Content[0])
	if len(errs) > 0 {
		t.Fatalf("arrtest: %v", errs)
	}
	return mediasource.Config{Values: vals, ID: media.SourceID(strings.ToLower(app)), Type: strings.ToLower(app)}
}

// Server is arrapi's stand-in, serving a recording of ours.
type Server = arrtest.Server

// Request is one request the server answered.
type Request = arrtest.Request

// Load serves the recording in dir.
func Load(t testing.TB, dir string) *Server {
	t.Helper()
	return arrtest.Load(t, os.DirFS(dir))
}

// HistoryNamesListed fails t for each history record, in every recording
// under dir, whose idKey ("seriesId" or "movieId") names no root of that
// recording's list file, so a recording publishes no download of a series
// or movie it was not cut to.
func HistoryNamesListed(t *testing.T, dir, list, idKey string) {
	t.Helper()
	recordings, err := filepath.Glob(filepath.Join(dir, "*", "history-since.json"))
	if err != nil || len(recordings) == 0 {
		t.Fatalf("arrtest: no history recording under %s: %v", dir, err)
	}
	for _, f := range recordings {
		var roots []struct{ ID int }
		var history []map[string]any
		readJSON(t, filepath.Join(filepath.Dir(f), list), &roots)
		readJSON(t, f, &history)
		listed := map[float64]bool{}
		for _, r := range roots {
			listed[float64(r.ID)] = true
		}
		for _, h := range history {
			if id, ok := h[idKey].(float64); !ok || !listed[id] {
				t.Errorf("%s: record %v names %s %v, which %s does not list", f, h["id"], idKey, h[idKey], list)
			}
		}
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}
