package statedb

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/mediaserver"
)

// TestUntold: each media server that is on has to look at a video whose subtitles changed,
// under the path it has now, until it is told or one of the two is gone.
func TestUntold(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	const a, b, c = "/tv/a.mkv", "/tv/b.mkv", "/tv/c.mkv"
	l.report("sonarr", series("1", 1), ep("1", 1, a), ep("2", 2, b))
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		for id, on := range map[string]bool{"plex": true, "jellyfin": true, "off": false} {
			if _, err := l.AddMediaServer(ctx, tx, &mediaserver.Config{ID: id, Type: "plex", URL: "http://" + id, APIKey: masked.NewSecret("token"), Enabled: on}); err != nil {
				return err
			}
		}
		return nil
	})
	wait := func(what string, want map[string][]string) {
		t.Helper()
		got, err := l.Untold(ctx)
		if err != nil || !maps.EqualFunc(got, want, slices.Equal) {
			t.Errorf("%s: %v, %v; want %v", what, got, err, want)
		}
	}
	wait("before any write", nil)
	l.must(l.Announce(ctx, l.video(a)))
	l.must(l.Announce(ctx, l.video(a)))
	l.must(l.Announce(ctx, l.video(b)))
	wait("after three writes", map[string][]string{"plex": {a, b}, "jellyfin": {a, b}})
	l.must(l.Told(ctx, "plex", a))
	wait("once plex has looked at one", map[string][]string{"plex": {b}, "jellyfin": {a, b}})
	l.report("sonarr", series("1", 1), ep("1", 1, c), ep("2", 2, b))
	wait("after its source renamed it", map[string][]string{"plex": {b}, "jellyfin": {c, b}})
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		return l.DeleteMediaServer(ctx, tx, "jellyfin", Seen{Tag: l.texts("select tag from media_servers where id = 'jellyfin'")[0]})
	})
	wait("without jellyfin", map[string][]string{"plex": {b}})
}
