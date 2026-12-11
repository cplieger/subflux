package mediasource_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
)

// pinger is a kind whose every adapter records the entry it pings and
// answers by url: "refused" Unauthorized, "radarr" a Radarr answering, any
// other nil.
type pinger struct {
	mu     sync.Mutex
	pinged []string
}

func (p *pinger) kind(typ string, schema formschema.Schema) mediasource.AdapterKind {
	return mediasource.AdapterKind{Type: typ, Schema: schema, New: func(cfg mediasource.Config, _ mediasource.Deps) (mediasource.Adapter, error) {
		url := cfg.Values.String("url")
		return &script{caps: allCaps, probe: func(context.Context) error {
			p.mu.Lock()
			p.pinged = append(p.pinged, string(cfg.ID))
			p.mu.Unlock()
			switch url {
			case "refused":
				return arrtest.Status(401, "Unauthorized")
			case "server":
				return arrtest.Status(500, "MARKER")
			case "plain":
				return errors.New("MARKER")
			case "diagnostic":
				return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errtext.New("Sonarr GET /api/v3/system/status timed out")}
			case "radarr":
				return errors.New("arrapi: the URL answers as Radarr, not Sonarr")
			}
			return nil
		}}, nil
	}}
}

func (p *pinger) got() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := slices.Clone(p.pinged)
	slices.Sort(out)
	return out
}

func entryOf(t *testing.T, id, typ, url, key, public string) mediasource.Config {
	t.Helper()
	doc := "url: " + url + "\napi_key: " + key + "\n"
	if public != "" {
		doc += "public_url: " + public + "\n"
	}
	vals, errs := arrSchema.Decode(parseYAML(t, doc))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return mediasource.Config{ID: media.SourceID(id), Type: typ, Values: vals}
}

