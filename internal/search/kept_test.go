package search_test

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
)

// TestSeasonArchiveFetchedOnce: the archive of a season is fetched once for
// all its episodes, each getting its own file, and again an hour later.
func TestSeasonArchiveFetchedOnce(t *testing.T) {
	t.Parallel()
	const rel = "Show.S01.720p.HDTV.x264-A"
	pack := numberedPack("Show.", 1, 3, ".720p.HDTV.x264-A.srt")
	season := func(t *testing.T, r *rig) (*scripted, []statedb.InstanceID) {
		p := r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
		return p, r.seed(show, nil, episode(1), episode(2), episode(3))
	}
	run := func(t *testing.T, e *search.Engine, inst statedb.InstanceID) {
		if err := search.RunFor(t.Context(), e, statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
			t.Errorf("run of %d: %v", inst, err)
		}
	}
	t.Run("one episode after another", func(t *testing.T) {
		inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
			p, insts := season(t, r)
			rec := r.script(alignedAs(t, timing.Verified), alignedAs(t, timing.Verified), alignedAs(t, timing.Verified))
			e := r.engine()
			for i, inst := range insts {
				if i == 2 {
					time.Sleep(time.Hour)
				}
				time.Sleep(time.Minute)
				run(t, e, inst)
			}
			if got := alignedMembers(rec, pack); !slices.Equal(got, pack) {
				t.Errorf("aligned %q, want each episode's own file", got)
			}
			if got := p.fetches(); len(got) != 2 {
				t.Errorf("%d fetches, want one for the first two episodes and one an hour later", len(got))
			}
		})
	})
	t.Run("two episodes at once", func(t *testing.T) {
		inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
			p, insts := season(t, r)
			p.onFetch = func(context.Context) error { time.Sleep(20 * time.Second); return nil }
			r.script(alignedAs(t, timing.Verified), alignedAs(t, timing.Verified))
			e := r.engine()
			time.Sleep(time.Minute)
			var wg sync.WaitGroup
			for _, inst := range insts[:2] {
				wg.Go(func() { run(t, e, inst) })
			}
			wg.Wait()
			if got := p.fetches(); len(got) != 1 {
				t.Errorf("%d fetches, want 1", len(got))
			}
			if subs := r.subtitles(insts[0]); len(subs) != 2 {
				t.Errorf("the season's folder holds %q, want a subtitle for each", subs)
			}
		})
	})
}

// TestBrokenArchiveNotKept: an answer that is no readable archive of several
// files is asked for again for the next episode, not kept for it.
func TestBrokenArchiveNotKept(t *testing.T) {
	t.Parallel()
	const rel = "Show.S01.720p.HDTV.x264-A"
	pack := numberedPack("Show.", 1, 2, ".720p.HDTV.x264-A.srt")
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		whole := zipOf(t, pack...)
		p := r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, whole[:len(whole)/2])
		insts := r.seed(show, nil, episode(1), episode(2))
		rec := r.script(alignedAs(t, timing.Verified))
		e := r.engine()
		for i, inst := range insts {
			if i == 1 {
				p.serve(rel, nil, whole)
			}
			time.Sleep(time.Minute)
			if err := search.RunFor(t.Context(), e, statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
				t.Errorf("run of %d: %v", inst, err)
			}
		}
		if got := alignedMembers(rec, pack); !slices.Equal(got, pack[1:]) {
			t.Errorf("aligned %q, want %q from the second answer", got, pack[1:])
		}
	})
}

// TestKeptArchiveWithBrokenMember: a kept archive listing a file it cannot give
// is fetched anew for the episode wanting that file, whose attempt is the new
// answer's.
func TestKeptArchiveWithBrokenMember(t *testing.T) {
	t.Parallel()
	const rel = "Show.S01.720p.HDTV.x264-A"
	pack := numberedPack("Show.", 1, 3, ".720p.HDTV.x264-A.srt")
	whole := zipOf(t, pack...)
	broken := slices.Clone(whole)
	head := bytes.LastIndex(broken, []byte("PK\x03\x04")) // the last member's header, 30 bytes before its name
	for i := head + 30 + len(pack[2]); i < head+30+len(pack[2])+8; i++ {
		broken[i] ^= 0xff
	}
	for _, c := range []struct {
		name    string
		second  []byte
		want    []string
		refusal string
	}{
		{"the site has mended it", whole, []string{pack[0], pack[2]}, ""},
		{"the site has not", broken, pack[:1], search.RefusalFormatUnsupported},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				p := r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, broken)
				insts := r.seed(show, nil, episode(1), episode(2), episode(3))
				rec := r.script(alignedAs(t, timing.Verified), alignedAs(t, timing.Verified))
				e := r.engine()
				for _, i := range []int{0, 2} {
					time.Sleep(time.Minute)
					if err := search.RunFor(t.Context(), e, statedb.Work{Inst: insts[i], Gen: 1, Cause: statedb.Scan}); err != nil {
						t.Errorf("run of %d: %v", insts[i], err)
					}
					p.serve(rel, nil, c.second)
				}
				if got := alignedMembers(rec, pack); !slices.Equal(got, c.want) {
					t.Errorf("aligned %q, want %q", got, c.want)
				}
				if got := p.fetches(); len(got) != 2 {
					t.Errorf("%d fetches, want 2", len(got))
				}
				if row := rowOf(t, r.history(keyOf(t, show, episode(3))), "p", rel); row.Refusal != c.refusal || row.Attempt != 1 {
					t.Errorf("row %+v, want attempt 1 with refusal %q", row, c.refusal)
				}
			})
		})
	}
}

