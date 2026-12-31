package statedb

import (
	"errors"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/media"
)

// barred are the releases barred for k.
func (l library) barred(k media.Key) (out []string) {
	l.t.Helper()
	rows, err := l.Barred(l.t.Context(), k)
	l.must(err)
	for _, b := range rows {
		if b.Provider != "p" || b.Candidate != [32]byte{1} || b.Target != tag("en") || b.Since.IsZero() {
			l.t.Errorf("a bar is %+v, want the subtitle that was saved", b)
		}
		out = append(out, b.Release)
	}
	return out
}

// TestBar: a subtitle is barred for every episode of its video, once, follows the title to
// another public number, and is taken back for one episode alone.
func TestBar(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	l.recount(policyOf(t, "en"))
	both := []media.Key{key(t, "tvdb-1", 1), key(t, "tvdb-1", 2)}
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, a), ep("3", 3, b))
	l.delivered(a, "a.en.srt", 1, both...)
	l.must(errors.Join(l.Bar(ctx, l.video(a), "a.en.srt"), l.Bar(ctx, l.video(a), "a.en.srt")))
	one := []string{"r"}
	for _, k := range both {
		if got := l.barred(k); !slices.Equal(got, one) {
			t.Errorf("%s has %q barred, want the one release", k, got)
		}
	}
	if got := l.barred(key(t, "tvdb-1", 3)); got != nil {
		t.Errorf("another video has %q barred", got)
	}

	l.exec("insert into subtitles(folder, name, video, language, flags, target, variant, sum, size, modified, choice, timing, saved_at, turn) values('/tv/X', 'mine.en.srt', ?, 'en', 0, 'en', 0, x'', 0, 0, '{}', x'', 0, 1)", a)
	for _, name := range []string{"mine.en.srt", "nowhere.en.srt"} {
		if err := l.Bar(ctx, l.video(a), name); !errors.Is(err, ErrNotFetched) {
			t.Errorf("barring %s = %v, want ErrNotFetched", name, err)
		}
	}

	l.report("sonarr", series("x", 7), ep("1", 1, a), ep("2", 2, a), ep("3", 3, b))
	first, second := key(t, "tvdb-7", 1), key(t, "tvdb-7", 2)
	if !slices.Equal(l.barred(first), one) || !slices.Equal(l.barred(second), one) {
		t.Errorf("under the new number are barred %q and %q, want the release for both", l.barred(first), l.barred(second))
	}
	rows, err := l.Barred(ctx, first)
	work, werr := l.NextWork(ctx, 100)
	l.must(errors.Join(err, werr, l.AckWork(ctx, work)))
	if err := l.Unbar(ctx, second, rows[0].ID); !errors.Is(err, ErrNotBarred) {
		t.Errorf("the bar of another episode taken back = %v, want ErrNotBarred", err)
	}
	again := l.delivery(a, "b.en.srt", 1, first)
	if err := l.BeginDeliver(ctx, a, again); !errors.Is(err, ErrBarred) {
		t.Errorf("a search that had begun saves it again: %v, want ErrBarred", err)
	}
	again.Attempts[0].Provenance.Manual, again.Record.Provenance.Manual = true, true
	l.must(errors.Join(l.BeginDeliver(ctx, a, again), l.EndDeliver(ctx, l.video(a), "b.en.srt", false)))
	l.must(l.Unbar(ctx, first, rows[0].ID))
	if l.barred(first) != nil || !slices.Equal(l.barred(second), one) {
		t.Errorf("after one was taken back are barred %q and %q", l.barred(first), l.barred(second))
	}
	if work, err := l.NextWork(ctx, 100); err != nil || len(work) != 1 || work[0].Inst != l.video(a) || work[0].Cause != Item {
		t.Errorf("to be searched are %+v, %v; want the video of the episode", work, err)
	}
}
