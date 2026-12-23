package animemap

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/cplieger/animap/mapread"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providertest"
)

const (
	apiHost   = "api.github.com"
	assetHost = "release-assets.githubusercontent.com"
	publisher = "github-actions[bot]"
	// marker is in every asset redirect's signed query, so a test can tell
	// a URL reached a log or an error.
	marker = "MARKERa1b2c3d4"
	first  = "v2026.11.01"
)

// release is one release of the fake: its document's bytes, and when set a
// sidecar replacing the true one and an author replacing publisher.
type release struct {
	body    []byte
	sidecar string
	author  string
}

// fakeGitHub serves animap's releases as mapread reads them: releases/latest,
// each release's record on the API host, and its assets behind a redirect to
// the asset host carrying a signed query. answer, when set, answers a request
// first.
type fakeGitHub struct {
	answer   func(http.ResponseWriter, *http.Request) bool
	releases map[string]release
	latest   string
	reqs     []string
	mu       sync.Mutex
}

// newFake is a fake whose latest release, first, holds a valid document.
func newFake(t testing.TB) *fakeGitHub {
	g := &fakeGitHub{releases: map[string]release{}}
	g.publish(first, release{body: validDoc(t)})
	return g
}

func validDoc(t testing.TB) []byte {
	t.Helper()
	b, err := mapread.Encode(&mapread.Document{
		Version:     mapread.Version,
		GeneratedAt: "2026-11-01T00:00:00Z",
		Sources:     mapread.Sources{Mapping: mapread.MappingSource{Revision: "r"}, AniDB: mapread.AniDBSource{TitlesDump: "2026-10-31"}},
		Attribution: mapread.Attribution{License: "ODbL-1.0", LicenseURL: "u", ContentsLicense: "DbCL-1.0", ContentsLicenseURL: "u", Notice: "n"},
		Anime:       []mapread.Anime{},
		Entries:     []mapread.Entry{},
		TVDB:        []mapread.SeriesOrders{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// publish adds a release and makes it the latest.
func (g *fakeGitHub) publish(tag string, r release) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.releases[tag], g.latest = r, tag
}

func (g *fakeGitHub) setAnswer(f func(http.ResponseWriter, *http.Request) bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.answer = f
}

// count is how many requests' host and path end in suffix.
func (g *fakeGitHub) count(suffix string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, r := range g.reqs {
		if strings.HasSuffix(r, suffix) {
			n++
		}
	}
	return n
}

// onAssetHost is the host and path first's asset file is served at.
func onAssetHost(file string) string { return assetHost + "/" + first + "/" + file }

func (g *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.reqs = append(g.reqs, r.Host+r.URL.Path)
	answer, latest := g.answer, g.latest
	g.mu.Unlock()
	if answer != nil && answer(w, r) {
		return
	}
	const repo = "/cplieger/animap/releases/"
	switch p := strings.TrimPrefix(r.URL.Path, repo); {
	case r.Host == "github.com" && p == "latest":
		w.Header().Set("Location", "https://github.com"+repo+"tag/"+latest)
		w.WriteHeader(http.StatusFound)
	case r.Host == "github.com" && strings.HasPrefix(p, "download/"):
		w.Header().Set("Location", "https://"+assetHost+"/"+strings.TrimPrefix(p, "download/")+"?sig="+marker)
		w.WriteHeader(http.StatusFound)
	case r.Host == apiHost:
		tag, ok := strings.CutPrefix(r.URL.Path, "/repos"+repo+"tags/")
		rel, found := g.release(tag)
		if !ok || !found {
			http.NotFound(w, r)
			return
		}
		sum := sha256.Sum256(rel.body)
		_, _ = fmt.Fprintf(w, `{"tag_name":%q,"author":{"login":%q},"assets":[`+
			`{"name":"animap.json","digest":"sha256:%x","uploader":{"login":%q}},`+
			`{"name":"animap.json.sha256","uploader":{"login":%q}}]}`,
			tag, cmp.Or(rel.author, publisher), sum, publisher, publisher)
	case r.Host == assetHost:
		tag, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		rel, found := g.release(tag)
		switch {
		case !found:
			http.NotFound(w, r)
		case file == mapread.SidecarName && rel.sidecar != "":
			_, _ = w.Write([]byte(rel.sidecar))
		case file == mapread.SidecarName:
			sum := sha256.Sum256(rel.body)
			_, _ = fmt.Fprintf(w, "%s  animap.json\n", hex.EncodeToString(sum[:]))
		case file == mapread.AssetName:
			_, _ = w.Write(rel.body)
		default:
			http.NotFound(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}

func (g *fakeGitHub) release(tag string) (release, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.releases[tag]
	return r, ok
}

// serve answers the map's hosts through h and returns the context to call
// through and a Client pinned to Hosts.
func serve(t *testing.T, h http.Handler) (context.Context, provider.Client) {
	t.Helper()
	ctx := providertest.Serve(t, t.Context(), h, Hosts()...)
	var c provider.Client
	e := provider.Entry{ID: "animemap", Hosts: Hosts(), New: func(got provider.Client, _ formschema.Values) (provider.Adapter, error) {
		c = got
		return nil, nil
	}}
	if _, err := provider.Build(e, provider.Config{ID: e.ID, Enabled: true}, new(provider.Robots), nil); err != nil {
		t.Fatal(err)
	}
	return ctx, c
}

// textLogs sends the default logger's lines to the returned buffer until t
// ends.
func textLogs(t *testing.T) *bytes.Buffer {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &logs
}