func TestCheckSaved(t *testing.T) {
	p := &pinger{}
	kinds := []mediasource.AdapterKind{p.kind("sonarr", arrSchema), p.kind("radarr", arrSchema), p.kind("fake", sourcetest.FakeSchema)}
	fakeEntry := func(id, url, token string) mediasource.Config {
		vals, errs := sourcetest.FakeSchema.Decode(parseYAML(t, "url: "+url+"\ntoken: "+token+"\n"))
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		return mediasource.Config{ID: media.SourceID(id), Type: "fake", Values: vals}
	}
	prev := []mediasource.Config{
		entryOf(t, "keyed", "sonarr", "http://a", "k1", ""),
		entryOf(t, "same", "sonarr", "http://b", "k1", ""),
		entryOf(t, "typed", "sonarr", "http://c", "k1", ""),
		entryOf(t, "public", "sonarr", "http://d", "k1", "https://old.example"),
		fakeEntry("tok", "http://f", "t1"),
		fakeEntry("furl", "http://g", "t1"),
		entryOf(t, "mapped", "sonarr", "http://h", "k1", ""),
		entryOf(t, "excluded", "sonarr", "http://i", "k1", ""),
	}
	next := []mediasource.Config{
		entryOf(t, "keyed", "sonarr", "http://a", "k2", ""),
		entryOf(t, "same", "sonarr", "http://b", "k1", ""),
		entryOf(t, "typed", "radarr", "http://c", "k1", ""),
		entryOf(t, "public", "sonarr", "http://d", "k1", "https://new.example"),
		fakeEntry("tok", "http://f", "t2"),
		fakeEntry("furl", "http://g2", "t1"),
		entryOf(t, "mapped", "sonarr", "http://h", "k1", ""),
		entryOf(t, "excluded", "sonarr", "http://i", "k1", ""),
		entryOf(t, "added", "radarr", "http://e", "k1", ""),
	}
	next[6].PathMappings = []mediasource.PathMapping{{From: "/tv", To: "/media/tv"}}
	next[7].ExcludeTags = []string{"kids"}
	if errs := mediasource.CheckSaved(t.Context(), kinds, mediasource.Deps{}, prev, next); len(errs) > 0 {
		t.Fatalf("CheckSaved = %v, want every ping answering", errs)
	}
	if got, want := p.got(), []string{"added", "excluded", "furl", "keyed", "mapped", "tok", "typed"}; !slices.Equal(got, want) {
		t.Errorf("pinged %q, want %q: every entry but the unchanged one and the display-only edit", got, want)
	}

	t.Run("a refused ping is a field error at the entry's index", func(t *testing.T) {
		bad := entryOf(t, "bad", "sonarr", "refused", "k", "")
		bad.Index = 3
		errs := mediasource.CheckSaved(t.Context(), kinds, mediasource.Deps{}, nil, []mediasource.Config{bad})
		if len(errs) != 1 || errs[0].Path != "sources[3]" {
			t.Fatalf("CheckSaved = %v, want one error at sources[3]", errs)
		}
		if want := "the connection check failed: bad refused subflux's credentials; failing request: Probe: HTTP 401"; errs[0].Message != want {
			t.Errorf("message %q, want %q", errs[0].Message, want)
		}
	})
	t.Run("a server's or library's text stays out of the field message", func(t *testing.T) {
		for url, want := range map[string]string{
			"server": "the connection check failed: bad cannot be reached; failing request: Probe: HTTP 500",
			"plain":  "the connection check failed: bad answered something subflux cannot read; failing request: Probe",
			// An adapter's own sentence naming an application and a route.
			"diagnostic": "the connection check failed: bad cannot be reached; failing request: Probe",
		} {
			errs := mediasource.CheckSaved(t.Context(), kinds, mediasource.Deps{}, nil, []mediasource.Config{entryOf(t, "bad", "sonarr", url, "k", "")})
			if len(errs) != 1 || errs[0].Message != want {
				t.Errorf("CheckSaved(url %s) = %v, want one message %q", url, errs, want)
			}
		}
	})
	t.Run("no prev pings every entry", func(t *testing.T) {
		p.pinged = nil
		if errs := mediasource.CheckSaved(t.Context(), kinds, mediasource.Deps{}, nil, prev); len(errs) > 0 || len(p.got()) != len(prev) {
			t.Errorf("CheckSaved from no snapshot = %v, pinged %q; want all %d", errs, p.got(), len(prev))
		}
	})
}

func probeErr(_ mediasource.Probe, err error) error { return err }

func TestProbeEntry(t *testing.T) {
	p := &pinger{}
	kinds := []mediasource.AdapterKind{p.kind("sonarr", arrSchema)}
	ctx := t.Context()
	if err := probeErr(mediasource.ProbeEntry(ctx, kinds, mediasource.Deps{}, entryOf(t, "s", "sonarr", "refused", "k", ""))); causeOf(t, err) != mediasource.Unauthorized {
		t.Errorf("a refused key = %v, want unauthorized", err)
	}
	err := probeErr(mediasource.ProbeEntry(ctx, kinds, mediasource.Deps{}, entryOf(t, "s", "sonarr", "radarr", "k", "")))
	if causeOf(t, err) != mediasource.Protocol {
		t.Errorf("a Radarr URL in a Sonarr entry = %v, want protocol", err)
	}
	var se *mediasource.SourceError
	if errors.As(err, &se); se.Source != "s" || se.Op != "Probe" {
		t.Errorf("error names %q %q, want the entry and Probe, as a Set's would", se.Source, se.Op)
	}
	err = probeErr(mediasource.ProbeEntry(ctx, kinds, mediasource.Deps{}, entryOf(t, "s", "plex", "http://a", "k", "")))
	if err == nil || errors.As(err, &se) {
		t.Errorf("an unknown type = %v, want a plain error", err)
	}
	t.Run("a constructor's field refusal renders as its message", func(t *testing.T) {
		kinds := arrKinds(&arrKind{})
		cfg := entryOf(t, "s", "sonarr", "ftp://a", "k", "")
		const want = "mediasource: source s: url: must be an absolute http or https URL"
		if line := errtext.Line(probeErr(mediasource.ProbeEntry(t.Context(), kinds, mediasource.Deps{}, cfg))); line != want {
			t.Errorf("ProbeEntry's refusal = %q, want %q", line, want)
		}
		if _, err := mediasource.NewSet(kinds, []mediasource.Config{cfg}, mediasource.Deps{}, nil); errtext.Line(err) != want {
			t.Errorf("NewSet's refusal = %q, want %q", errtext.Line(err), want)
		}
	})
	t.Run("a hung upstream is unreachable at 10s", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hung := mediasource.AdapterKind{Type: "sonarr", New: func(mediasource.Config, mediasource.Deps) (mediasource.Adapter, error) {
				return &script{caps: allCaps, probe: func(ctx context.Context) error {
					<-ctx.Done()
					return &mediasource.SourceError{Cause: mediasource.Protocol, Err: ctx.Err()}
				}}, nil
			}}
			start := time.Now()
			err := probeErr(mediasource.ProbeEntry(t.Context(), []mediasource.AdapterKind{hung}, mediasource.Deps{}, entryOf(t, "s", "sonarr", "http://a", "k", "")))
			if causeOf(t, err) != mediasource.Unreachable || time.Since(start) != 10*time.Second {
				t.Errorf("ProbeEntry = %v after %v, want unreachable at 10s", err, time.Since(start))
			}
		})
	})
}

