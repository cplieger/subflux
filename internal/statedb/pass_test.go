package statedb

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

func storedWorkOf(t *testing.T, s *Store, k media.Key) (workRow, bool) {
	t.Helper()
	rec, found := getRow(t, s, s.t.items, k)
	if !found {
		t.Fatalf("no record for %s", k)
	}
	return storedWork(t, s, InstanceID(rec.Inst))
}

func TestFinishPassKeepRetiresNothingUnderKept(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	rp, rq, rr := series("p", 100), series("q", 200), series("r", 300)
	all := []report{
		{rp, []mediasource.Item{episode("p1", 1, 1, "/tv/P/e1.mkv")}},
		{rq, []mediasource.Item{episode("q1", 1, 1, "/tv/Q/e1.mkv")}},
		{rr, []mediasource.Item{episode("r1", 1, 1, "/tv/R/e1.mkv")}},
	}
	passOver(t, s, "sonarr", all...)
	kp, kq, kr := epKey(t, 100, 1, 1), epKey(t, 200, 1, 1), epKey(t, 300, 1, 1)
	recP, _, _ := holderOf(t, s, kp)
	if err := s.AckWork(t.Context(), nextWork(t, s, 10)); err != nil {
		t.Fatal(err)
	}

	p := wholePass(t, s, "sonarr")
	observe(t, s, "sonarr", p, rq, all[1].items...)
	if _, err := s.FinishPass(t.Context(), "sonarr", p, true, PassEnd{Keep: []mediasource.NativeRef{rp.Native}}); err != nil {
		t.Fatalf("FinishPass(keep p): %v", err)
	}
	if _, _, found := holderOf(t, s, kr); found {
		t.Error("the unlisted root r kept its item")
	}
	if _, found := getRow(t, s, s.t.roots, rootRef{Source: "sonarr", Root: rr.Native}); found {
		t.Error("the unlisted root r kept its root record")
	}
	if got, _, found := holderOf(t, s, kp); !found || got != recP {
		t.Errorf("the kept root's record %+v found %v, want unchanged %+v", got, found, recP)
	}
	if _, found := getRow(t, s, s.t.roots, rootRef{Source: "sonarr", Root: rp.Native}); !found {
		t.Error("the kept root lost its root record")
	}
	if _, found := sightingOf(t, s, "sonarr", rp, "p1"); !found {
		t.Error("the kept root lost its sighting")
	}
	if _, found := getRow(t, s, s.t.instances, InstanceID(recP.Inst)); !found {
		t.Error("the kept root lost its instance")
	}
	if w, found := storedWorkOf(t, s, kq); !found || w.Cause != uint8(Scan) {
		t.Errorf("q's instance work %+v found %v, want Scan", w, found)
	}
	if _, found := storedWorkOf(t, s, kp); found {
		t.Error("the kept root's instance was queued for Scan")
	}
}

