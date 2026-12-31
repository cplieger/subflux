package mediaserver_test

import (
	"strings"
	"testing"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediaserver/jellyfin"
	"github.com/cplieger/subflux/internal/mediaserver/plex"
	"github.com/cplieger/subflux/internal/mediasource"
)

func TestConfigCheck(t *testing.T) {
	kinds := []mediaserver.AdapterKind{plex.Kind, jellyfin.Kind}
	for name, c := range map[string]struct {
		edit func(*mediaserver.Config)
		want string // path and code of each refusal
	}{
		"a whole one":         {func(*mediaserver.Config) {}, ""},
		"no key yet":          {func(c *mediaserver.Config) { c.APIKey = masked.Secret{} }, ""},
		"another kind":        {func(c *mediaserver.Config) { c.ID, c.Type = "Living Room", "emby" }, "id malformed, type enum"},
		"no address":          {func(c *mediaserver.Config) { c.URL = "" }, "url required"},
		"a query":             {func(c *mediaserver.Config) { c.URL = "http://plex/?t=1" }, "url malformed"},
		"a query, no key yet": {func(c *mediaserver.Config) { c.URL, c.APIKey = "http://plex/?t=1", masked.Secret{} }, "url malformed"},
		"a password in it":    {func(c *mediaserver.Config) { c.URL = "http://ada:secret@plex" }, "url malformed"},
		"no address of any":   {func(c *mediaserver.Config) { c.URL = "plex" }, "url malformed"},
		"too long":            {func(c *mediaserver.Config) { c.URL = "http://plex/" + strings.Repeat("a", 2048) }, "url malformed"},
		"what a browser shows on Jellyfin's page": {func(c *mediaserver.Config) { c.URL = "http://jellyfin:8096/web/#/home" }, ""},
		"what a browser shows on Plex's page": {func(c *mediaserver.Config) {
			c.Type, c.URL = "plex", "http://plex:32400/web/index.html#!/server/0123/details?key=%2Flibrary%2Fmetadata%2F1"
		}, ""},
		"a key with a space": {func(c *mediaserver.Config) { c.APIKey = masked.NewSecret("a key") }, "api_key malformed"},
		"two folders in one": {func(c *mediaserver.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/a", To: "/m"}, {From: "/b", To: "/m"}}
		}, "path_mappings[1].to duplicate"},
		// A refresh maps a local path back, so that has to be one path too.
		"one folder of the server for two": {func(c *mediaserver.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/srv", To: "/m"}, {From: "/srv/tv", To: "/n"}}
		}, "path_mappings[1].from duplicate"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := mediaserver.Config{ID: "living-room", Type: "jellyfin", URL: "http://jellyfin:8096", APIKey: masked.NewSecret("k"), Enabled: true}
			c.edit(&cfg)
			var got []string
			for _, e := range cfg.Check(kinds) {
				got = append(got, e.Path+" "+string(e.Code))
			}
			if s := strings.Join(got, ", "); s != c.want {
				t.Errorf("Check = %q, want %q", s, c.want)
			}
		})
	}
}
