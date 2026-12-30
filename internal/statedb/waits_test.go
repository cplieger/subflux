package statedb

import (
	"testing"
	"time"
)

// TestWaitsEndWithTheVideo: a site that had nothing for one video of an episode is
// asked again for another, and not for the same one under a new time.
func TestWaitsEndWithTheVideo(t *testing.T) {
	for name, c := range map[string]struct {
		next VideoStamp
		want int
	}{
		"another video":              {VideoStamp{Size: 9, MtimeNs: 9}, 0},
		"the same with another time": {VideoStamp{Size: stamp.Size, MtimeNs: 9}, 1},
		"one nobody can read":        {VideoStamp{}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			l := writing(t)
			ctx := t.Context()
			id, k := l.video(a), key(t, "tvdb-1", 1)
			l.must(l.PutEmbedded(ctx, id, VideoProbe{Stamp: stamp}))
			l.must(l.PutNoResults(ctx, []NoResult{{Key: k, Provider: "p", Tag: tag("en"), Count: 3, Next: time.Now().Add(time.Hour)}}))
			l.must(l.PutEmbedded(ctx, id, VideoProbe{Stamp: c.next}))
			rows, err := l.NoResults(ctx, k.Root(), 1)
			if err != nil || len(rows) != c.want {
				t.Errorf("%d waits, %v; want %d", len(rows), err, c.want)
			}
		})
	}
}