func TestCheckSavedAgainstProbe(t *testing.T) {
	bare := mediasource.Capabilities{Kinds: allCaps.Kinds}
	kinds := []mediasource.AdapterKind{scriptKind("bare", &script{caps: bare}), scriptKind("full", &script{caps: allCaps})}
	mapped := []mediasource.PathMapping{{From: "/tv", To: "/media/tv"}}
	cases := []struct {
		name  string
		cfg   mediasource.Config
		paths []string
	}{
		{"explicit exclusion without Tags", mediasource.Config{Type: "bare", PathMappings: mapped, ExcludeTags: []string{"kids"}}, []string{"sources[2].exclude_tags"}},
		{"no exclusion named without Tags", mediasource.Config{Type: "bare", PathMappings: mapped}, nil},
		{"explicit empty exclusion without Tags", mediasource.Config{Type: "bare", PathMappings: mapped, ExcludeTags: []string{}}, nil},
		{"no mappings without Folders", mediasource.Config{Type: "bare"}, []string{"sources[2].path_mappings"}},
		{"both", mediasource.Config{Type: "bare", ExcludeTags: []string{"kids"}}, []string{"sources[2].path_mappings", "sources[2].exclude_tags"}},
		{"a source serving both", mediasource.Config{Type: "full", ExcludeTags: []string{"kids"}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.cfg.ID, c.cfg.Index = "s", 2
			errs := mediasource.CheckSaved(t.Context(), kinds, mediasource.Deps{}, nil, []mediasource.Config{c.cfg})
			var paths []string
			for _, e := range errs {
				paths = append(paths, e.Path)
			}
			if !slices.Equal(paths, c.paths) {
				t.Errorf("CheckSaved = %v, want errors at %q", errs, c.paths)
			}
		})
	}
	t.Run("the messages", func(t *testing.T) {
		cfg := mediasource.Config{ID: "s", Type: "bare", ExcludeTags: []string{"kids"}}
		errs := mediasource.CheckSaved(t.Context(), kinds, mediasource.Deps{}, nil, []mediasource.Config{cfg})
		want := []string{
			"Script lists no folders: add path mappings",
			"Script lists no tags, so the excluded tags cannot be applied: clear the list",
		}
		if len(errs) != 2 || errs[0].Message != want[0] || errs[1].Message != want[1] {
			t.Errorf("CheckSaved = %v, want %q", errs, want)
		}
	})
}
