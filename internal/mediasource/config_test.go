package mediasource_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/radarr"
	"github.com/cplieger/subflux/internal/mediasource/sonarr"
)

func aSource() mediasource.Config {
	return mediasource.Config{ID: "tv", Type: "sonarr", URL: "http://sonarr:8989", APIKey: masked.NewSecret("k1"), Enabled: true}
}

func TestConfigCheck(t *testing.T) {
	kinds := []mediasource.AdapterKind{sonarr.Kind, radarr.Kind}
	long := strings.Repeat("a", 65)
	many := make([]mediasource.PathMapping, 33)
	for i := range many {
		many[i] = mediasource.PathMapping{From: fmt.Sprintf("/%d", i), To: fmt.Sprintf("/to/%d", i)}
	}
	for name, c := range map[string]struct {
		edit func(*mediasource.Config)
		want string // path and code of each refusal
	}{
		"a whole one":             {func(*mediasource.Config) {}, ""},
		"no key yet":              {func(c *mediasource.Config) { c.APIKey = masked.Secret{} }, ""},
		"a path in the address":   {func(c *mediasource.Config) { c.URL, c.PublicURL = "https://home/sonarr", "https://tv.example.com/" }, ""},
		"an id with a capital":    {func(c *mediasource.Config) { c.ID = "TV" }, "id malformed"},
		"no id":                   {func(c *mediasource.Config) { c.ID = "" }, "id malformed"},
		"an unknown kind":         {func(c *mediasource.Config) { c.Type = "plex" }, "type enum"},
		"no address":              {func(c *mediasource.Config) { c.URL = "" }, "url required"},
		"another protocol":        {func(c *mediasource.Config) { c.URL = "ftp://sonarr" }, "url malformed"},
		"an address with no host": {func(c *mediasource.Config) { c.URL = "http://:8989" }, "url malformed"},
		"a user in the address":   {func(c *mediasource.Config) { c.URL = "http://me:pw@sonarr" }, "url malformed"},
		"a query":                 {func(c *mediasource.Config) { c.URL = "http://sonarr?apikey=x" }, "url malformed"},
		"a fragment":              {func(c *mediasource.Config) { c.PublicURL = "http://sonarr/#x" }, "public_url malformed"},
		"a key with a space":      {func(c *mediasource.Config) { c.APIKey = masked.NewSecret("a key") }, "api_key malformed"},
		"33 mappings":             {func(c *mediasource.Config) { c.PathMappings = many }, "path_mappings range"},
		"a relative path":         {func(c *mediasource.Config) { c.PathMappings = []mediasource.PathMapping{{From: "tv", To: "/m/../tv"}} }, "path_mappings[0].from malformed, path_mappings[0].to malformed"},
		"one folder twice": {func(c *mediasource.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/tv", To: "/a"}, {From: "/tv", To: "/b"}}
		}, "path_mappings[1].from duplicate"},
		"two folders in one": {func(c *mediasource.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/tv", To: "/m"}, {From: "/anime", To: "/m"}}
		}, "path_mappings[1].to duplicate"},
		"a folder in another, on both sides alike": {func(c *mediasource.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/data", To: "/m"}, {From: "/data/tv", To: "/m/tv"}}
		}, ""},
		"a folder in another, the inner one first": {func(c *mediasource.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/data/tv", To: "/m/tv"}, {From: "/data", To: "/m"}}
		}, ""},
		"a folder in another under another name": {func(c *mediasource.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/data", To: "/m"}, {From: "/data/tv", To: "/m/shows"}}
		}, "path_mappings[1].to duplicate"},
		"the same, the inner one first": {func(c *mediasource.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/data/tv", To: "/m/shows"}, {From: "/data", To: "/m"}}
		}, "path_mappings[1].to duplicate"},
		"two folders, one in the other": {func(c *mediasource.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/a", To: "/m"}, {From: "/b", To: "/m/sub"}}
		}, "path_mappings[1].to duplicate"},
		"two folders that begin alike": {func(c *mediasource.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/a", To: "/m"}, {From: "/b", To: "/m2"}}
		}, ""},
		"no tag at all": {func(c *mediasource.Config) { c.ExcludeTags = []string{} }, ""},
		"an empty tag":  {func(c *mediasource.Config) { c.ExcludeTags = []string{" "} }, "exclude_tags[0] malformed"},
		"a long tag":    {func(c *mediasource.Config) { c.ExcludeTags = []string{long} }, "exclude_tags[0] malformed"},
		"one tag twice": {func(c *mediasource.Config) { c.ExcludeTags = []string{"Kids", "kids"} }, "exclude_tags[1] duplicate"},
		"33 tags":       {func(c *mediasource.Config) { c.ExcludeTags = make([]string, 33) }, "exclude_tags range"},
		"more than one": {func(c *mediasource.Config) { c.ID, c.URL = "", "" }, "id malformed, url required"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := aSource()
			c.edit(&cfg)
			if got := said(cfg.Check(kinds)); got != c.want {
				t.Errorf("Check = %q, want %q", got, c.want)
			}
		})
	}
}