func TestFinishPassKeepBound(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	r := series("1", 100)
	passOver(t, s, "sonarr", report{r, []mediasource.Item{episode("1", 1, 1, "/tv/S/e1.mkv")}})
	k := epKey(t, 100, 1, 1)
	many := make([]mediasource.NativeRef, maxKeep+1)
	for i := range many {
		many[i] = mediasource.NativeRef{ID: mediasource.NativeID(strconv.Itoa(i + 1)), Kind: media.Episode}
	}

	whole := wholePass(t, s, "sonarr")
	cases := []struct {
		name     string
		complete bool
		keep     []mediasource.NativeRef
	}{
		{"33 refs", true, many},
		{"incomplete pass", false, []mediasource.NativeRef{r.Native}},
		{"incomplete pass, empty keep", false, []mediasource.NativeRef{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			head := headRev(t, s)
			if _, err := s.FinishPass(t.Context(), "sonarr", whole, tc.complete, PassEnd{Keep: tc.keep}); err == nil || errors.Is(err, ErrPassUnknown) {
				t.Fatalf("FinishPass: %v, want a plain refusal", err)
			}
			if got := headRev(t, s); got != head {
				t.Errorf("the refusal moved the head from %d to %d", head, got)
			}
			if _, found := getRow(t, s, s.t.passes, "sonarr"); !found {
				t.Error("the refusal closed the pass")
			}
		})
	}
	t.Run("change batch", func(t *testing.T) {
		p := batchPass(t, s, "sonarr", r)
		if _, err := s.FinishPass(t.Context(), "sonarr", p, true, PassEnd{Keep: []mediasource.NativeRef{r.Native}}); err == nil || errors.Is(err, ErrPassUnknown) {
			t.Fatalf("FinishPass of a batch with keep: %v, want a plain refusal", err)
		}
		if _, found := getRow(t, s, s.t.passes, "sonarr"); !found {
			t.Error("the refusal closed the pass")
		}
		if _, err := s.FinishPass(t.Context(), "sonarr", p, true, PassEnd{}); err != nil {
			t.Fatalf("FinishPass after the refusal: %v", err)
		}
	})
	if _, _, found := holderOf(t, s, k); found {
		t.Error("the batch observing nothing kept the item it scoped")
	}
}