// TestKeptPayloadsBounded: past the bound the oldest payload goes first.
func TestKeptPayloadsBounded(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		big := append(make([]byte, search.KeptBytes/2), zipOf(t, "Show.S01E01.srt", "Show.S01E02.srt")...)
		for i := range 3 {
			p.serve(fmt.Sprintf("Show.S01E01.%d", i), nil, big)
		}
		e := r.engine()
		for _, i := range []int{0, 1, 2, 2, 1, 0} {
			time.Sleep(time.Minute)
			search.FetchFor(t.Context(), e, fmt.Sprintf("Show.S01E01.%d", i))
		}
		if got, want := p.fetches(), []string{"Show.S01E01.0", "Show.S01E01.1", "Show.S01E01.2", "Show.S01E01.1", "Show.S01E01.0"}; !slices.Equal(got, want) {
			t.Errorf("fetched %q, want %q", got, want)
		}
	})
}

// TestKeptArchiveRenewedInVain: a refetch that gives no archive to keep is
// not tried again by the next episode.
func TestKeptArchiveRenewedInVain(t *testing.T) {
	t.Parallel()
	const rel = "Show.S01.720p.HDTV.x264-A"
	pack := numberedPack("Show.", 1, 3, ".720p.HDTV.x264-A.srt")
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, torn(t, pack, pack[1:]...))
		insts := r.seed(show, nil, episode(1), episode(2), episode(3))
		r.script(alignedAs(t, timing.Verified))
		e := r.engine()
		for _, inst := range insts {
			time.Sleep(time.Minute)
			if err := search.RunFor(t.Context(), e, statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
				t.Errorf("run of %d: %v", inst, err)
			}
			p.serve(rel, nil, []byte("PK\x03\x04 cut"))
		}
		if got := p.fetches(); len(got) != 2 {
			t.Errorf("%d fetches, want the first and one in its place", len(got))
		}
	})
}

// TestUnreadArchiveKept: a season's archive whose list could not be read just
// now is not fetched again for the next episode.
func TestUnreadArchiveKept(t *testing.T) {
	t.Parallel()
	const rel = "Show.S01.720p.HDTV.x264-A"
	pack := numberedPack("Show.", 1, 2, ".720p.HDTV.x264-A.srt")
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
		insts := r.seed(show, nil, episode(1), episode(2))
		rec := r.script(alignedAs(t, timing.Verified))
		e := r.engine()
		readerFails(e, 1)
		for _, inst := range insts {
			time.Sleep(time.Minute)
			if err := search.RunFor(t.Context(), e, statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
				t.Errorf("run of %d: %v", inst, err)
			}
		}
		if got := len(p.fetches()); got != 1 {
			t.Errorf("%d fetches, want one for both", got)
		}
		if got := alignedMembers(rec, pack); !slices.Equal(got, pack[1:]) {
			t.Errorf("aligned %q, want the second episode's", got)
		}
	})
}

// TestKeptArchiveNotRenewedUnread: a refetched archive its reader gave no
// answer for leaves the kept one to be renewed by the next episode.
func TestKeptArchiveNotRenewedUnread(t *testing.T) {
	t.Parallel()
	const rel = "Show.S01.720p.HDTV.x264-A"
	pack := numberedPack("Show.", 1, 3, ".720p.HDTV.x264-A.srt")
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, torn(t, pack, pack[1:]...))
		insts := r.seed(show, nil, episode(1), episode(2), episode(3))
		rec := r.script(alignedAs(t, timing.Verified), alignedAs(t, timing.Verified))
		e := r.engine()
		p.onFetch = func(context.Context) error {
			if len(p.fetches()) == 2 {
				readerFails(e, 1)
			}
			return nil
		}
		for _, inst := range insts {
			time.Sleep(time.Minute)
			if err := search.RunFor(t.Context(), e, statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
				t.Errorf("run of %d: %v", inst, err)
			}
			p.serve(rel, nil, zipOf(t, pack...))
		}
		if got := len(p.fetches()); got != 3 {
			t.Errorf("%d fetches, want one more for the third episode", got)
		}
		if got := alignedMembers(rec, pack); !slices.Equal(got, []string{pack[0], pack[2]}) {
			t.Errorf("aligned %q, want the first and the third", got)
		}
	})
}

// TestKeptArchiveRenewedOnce: episodes that meet unreadable files of one kept
// archive fetch it anew once between them, and never again when the new one
// is no better.
func TestKeptArchiveRenewedOnce(t *testing.T) {
	t.Parallel()
	const rel = "Show.S01.720p.HDTV.x264-A"
	pack := numberedPack("Show.", 1, 4, ".720p.HDTV.x264-A.srt")
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, torn(t, pack, pack[1:]...))
		p.onFetch = func(context.Context) error { time.Sleep(20 * time.Second); return nil }
		insts := r.seed(show, nil, episode(1), episode(2), episode(3), episode(4))
		r.script(alignedAs(t, timing.Verified))
		e := r.engine()
		run := func(i int) {
			if err := search.RunFor(t.Context(), e, statedb.Work{Inst: insts[i], Gen: 1, Cause: statedb.Scan}); err != nil {
				t.Errorf("run of %d: %v", insts[i], err)
			}
		}
		time.Sleep(time.Minute)
		run(0)
		time.Sleep(time.Minute)
		var wg sync.WaitGroup
		wg.Go(func() { run(1) })
		wg.Go(func() { run(2) })
		wg.Wait()
		time.Sleep(time.Minute)
		run(3)
		if got := p.fetches(); len(got) != 2 {
			t.Errorf("%d fetches, want the first and one in its place", len(got))
		}
	})
}