func said(errs errcode.FieldErrors) string {
	out := make([]string, len(errs))
	for i, e := range errs {
		out[i] = e.Path + " " + string(e.Code)
	}
	return strings.Join(out, ", ")
}

func TestCompare(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*mediasource.Config)
		want mediasource.Edit
	}{
		"nothing":            {func(*mediasource.Config) {}, mediasource.EditNone},
		"switched off":       {func(c *mediasource.Config) { c.Enabled = false }, mediasource.EditNone},
		"the public address": {func(c *mediasource.Config) { c.PublicURL = "https://tv" }, mediasource.EditLink},
		"the key":            {func(c *mediasource.Config) { c.APIKey = masked.NewSecret("k2") }, mediasource.EditConnection},
		"both addresses":     {func(c *mediasource.Config) { c.URL, c.PublicURL = "http://s:2", "https://tv" }, mediasource.EditConnection},
		"the kind":           {func(c *mediasource.Config) { c.Type = "radarr" }, mediasource.EditContent},
		"a mapping and the key": {func(c *mediasource.Config) {
			c.PathMappings, c.APIKey = []mediasource.PathMapping{{From: "/tv", To: "/m"}}, masked.NewSecret("k2")
		}, mediasource.EditContent},
		"no tag instead of none chosen": {func(c *mediasource.Config) { c.ExcludeTags = []string{} }, mediasource.EditContent},
	} {
		t.Run(name, func(t *testing.T) {
			prev, cur := aSource(), aSource()
			if c.edit(&cur); mediasource.Compare(&prev, &cur) != c.want {
				t.Errorf("Compare = %d, want %d", mediasource.Compare(&prev, &cur), c.want)
			}
		})
	}
}

func TestProbeEntry(t *testing.T) {
	probe := func(t *testing.T, s *script, typ string) error {
		t.Helper()
		return mediasource.ProbeEntry(t.Context(), []mediasource.AdapterKind{scriptKind("script", s)}, mediasource.Deps{}, mediasource.Config{ID: "s", Type: typ})
	}
	t.Run("the source's own refusal, named as a Set's", func(t *testing.T) {
		err := probe(t, &script{probe: func(context.Context) error { return &mediasource.SourceError{Cause: mediasource.Unauthorized} }}, "script")
		se, ok := errors.AsType[*mediasource.SourceError](err)
		if !ok || se.Cause != mediasource.Unauthorized || se.Source != "s" || se.Op != "Probe" {
			t.Errorf("ProbeEntry = %#v, want unauthorized of s in Probe", err)
		}
	})
	t.Run("an unknown kind", func(t *testing.T) {
		if err := probe(t, &script{}, "plex"); err == nil {
			t.Error("probed")
		} else if _, ok := errors.AsType[*mediasource.SourceError](err); ok {
			t.Errorf("ProbeEntry = %v, want a plain error", err)
		}
	})
	t.Run("a client that refuses the key names it nowhere", func(t *testing.T) {
		cfg := aSource()
		cfg.APIKey = masked.NewSecret("MARKER key")
		if err := mediasource.ProbeEntry(t.Context(), []mediasource.AdapterKind{sonarr.Kind}, mediasource.Deps{}, cfg); err == nil || strings.Contains(errtext.Line(err), "MARKER") {
			t.Errorf("ProbeEntry = %v, want a refusal without the key", err)
		}
	})
	t.Run("one that hangs is unreachable at 10s", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			err := probe(t, &script{probe: func(ctx context.Context) error {
				<-ctx.Done()
				return &mediasource.SourceError{Cause: mediasource.Protocol, Err: ctx.Err()}
			}}, "script")
			if causeOf(t, err) != mediasource.Unreachable || time.Since(start) != 10*time.Second {
				t.Errorf("ProbeEntry = %v after %v, want unreachable at 10s", err, time.Since(start))
			}
		})
	})
}

func TestScheduleBounds(t *testing.T) {
	s := mediasource.NewScheduleSection().Default().Schedule(time.UTC, time.Time{})
	if s != (mediasource.Schedule{Change: 30 * time.Second, Whole: 24 * time.Hour}) {
		t.Errorf("the start values are %+v", s)
	}
}