func TestEmptyBatchRetiresNothing(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/subflux.bolt"
	s, _ := libraryStore(t, path, "sonarr")
	r := series("1", 100)
	passOver(t, s, "sonarr", report{r, []mediasource.Item{episode("1", 1, 1, "/tv/S/e1.mkv")}})
	p, err := s.BeginPass(t.Context(), "sonarr", PassScope{Roots: []mediasource.NativeRef{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ = libraryStore(t, path, "sonarr")
	finish(t, s, "sonarr", p)
	if _, _, found := holderOf(t, s, epKey(t, 100, 1, 1)); !found {
		t.Error("an empty change batch retired the source's item, as a whole pass would")
	}
}

func TestEnqueueSkipsRetiredInstance(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	r := series("1", 100)
	passOver(t, s, "sonarr", report{r, []mediasource.Item{episode("1", 1, 1, "/tv/S/e1.mkv")}})
	rec, _, _ := holderOf(t, s, epKey(t, 100, 1, 1))
	if err := s.AckWork(t.Context(), nextWork(t, s, 10)); err != nil {
		t.Fatal(err)
	}
	passOver(t, s, "sonarr", report{r, nil})
	drainWorkReady(s)
	enqueueWork(t, s, Item, InstanceID(rec.Inst))
	if _, found := storedWork(t, s, InstanceID(rec.Inst)); found {
		t.Error("work was queued for the retired instance")
	}
	if drainWorkReady(s) {
		t.Error("skipping the retired instance signalled WorkReady")
	}
}

func TestChangeBatchQueuesNewVideoAhead(t *testing.T) {
	t.Parallel()
	s, clock := newLibrary(t, "sonarr")
	r, other := series("1", 100), series("2", 200)
	e1 := episode("1", 1, 1, "/tv/S/e1.mkv")
	passOver(t, s, "sonarr", report{r, []mediasource.Item{e1}}, report{other, []mediasource.Item{episode("9", 1, 1, "/tv/T/e1.mkv")}})
	if err := s.AckWork(t.Context(), nextWork(t, s, 10)); err != nil {
		t.Fatal(err)
	}
	drainWorkReady(s)
	p := batchPass(t, s, "sonarr", r)
	observe(t, s, "sonarr", p, r, e1, episode("2", 1, 2, "/tv/S/e2.mkv"), episode("3", 1, 3, ""))
	if !drainWorkReady(s) {
		t.Error("the batch's work did not signal WorkReady")
	}
	cause := func(ep int, want WorkCause) {
		t.Helper()
		if w, found := storedWorkOf(t, s, epKey(t, 100, 1, ep)); !found || w.Cause != uint8(want) {
			t.Errorf("episode %d: work %+v found %v, want cause %d", ep, w, found, want)
		}
	}
	cause(1, Scan)
	cause(2, Import)
	if _, found := storedWorkOf(t, s, epKey(t, 200, 1, 1)); found {
		t.Error("an instance outside the batch was queued")
	}
	finish(t, s, "sonarr", p)
	if ws := nextWork(t, s, 10); len(ws) != 2 {
		t.Errorf("after the batch %d rows queued, want the show's two videos", len(ws))
	}

	q := wholePass(t, s, "sonarr")
	if err := s.AckWork(t.Context(), nextWork(t, s, 10)); err != nil {
		t.Fatal(err)
	}
	observe(t, s, "sonarr", q, r, e1)
	if w, found := storedWorkOf(t, s, epKey(t, 100, 1, 1)); found {
		t.Errorf("a whole pass's observation queued %+v", w)
	}

	e2 := episode("2", 1, 2, "/tv/S/e2.mkv")
	for _, at := range []struct {
		after time.Duration
		want  WorkCause
	}{{29 * 24 * time.Hour, Import}, {2 * 24 * time.Hour, Scan}} {
		clock.advance(at.after)
		passOver(t, s, "sonarr", report{r, []mediasource.Item{e1, e2}})
		cause(1, Scan)
		cause(2, at.want)
	}
}

func TestPassNotNewQueuesOld(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	r := series("1", 100)
	p, err := s.BeginPass(t.Context(), "sonarr", PassScope{Roots: []mediasource.NativeRef{r.Native}})
	if err != nil {
		t.Fatal(err)
	}
	observe(t, s, "sonarr", p, r, episode("1", 1, 1, "/tv/S/e1.mkv"))
	finish(t, s, "sonarr", p)
	if ws := nextWork(t, s, 10); len(ws) != 1 || ws[0].Cause != Scan {
		t.Errorf("queued %+v, want one Scan row", ws)
	}
}

func TestWholeSourcePassEnqueuesScan(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr", "radarr")
	r := series("1", 100)
	movie := mediasource.Root{Native: mediasource.NativeRef{ID: "7", Kind: media.Movie}, External: media.ExternalIDs{TMDB: 603}, Scheme: media.TMDB}
	passOver(t, s, "radarr", report{movie, []mediasource.Item{{Native: "m", VideoPath: "/movies/m.mkv"}}})
	passOver(t, s, "sonarr", report{r, []mediasource.Item{episode("1", 1, 1, "/tv/S/e1.mkv"), episode("2", 1, 2, "/tv/S/e2.mkv")}})
	if err := s.AckWork(t.Context(), nextWork(t, s, 10)); err != nil {
		t.Fatal(err)
	}
	b := batchPass(t, s, "sonarr", r)
	observe(t, s, "sonarr", b, r, episode("1", 1, 1, "/tv/S/e1.mkv"), episode("2", 1, 2, "/tv/S/e2.mkv"))
	if err := s.AckWork(t.Context(), nextWork(t, s, 10)); err != nil {
		t.Fatal(err)
	}
	finish(t, s, "sonarr", b)
	if ws := nextWork(t, s, 10); len(ws) != 0 {
		t.Errorf("finishing a batch queued %d rows", len(ws))
	}

	passOver(t, s, "sonarr", report{r, []mediasource.Item{episode("1", 1, 1, "/tv/S/e1.mkv"), episode("2", 1, 2, "/tv/S/e2.mkv")}})
	ws := nextWork(t, s, 10)
	var want []InstanceID
	for _, ep := range []int{1, 2} {
		rec, _, _ := holderOf(t, s, epKey(t, 100, 1, ep))
		want = append(want, InstanceID(rec.Inst))
	}
	got := insts(ws)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("queued %v, want sonarr's instances %v", got, want)
	}
	for _, w := range ws {
		if w.Cause != Scan {
			t.Errorf("instance %d queued for %d, want Scan", w.Inst, w.Cause)
		}
	}
}

func cursorAt(t *testing.T, at string) mediasource.Cursor {
	t.Helper()
	var c mediasource.Cursor
	if err := c.UnmarshalBinary([]byte(at)); err != nil {
		t.Fatal(err)
	}
	return c
}

// storedAt is the stored cursor's bytes, instance and kinds; "" when none.
func storedAt(t *testing.T, s *Store, src media.SourceID) (string, string, []media.Kind) {
	t.Helper()
	c, found, err := s.SourceCursor(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		return "", "", nil
	}
	return string(must(c.Cursor.MarshalBinary())), c.Instance, c.Kinds
}

var episodes = []media.Kind{media.Episode}

func TestFinishPassStoresCursor(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	if _, found, err := s.SourceCursor(t.Context(), "sonarr"); found || err != nil {
		t.Fatalf("SourceCursor before any pass: %v, %v", found, err)
	}
	p := wholePass(t, s, "sonarr")
	end := PassEnd{Cursor: ReplaceCursor(cursorAt(t, "at-42"), "inst-a", episodes)}
	if _, err := s.FinishPass(t.Context(), "sonarr", p, true, end); err != nil {
		t.Fatal(err)
	}
	if at, inst, kinds := storedAt(t, s, "sonarr"); at != "at-42" || inst != "inst-a" || !slices.Equal(kinds, episodes) {
		t.Errorf("SourceCursor: %q of %q over %v; want at-42 of inst-a over [episode]", at, inst, kinds)
	}
	if _, err := s.FinishPass(t.Context(), "sonarr", p, true, end); !errors.Is(err, ErrPassUnknown) {
		t.Errorf("a second FinishPass of the pass: %v, want ErrPassUnknown", err)
	}
}

func TestWalkWithoutChangesKeepsCursor(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	p := wholePass(t, s, "sonarr")
	if _, err := s.FinishPass(t.Context(), "sonarr", p, true, PassEnd{Cursor: ReplaceCursor(cursorAt(t, "at-42"), "", episodes)}); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []PassScope{{}, {Kinds: []media.Kind{media.Movie}}, {Roots: []mediasource.NativeRef{}}} {
		p, err := s.BeginPass(t.Context(), "sonarr", scope)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.FinishPass(t.Context(), "sonarr", p, true, PassEnd{Cursor: KeepCursor()}); err != nil {
			t.Fatal(err)
		}
		if at, _, _ := storedAt(t, s, "sonarr"); at != "at-42" {
			t.Errorf("after a %+v pass keeping the cursor it is %q, want at-42", scope, at)
		}
	}
}

func TestInvalidateCursorMakesNoCursor(t *testing.T) {
	t.Parallel()
	for _, complete := range []bool{true, false} {
		s, _ := newLibrary(t, "sonarr")
		p := wholePass(t, s, "sonarr")
		if _, err := s.FinishPass(t.Context(), "sonarr", p, true, PassEnd{Cursor: ReplaceCursor(cursorAt(t, "at-42"), "inst-a", episodes)}); err != nil {
			t.Fatal(err)
		}
		p = wholePass(t, s, "sonarr")
		if _, err := s.FinishPass(t.Context(), "sonarr", p, complete, PassEnd{Cursor: InvalidateCursor()}); err != nil {
			t.Fatal(err)
		}
		if _, found, err := s.SourceCursor(t.Context(), "sonarr"); found || err != nil {
			t.Errorf("complete %v: an invalidated cursor reads back found %v, %v", complete, found, err)
		}
	}
}

// TestUnfinishedKindRetiresNoneAcrossRestart: a mixed-kind walk whose film
// pages failed after the first, with 33 films unseen, then a restart.
func TestUnfinishedKindRetiresNoneAcrossRestart(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/subflux.bolt"
	s, _ := libraryStore(t, path, "mixed")
	tv := []report{
		{series("p", 100), []mediasource.Item{episode("p1", 1, 1, "/tv/P/e1.mkv")}},
		{series("q", 200), []mediasource.Item{episode("q1", 1, 1, "/tv/Q/e1.mkv")}},
	}
	all := slices.Clone(tv)
	for i := range 33 {
		id := strconv.Itoa(i + 1)
		all = append(all, report{movie(id, uint64(600+i)), []mediasource.Item{film("m"+id, "/movies/"+id+".mkv")}})
	}
	p := wholePass(t, s, "mixed")
	for _, r := range all {
		observe(t, s, "mixed", p, r.root, r.items...)
	}
	both := []media.Kind{media.Episode, media.Movie}
	if _, err := s.FinishPass(t.Context(), "mixed", p, true, PassEnd{Cursor: ReplaceCursor(cursorAt(t, "at-7"), "", both)}); err != nil {
		t.Fatal(err)
	}
	if err := s.AckWork(t.Context(), nextWork(t, s, 100)); err != nil {
		t.Fatal(err)
	}

	p = wholePass(t, s, "mixed")
	observe(t, s, "mixed", p, tv[0].root, tv[0].items...)
	if _, err := s.FinishPass(t.Context(), "mixed", p, true, PassEnd{Unfinished: []media.Kind{media.Movie}}); err != nil {
		t.Fatalf("FinishPass(unfinished movie): %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ = libraryStore(t, path, "mixed")

	if n := countRows(t, s, s.t.roots, append(appendText(nil, "mixed"), byte(media.Movie))); n != 33 {
		t.Errorf("%d film roots after the failed film page and a restart, want 33", n)
	}
	if _, _, found := holderOf(t, s, movieKey(t, 600)); !found {
		t.Error("an unseen film of the unfinished kind lost its item")
	}
	if _, _, found := holderOf(t, s, epKey(t, 200, 1, 1)); found {
		t.Error("the unseen series of the finished kind kept its item")
	}
	if at, _, kinds := storedAt(t, s, "mixed"); at != "at-7" || !slices.Equal(kinds, both) {
		t.Errorf("the cursor is %q over %v, want at-7 over both kinds unchanged", at, kinds)
	}
	if _, found := storedWorkOf(t, s, movieKey(t, 600)); found {
		t.Error("a film of the unfinished kind was queued for Scan")
	}
	if w, found := storedWorkOf(t, s, epKey(t, 100, 1, 1)); !found || w.Cause != uint8(Scan) {
		t.Errorf("the seen series' work %+v found %v, want Scan", w, found)
	}
}

func TestKindScopedWalk(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "mixed")
	tv, mv := series("p", 100), movie("42", 603)
	passOver(t, s, "mixed", report{tv, []mediasource.Item{episode("p1", 1, 1, "/tv/P/e1.mkv")}}, report{mv, []mediasource.Item{film("m", "/movies/m.mkv")}})
	if err := s.AckWork(t.Context(), nextWork(t, s, 10)); err != nil {
		t.Fatal(err)
	}
	films := []media.Kind{media.Movie}
	p, err := s.BeginPass(t.Context(), "mixed", PassScope{Kinds: films})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishPass(t.Context(), "mixed", p, true, PassEnd{Cursor: ReplaceCursor(cursorAt(t, "at-1"), "", episodes)}); err == nil || errors.Is(err, ErrPassUnknown) {
		t.Fatalf("a film-only walk replacing the TV cursor: %v, want a plain refusal", err)
	}
	if _, found := getRow(t, s, s.t.passes, "mixed"); !found {
		t.Fatal("the refusal closed the pass")
	}
	if _, err := s.FinishPass(t.Context(), "mixed", p, true, PassEnd{Cursor: ReplaceCursor(cursorAt(t, "at-1"), "", films)}); err != nil {
		t.Fatalf("a film-only walk replacing a film cursor: %v", err)
	}
	if _, _, found := holderOf(t, s, epKey(t, 100, 1, 1)); !found {
		t.Error("a film-only walk retired the series")
	}
	if _, _, found := holderOf(t, s, movieKey(t, 603)); found {
		t.Error("a film-only walk observing nothing kept the film")
	}
	if ws := nextWork(t, s, 10); len(ws) != 0 {
		t.Errorf("a film-only walk observing nothing queued %d rows for the series", len(ws))
	}
}

func TestPassKindRefusals(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	r := series("1", 100)
	passOver(t, s, "sonarr", report{r, []mediasource.Item{episode("1", 1, 1, "/tv/S/e1.mkv")}})
	for _, scope := range []PassScope{
		{Roots: []mediasource.NativeRef{r.Native}, Kinds: episodes},
		{Kinds: []media.Kind{0}},
	} {
		if _, err := s.BeginPass(t.Context(), "sonarr", scope); err == nil {
			t.Errorf("BeginPass(%+v) succeeded", scope)
		}
	}
	replace := ReplaceCursor(cursorAt(t, "at-1"), "", episodes)
	movies := []media.Kind{media.Movie}
	cases := []struct {
		end      PassEnd
		name     string
		scope    PassScope
		complete bool
	}{
		{name: "replace on an incomplete pass", end: PassEnd{Cursor: replace}},
		{name: "replace with an unfinished kind", complete: true, end: PassEnd{Cursor: replace, Unfinished: movies}},
		{name: "replace of no kind", complete: true, end: PassEnd{Cursor: ReplaceCursor(cursorAt(t, "at-1"), "", nil)}},
		{name: "replace of an unknown kind", complete: true, end: PassEnd{Cursor: ReplaceCursor(cursorAt(t, "at-1"), "", []media.Kind{9})}},
		{name: "unfinished on an incomplete pass", end: PassEnd{Unfinished: movies}},
		{name: "unfinished on a batch", complete: true, scope: PassScope{Roots: []mediasource.NativeRef{r.Native}}, end: PassEnd{Unfinished: movies}},
		{name: "unfinished outside the kinds", complete: true, scope: PassScope{Kinds: episodes}, end: PassEnd{Unfinished: movies}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := s.BeginPass(t.Context(), "sonarr", tc.scope)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.FinishPass(t.Context(), "sonarr", p, tc.complete, tc.end); err == nil || errors.Is(err, ErrPassUnknown) {
				t.Fatalf("FinishPass: %v, want a plain refusal", err)
			}
			if _, found := getRow(t, s, s.t.passes, "sonarr"); !found {
				t.Error("the refusal closed the pass")
			}
			if _, _, found := holderOf(t, s, epKey(t, 100, 1, 1)); !found {
				t.Error("the refusal retired the item")
			}
		})
	}
}

// Unseen names the roots of the asked kinds the open pass has not stamped,
// and only for the open pass.
func TestUnseen(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "mixed")
	tv, m1, m2 := series("p", 100), movie("41", 602), movie("42", 603)
	passOver(t, s, "mixed", report{tv, nil}, report{m1, []mediasource.Item{film("a", "/movies/a.mkv")}}, report{m2, []mediasource.Item{film("b", "/movies/b.mkv")}})
	p := wholePass(t, s, "mixed")
	observe(t, s, "mixed", p, m1, film("a", "/movies/a.mkv"))
	got, err := s.Unseen(t.Context(), "mixed", p, []media.Kind{media.Movie})
	if err != nil || !slices.Equal(got, []mediasource.NativeRef{m2.Native}) {
		t.Errorf("Unseen(films) = %v, %v, want movie 42", got, err)
	}
	got, err = s.Unseen(t.Context(), "mixed", p, allKinds)
	if err != nil || !slices.Equal(got, []mediasource.NativeRef{tv.Native, m2.Native}) {
		t.Errorf("Unseen(both) = %v, %v, want series p and movie 42", got, err)
	}
	if _, err := s.Unseen(t.Context(), "mixed", p+1, allKinds); !errors.Is(err, ErrPassUnknown) {
		t.Errorf("Unseen of another pass = %v, want ErrPassUnknown", err)
	}
	if _, err := s.Unseen(t.Context(), "mixed", p, []media.Kind{0}); err == nil {
		t.Error("Unseen of kind 0 answered no error")
	}
}
