package search_test

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/archive"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/search/searchtest"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
)

// fireflySeason is Firefly's first season in aired order (TVDB 78874): each
// episode's title and its DVD number.
var fireflySeason = []struct {
	title string
	disc  int
}{
	{"The Train Job", 2},
	{"Bushwhacked", 3},
	{"Our Mrs. Reynolds", 6},
	{"Jaynestown", 7},
	{"Out of Gas", 8},
	{"Shindig", 4},
	{"Safe", 5},
	{"Ariel", 9},
	{"War Stories", 10},
	{"Objects in Space", 14},
	{"Serenity", 1},
	{"Heart of Gold", 13},
	{"Trash", 11},
	{"The Message", 12},
}

// fireflySerenity is "Serenity"'s aired number.
const fireflySerenity = 11

// series is one rig root's episodes: each one's aired number, its number
// in the series' own order and its title.
type series struct {
	root   mediasource.Root
	name   string
	titles []string
	own    []int
	other  []int
	season int
	// pattern names each video otherwise than by season and episode.
	pattern string
}

// firefly14 is Firefly's season, its own order the DVD one when dvd is set,
// the other order the DVD one otherwise.
func firefly14(dvd bool) series {
	s := series{root: firefly, name: "Firefly", season: 1}
	if !dvd {
		s.root.Order = mediasource.Order{ID: "official", Label: "Aired", KeyOrder: true}
	}
	for i, e := range fireflySeason {
		s.titles = append(s.titles, e.title)
		if dvd {
			s.own = append(s.own, e.disc)
		} else {
			s.own = append(s.own, i+1)
		}
		s.other = append(s.other, e.disc)
	}
	return s
}

// seedSeries seeds every episode of s, each at a video of its own number,
// with the reading SkyHook gives: the aired list titled in English and the
// DVD order s.other names (none when nil), and returns the instance of the
// episode aired as aired.
func (r *rig) seedSeries(s *series, aired int) statedb.InstanceID {
	r.t.Helper()
	var items []mediasource.Item
	var disc []media.Numbering
	for i, title := range s.titles {
		own := s.own[i]
		name := fmt.Sprintf(cmp.Or(s.pattern, "%s.S%02dE%02d.1080p.WEB-DL.DDP5.1.H.264-FLUX"), s.name, s.season, own)
		items = append(items, mediasource.Item{
			Native: mediasource.NativeID(fmt.Sprintf("e%02d", i+1)), Title: title,
			VideoPath: filepath.Join(s.name, name+".mkv"), ReleaseName: name,
			Numbering:       media.Numbering{Scheme: media.TVDB, Season: s.season, Episode: i + 1},
			SeriesNumbering: media.Numbering{Scheme: media.TVDB, Season: s.season, Episode: own},
		})
		if s.other != nil {
			disc = append(disc, media.Numbering{Season: s.season, Episode: s.other[i]})
		}
	}
	orders := map[string][]media.Numbering{}
	if disc != nil {
		orders["dvd"] = disc
	}
	ev := airedReading(items, orders)
	r.readings[evidenceKey{src: "sonarr", root: s.root.Native}] = &ev
	return r.seed(s.root, textTrack, items...)[aired-1]
}

// packCand is a season pack candidate named release, matched by id.
func packCand(release string) provider.Candidate {
	return provider.Candidate{Ref: provider.NewRef(release), Lang: mustTag("en"), Release: release, MatchedBy: rank.ID, MatchedID: media.TVDB}
}

// confident is an Align answer verified by the reference at confidence c.
func confident(t *testing.T, c float64) searchtest.Result {
	t.Helper()
	res := alignedAs(t, timing.Verified)
	res.Aligned.Outcome.Confidence = c
	return res
}

// noReference is an Align answer finding no reference track.
var noReference = searchtest.Result{Aligned: syncsched.Aligned{Outcome: timing.Outcome{Method: timing.MethodNone, Verdict: timing.Unverified}}}

// alignedMembers are the pack members al was asked to align, by the name
// each member's text carries.
func alignedMembers(al *searchtest.Aligner, names []string) []string {
	var out []string
	for _, p := range al.Payloads() {
		for _, n := range names {
			if bytes.Contains(p, []byte("\n"+n+"\n")) {
				out = append(out, n)
			}
		}
	}
	return out
}

// numberedPack names members prefix S<season>E01 to E<n> then suffix.
func numberedPack(prefix string, season, n int, suffix string) []string {
	out := make([]string, n)
	for e := range n {
		out[e] = fmt.Sprintf("%sS%02dE%02d%s", prefix, season, e+1, suffix)
	}
	return out
}

func TestSelectDVDPackForAiredItem(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		var pack []string
		for _, e := range fireflySeason {
			pack = append(pack, fmt.Sprintf("Firefly [S01 E%02d] - %s.eng.srt", e.disc, e.title))
		}
		slices.Sort(pack)
		const rel = "Firefly.S01.DVDRip.x264-SUBSOURCE"
		r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
		s := firefly14(false)
		inst := r.seedSeries(&s, fireflySerenity)
		rec := r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := alignedMembers(rec, pack); !slices.Equal(got, []string{"Firefly [S01 E01] - Serenity.eng.srt"}) {
			t.Errorf("aligned %q, want the DVD pack's Serenity for aired S01E11", got)
		}
		if subs := r.subtitles(inst); len(subs) != 1 {
			t.Errorf("subtitles %q, want Serenity delivered", subs)
		}
	})
}

func TestSelectAiredPackForDVDItem(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		var pack []string
		for i, e := range fireflySeason {
			pack = append(pack, fmt.Sprintf("Firefly.S01E%02d.%s.1080p.WEB-DL.DDP5.1.H.264-FLUX.srt", i+1, strings.ReplaceAll(e.title, " ", ".")))
		}
		const rel = "Firefly.S01.1080p.WEB-DL.DDP5.1.H.264-FLUX"
		r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
		s := firefly14(true)
		inst := r.seedSeries(&s, fireflySerenity)
		rec := r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := alignedMembers(rec, pack); !slices.Equal(got, []string{pack[fireflySerenity-1]}) {
			t.Errorf("aligned %q, want the aired pack's S01E11 for DVD S01E01", got)
		}
	})
}

// fireflyUntitled is Firefly's untitled 14-member pack in its numbers.
var fireflyUntitled = numberedPack("Firefly.", 1, 14, ".720p.HDTV.x264.srt")

func TestUntitledPackOrdersDisagree(t *testing.T) {
	t.Parallel()
	greek := []string{"Alpha", "Beta", "Gamma", "Delta", "Epsilon", "Zeta"}
	sixDVD := series{
		root: mediasource.Root{
			Native: mediasource.NativeRef{ID: "74", Kind: media.Episode}, Title: "Six",
			External: media.ExternalIDs{TVDB: 74}, Year: 2020, Order: mediasource.Order{ID: "dvd", Label: "DVD Order", Catalogue: "dvd"},
			Scheme: media.TVDB,
		},
		name: "Six", season: 1, titles: greek, own: []int{2, 3, 1, 4, 5, 6}, other: []int{2, 3, 1, 4, 5, 6},
	}
	sixPack := numberedPack("Six.", 1, 6, ".720p.HDTV.x264.srt")
	sixPack[3], sixPack[4] = "Six.S01E04.Delta.720p.HDTV.x264.srt", "Six.S01E05.Epsilon.720p.HDTV.x264.srt"
	cases := []struct {
		series  series
		name    string
		pack    []string
		dvd     string // the member the series' own order names
		aired   int
		release string
	}{
		{
			name: "an untitled pack", series: firefly14(true), pack: fireflyUntitled, aired: fireflySerenity,
			dvd: fireflyUntitled[0], release: "Firefly.S01.1080p.WEB-DL.DDP5.1.H.264-FLUX",
		},
		{
			name: "titled members leaving both orders compatible", series: sixDVD, pack: sixPack, aired: 3,
			dvd: sixPack[0], release: "Six.S01.1080p.WEB-DL.DDP5.1.H.264-FLUX",
		},
	}
	for _, c := range cases {
		airedMember := c.pack[c.aired-1]
		single := fmt.Sprintf("%s.S01E%02d.720p.HDTV.x264-OTHER", c.series.name, c.series.own[c.aired-1])
		t.Run(c.name+", aligned", func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				r.provider("p", "en").answer(nil, packCand(c.release)).serve(c.release, nil, zipOf(t, c.pack...))
				inst := r.seedSeries(&c.series, c.aired)
				rec := r.script()
				rec.Member("\n"+c.dvd+"\n", confident(t, 0.70)).Member("\n"+airedMember+"\n", confident(t, 0.33))
				r.mustRun(inst, statedb.Scan)
				if got := alignedMembers(rec, c.pack); !slices.Equal(got, []string{c.dvd, airedMember}) {
					t.Errorf("aligned %q, want both orders' members", got)
				}
				for _, d := range rec.Decisions() {
					if d != (timing.Decision{Action: timing.ActionReference}) {
						t.Errorf("compared with %+v, want the reference", d)
					}
				}
				if got := r.record(inst).Provenance.Timing.Confidence; got != 0.70 {
					t.Errorf("delivered at confidence %v, want the 0.70 member", got)
				}
			})
		})
		failed := noReference
		failed.Err = syncsched.ErrSyncFailed
		unreadable := searchtest.Result{Err: timing.ErrFormatUnsupported}
		weak := alignedAs(t, timing.Unverified)
		weak.Aligned.Outcome.Confidence = 0.55
		for name, tt := range map[string]struct {
			first, second searchtest.Result
			want          string // "" delivers
		}{
			"unreadable, then unmeasured":        {unreadable, noReference, search.RefusalOrderUndetermined},
			"unreadable, then a failed read":     {unreadable, failed, search.RefusalReferenceUnread},
			"unreadable, then unreadable":        {unreadable, unreadable, search.RefusalFormatUnsupported},
			"unreadable, then fitting":           {unreadable, confident(t, 0.70), ""},
			"refused, then unmeasured":           {refusedCut, noReference, search.RefusalDifferentEpisode},
			"refused, then a failed read":        {refusedCut, failed, search.RefusalReferenceUnread},
			"unmeasured, then fitting":           {noReference, confident(t, 0.70), ""},
			"fitting, then unmeasured":           {confident(t, 0.70), noReference, ""},
			"fitting, then a failed read of one": {confident(t, 0.70), failed, ""},
			"weak, then unmeasured":              {weak, noReference, search.RefusalOrderUndetermined},
			"unmeasured, then weak":              {noReference, weak, search.RefusalOrderUndetermined},
			"unreadable, then weak":              {unreadable, weak, ""},
			"a failed read, then fitting":        {failed, confident(t, 0.70), ""},
		} {
			t.Run(c.name+", "+name, func(t *testing.T) {
				inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
					r.provider("p", "en").answer(nil, packCand(c.release)).serve(c.release, nil, zipOf(t, c.pack...))
					inst := r.seedSeries(&c.series, c.aired)
					r.script().Member("\n"+c.dvd+"\n", tt.first).Member("\n"+airedMember+"\n", tt.second)
					r.mustRun(inst, statedb.Scan)
					key := keyOf(t, c.series.root, mediasource.Item{Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: c.aired}})
					if got := rowOf(t, r.history(key), "p", c.release); got.Delivered != (tt.want == "") || got.Refusal != tt.want {
						t.Errorf("pack row %+v, want refusal %q", got, tt.want)
					}
				})
			})
		}
		t.Run(c.name+", no reference", func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				p := r.provider("p", "en").answer(nil, packCand(c.release), packCand(single))
				p.serve(c.release, nil, zipOf(t, c.pack...)).serve(single, nil, srtBytes)
				inst := r.seedSeries(&c.series, c.aired)
				rec := r.script(alignedAs(t, timing.Verified))
				rec.Member("\n"+c.dvd+"\n", noReference).Member("\n"+airedMember+"\n", noReference)
				r.mustRun(inst, statedb.Scan)
				key := keyOf(t, c.series.root, mediasource.Item{Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: c.aired}})
				hist := r.history(key)
				if got := rowOf(t, hist, "p", c.release); got.Refusal != search.RefusalOrderUndetermined {
					t.Errorf("pack row %q, want order_undetermined", got.Refusal)
				}
				if got := rowOf(t, hist, "p", single); !got.Delivered {
					t.Errorf("the next candidate's row %+v, want it delivered", got)
				}
				got := r.candidates(r.engine(), inst, "en")
				i := slices.IndexFunc(got.Candidates, func(a search.Annotated) bool { return a.Release == c.release })
				if i < 0 || got.Candidates[i].WhyNot != search.OrderUndetermined || got.Candidates[i].Automatic {
					t.Errorf("candidates %+v, want the pack listed with OrderUndetermined", got.Candidates)
				}
			})
		})
	}
}

// torn is pack zipped with the members in bad listed whole but failing to
// unpack.
func torn(t *testing.T, pack []string, bad ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range pack {
		data := []byte("\n" + name + "\n")
		h := &zip.FileHeader{Name: name, Method: zip.Store, CRC32: crc32.ChecksumIEEE(data), CompressedSize64: uint64(len(data)), UncompressedSize64: uint64(len(data))}
		if slices.Contains(bad, name) {
			h.CRC32++
		}
		f, err := w.CreateRaw(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A member that does not unpack is no fit, wherever it stands among those
// compared, and its bytes never reach the reference.
func TestComparedMemberFailingToUnpack(t *testing.T) {
	t.Parallel()
	const release = "Firefly.S01.1080p.WEB-DL.DDP5.1.H.264-FLUX"
	dvd, aired := fireflyUntitled[0], fireflyUntitled[fireflySerenity-1]
	for _, c := range []struct {
		name    string
		bad     []string
		aligned []string
		want    string // "" delivers
	}{
		{name: "the first", bad: []string{dvd}, aligned: []string{aired}},
		{name: "the second", bad: []string{aired}, aligned: []string{dvd}},
		{name: "all", bad: []string{dvd, aired}, want: search.RefusalFormatUnsupported},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				r.provider("p", "en").answer(nil, packCand(release)).serve(release, nil, torn(t, fireflyUntitled, c.bad...))
				s := firefly14(true)
				inst := r.seedSeries(&s, fireflySerenity)
				rec := r.script()
				rec.Member("\n"+dvd+"\n", confident(t, 0.70)).Member("\n"+aired+"\n", confident(t, 0.70))
				r.mustRun(inst, statedb.Scan)
				if got := alignedMembers(rec, fireflyUntitled); !slices.Equal(got, c.aligned) {
					t.Errorf("aligned %q, want %q", got, c.aligned)
				}
				key := keyOf(t, s.root, mediasource.Item{Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: fireflySerenity}})
				if got := rowOf(t, r.history(key), "p", release); got.Delivered != (c.want == "") || got.Refusal != c.want {
					t.Errorf("pack row %+v, want refusal %q", got, c.want)
				}
			})
		})
	}
}

// TestFilmFilesCompared: files a film's archive tells apart by no name are
// measured in the order of their paths, whatever the archive's, and one is
// taken unmeasured only when each is the film.
func TestFilmFilesCompared(t *testing.T) {
	t.Parallel()
	releases := []string{"Dune.2021.BluRay.srt", "Dune.2021.WEB.srt"}
	untold := []string{"a.srt", "b.srt"}
	many := make([]string, 33)
	for i := range many {
		many[i] = fmt.Sprintf("Dune.G%02d.srt", i+1)
	}
	three := []string{"Dune.2021.A.srt", "Dune.2021.B.srt", "Dune.2021.C.srt"}
	weak := alignedAs(t, timing.Unverified)
	weak.Aligned.Outcome.Confidence = 0.55
	noReference := alignedAs(t, timing.Unverified)
	noReference.Aligned.Outcome.Method = timing.MethodNone
	failed := noReference
	failed.Err = syncsched.ErrSyncFailed
	weakFailed := weak
	weakFailed.Err = syncsched.ErrSyncFailed
	for _, c := range []struct {
		name    string
		pack    []string
		answers []searchtest.Result // by pack's order
		aligned []string
		saved   float64 // the confidence of the file saved
		want    string  // "" delivers
	}{
		{name: "the better release", pack: releases, answers: []searchtest.Result{confident(t, 0.7), confident(t, 0.5)}, aligned: releases, saved: 0.7},
		{name: "a weak one of the film beside one unmeasured", pack: releases, answers: []searchtest.Result{noReference, weak}, aligned: releases, saved: 0.55},
		{name: "releases of the film with no reference", pack: releases, answers: []searchtest.Result{noReference, noReference}, aligned: append(slices.Clone(releases), releases[0])},
		{name: "the first read failed", pack: releases, answers: []searchtest.Result{failed, confident(t, 0.7)}, aligned: releases, saved: 0.7},
		{name: "two reads failed", pack: three, answers: []searchtest.Result{failed, failed, confident(t, 0.7)}, aligned: []string{three[0], three[1], three[0]}},
		{name: "every release for another cut", pack: releases, answers: []searchtest.Result{refusedCut, refusedCut}, aligned: releases, want: search.RefusalDifferentCut},
		{name: "names that say nothing, one fitting", pack: untold, answers: []searchtest.Result{noReference, confident(t, 0.7)}, aligned: untold, saved: 0.7},
		{name: "names that say nothing, one weak", pack: untold, answers: []searchtest.Result{noReference, weak}, aligned: untold, want: search.RefusalFileUndetermined},
		{name: "names that say nothing, one refused", pack: untold, answers: []searchtest.Result{refusedCut, noReference}, aligned: untold, want: search.RefusalFileUndetermined},
		{name: "names that say nothing, one read failed", pack: untold, answers: []searchtest.Result{failed, noReference}, aligned: untold, want: search.RefusalReferenceUnread},
		{name: "names that say nothing, one refused and a weak one after a failed read", pack: untold, answers: []searchtest.Result{refusedCut, weakFailed}, aligned: untold, want: search.RefusalReferenceUnread},
		{name: "names that say nothing, one read failed and one refused", pack: untold, answers: []searchtest.Result{failed, refusedCut}, aligned: untold, want: search.RefusalReferenceUnread},
		{name: "names that say nothing with no reference", pack: untold, answers: []searchtest.Result{noReference, noReference}, aligned: untold, want: search.RefusalFileUndetermined},
		{
			name: "more than one comparison measures, the last fitting", pack: many, aligned: many[:32], want: search.RefusalFileUndetermined,
			answers: append(slices.Repeat([]searchtest.Result{refusedCut}, 32), confident(t, 0.7)),
		},
	} {
		for _, backwards := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, backwards %t", c.name, backwards), func(t *testing.T) {
				inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
					pack := slices.Clone(c.pack)
					if backwards {
						slices.Reverse(pack)
					}
					cand := movieCand("en")
					r.provider("p", "en").answer(nil, cand).serve(cand.Ref.Token(), nil, zipOf(t, pack...))
					inst := r.seed(film, nil, movie())[0]
					rec := r.script()
					for i, n := range c.pack {
						rec.Member("\n"+n+"\n", c.answers[i])
					}
					r.mustRun(inst, statedb.Scan)
					if got := alignedMembers(rec, c.pack); !slices.Equal(got, c.aligned) {
						t.Errorf("aligned %q, want %q", got, c.aligned)
					}
					if got := rowOf(t, r.history(keyOf(t, film, movie())), "p", cand.Ref.Token()); got.Delivered != (c.want == "") || got.Refusal != c.want || got.Provenance.Timing.Confidence != c.saved {
						t.Errorf("row %+v, want refusal %q, confidence %v", got, c.want, c.saved)
					}
				})
			})
		}
	}
}

// TestForcedFilesNotCompared: a forced track holds too few lines for the
// reference to refuse it, so one of the film's is taken as a single one is.
func TestForcedFilesNotCompared(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en, variants: [forced]}]", func(t *testing.T, r *rig) {
		cand := movieCand("en", func(c *provider.Candidate) { c.Flags.Forced = true })
		pack := []string{"Dune.2021.BluRay.forced.srt", "Dune.2021.WEB.forced.srt"}
		r.provider("p", "en").answer(nil, cand).serve(cand.Ref.Token(), nil, zipOf(t, pack...))
		inst := r.seed(film, nil, movie())[0]
		rec := r.script(alignedAs(t, timing.Trusted))
		r.mustRun(inst, statedb.Scan)
		if got := alignedMembers(rec, pack); !slices.Equal(got, pack[:1]) || rec.Decisions()[0].Action != timing.Skip {
			t.Errorf("aligned %q with %+v, want the first alone, its timing skipped", got, rec.Decisions())
		}
		if subs := r.subtitles(inst); len(subs) != 1 {
			t.Errorf("subtitles %q, want one", subs)
		}
	})
}

// futurama is Futurama's root, its second season (TVDB 73871) aired:
var futurama = mediasource.Root{
	Native: mediasource.NativeRef{ID: "73871", Kind: media.Episode}, Title: "Futurama",
	External: media.ExternalIDs{TVDB: 73871}, Year: 1999, Order: mediasource.Order{ID: "official", Label: "Aired", KeyOrder: true},
	Scheme: media.TVDB,
}

var futuramaSeason2 = []string{
	"A Flight to Remember", "Mars University", "When Aliens Attack", "Fry & the Slurm Factory", "I Second That Emotion",
	"Brannigan, Begin Again", "A Head in the Polls", "Xmas Story", "Why Must I Be a Crustacean in Love",
	"Put Your Head on My Shoulder", "Lesser of Two Evils", "Raging Bender", "A Bicyclops Built for Two",
	"How Hermes Requisitioned His Groove Back", "A Clone of My Own", "The Deep South", "Bender Gets Made",
	"The Problem With Popplers", "Mother's Day", "Anthology of Interest I",
}

// seedFuturama seeds Futurama's 20 season-2 episodes with no reading, so the
// series' own order and its titles are the only evidence, and returns the
// instance of S02E<n>.
func (r *rig) seedFuturama(n int) statedb.InstanceID {
	r.t.Helper()
	s := series{root: futurama, name: "Futurama", season: 2, titles: futuramaSeason2}
	for i := range futuramaSeason2 {
		s.own = append(s.own, i+1)
	}
	inst := r.seedSeries(&s, n)
	r.readings[evidenceKey{src: "sonarr", root: futurama.Native}] = nil
	return inst
}

// addic7ed is Addic7ed's Futurama season 2: 19 members against TVDB's 20.
func addic7ed() []string {
	out := make([]string, 19)
	for e := range out {
		out[e] = fmt.Sprintf("Futurama - 2x%02d.srt", e+1)
	}
	return out
}

func TestPackCountRefused(t *testing.T) {
	t.Parallel()
	const rel, single = "Futurama.S02.1080p.WEB-DL.DDP5.1.H.264-FLUX", "Futurama.S02E05.720p.HDTV.x264-OTHER"
	titled := addic7ed()
	titled[4] = "Futurama - 2x05 - I Second That Emotion.srt"
	for _, c := range []struct {
		name      string
		pack      []string
		refusal   string
		delivered string
	}{
		{name: "an untitled pack short of the season", pack: addic7ed(), refusal: search.RefusalEpisodeCount, delivered: single},
		{name: "a member titled for the item", pack: titled, delivered: rel},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				p := r.provider("p", "en").answer(nil, packCand(rel), packCand(single))
				p.serve(rel, nil, zipOf(t, c.pack...)).serve(single, nil, srtBytes)
				inst := r.seedFuturama(5)
				rec := r.script(alignedAs(t, timing.Verified))
				r.mustRun(inst, statedb.Scan)
				hist := r.history(keyOf(t, futurama, mediasource.Item{Numbering: media.Numbering{Scheme: media.TVDB, Season: 2, Episode: 5}}))
				if got := rowOf(t, hist, "p", rel); got.Refusal != c.refusal {
					t.Errorf("pack row %q, want %q", got.Refusal, c.refusal)
				}
				if got := rowOf(t, hist, "p", c.delivered); !got.Delivered {
					t.Errorf("row of %s %+v, want it delivered", c.delivered, got)
				}
				if c.refusal == "" {
					if got := alignedMembers(rec, c.pack); !slices.Equal(got, []string{titled[4]}) {
						t.Errorf("aligned %q, want the titled member", got)
					}
				}
			})
		})
	}
}

func TestNumberChosenNeverSkipsSameRelease(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		r.timing = timing.Config{Sync: true}
		const rel = "Show.S01.1080p.WEB-DL.x264-GRP"
		pack := numberedPack("Show.", 1, 3, ".1080p.WEB-DL.x264-GRP.srt")
		r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
		inst := r.seed(show, textTrack, episode(1), episode(2), episode(3))[1]
		rec := r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := alignedMembers(rec, pack); !slices.Equal(got, []string{pack[1]}) {
			t.Fatalf("aligned %q, want S01E02", got)
		}
		if got := rec.Decisions(); got[0] != (timing.Decision{Action: timing.ActionReference}) {
			t.Errorf("aligned with %+v, want the reference a member chosen by number is owed", got[0])
		}
		if got := r.record(inst).Provenance.Facts; !got.EpisodeByNumber {
			t.Errorf("delivered facts %+v, want EpisodeByNumber", got)
		}
	})
}

func TestNumberChosenRefusalIsDifferentEpisode(t *testing.T) {
	t.Parallel()
	t.Run("a member chosen by number", func(t *testing.T) {
		inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
			p := r.provider("p", "en")
			var cands []provider.Candidate
			for _, rel := range []string{"Show.S01.720p.HDTV.x264-A", "Show.S01.720p.HDTV.x264-B"} {
				cands = append(cands, packCand(rel))
				p.serve(rel, nil, zipOf(t, numberedPack("Show.", 1, 3, ".720p.HDTV.x264-"+rel[len(rel)-1:]+".srt")...))
			}
			p.answer(nil, cands...)
			inst := r.seed(show, nil, episode(1), episode(2), episode(3))[1]
			r.script(refusedCut, refusedCut)
			r.mustRun(inst, statedb.Scan)
			k := keyOf(t, show, episode(2))
			if got := spellings(r.history(k)); !slices.Equal(got, []string{"different_episode", "different_episode"}) {
				t.Errorf("rows %q, want both refused different_episode", got)
			}
			if got := r.lastRefusal(k, "en", language.Standard); got != search.RefusalDifferentEpisode {
				t.Errorf("noted %q, want different_episode", got)
			}
		})
	})
	t.Run("a member confirmed by its title", func(t *testing.T) {
		inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
			var pack []string
			for _, e := range fireflySeason {
				pack = append(pack, fmt.Sprintf("Firefly [S01 E%02d] - %s.eng.srt", e.disc, e.title))
			}
			const rel = "Firefly.S01.DVDRip.x264-SUBSOURCE"
			r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
			s := firefly14(false)
			inst := r.seedSeries(&s, fireflySerenity)
			r.script(refusedCut)
			r.mustRun(inst, statedb.Scan)
			k := keyOf(t, s.root, mediasource.Item{Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: fireflySerenity}})
			if got := spellings(r.history(k)); !slices.Equal(got, []string{"different_cut"}) {
				t.Errorf("rows %q, want different_cut", got)
			}
		})
	})
}

func TestComparisonAlignsEveryMember(t *testing.T) {
	t.Parallel()
	a1, a2 := "Firefly.S01E01.720p.HDTV.x264-A1.srt", "Firefly.S01E01.720p.HDTV.x264-A2.srt"
	b1 := fireflyUntitled[fireflySerenity-1]
	for _, reversed := range []bool{false, true} {
		t.Run(fmt.Sprintf("reversed %t", reversed), func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				pack := append([]string{a1, a2}, fireflyUntitled[1:]...)
				if reversed {
					pack[0], pack[1] = a2, a1
				}
				const rel = "Firefly.S01.720p.HDTV.x264"
				r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
				s := firefly14(true)
				inst := r.seedSeries(&s, fireflySerenity)
				rec := r.script()
				rec.Member(a1, refusedCut).Member(a2, confident(t, 0.80)).Member(b1, confident(t, 0.60))
				r.mustRun(inst, statedb.Scan)
				if got := alignedMembers(rec, pack); len(got) != 3 {
					t.Errorf("aligned %q, want every member of both groups", got)
				}
				if got := r.record(inst).Provenance.Timing.Confidence; got != 0.80 {
					t.Errorf("delivered at confidence %v, want A2's 0.80", got)
				}
			})
		})
	}
}

// tight is a pack with room for so many members at once, counted from the first
// one asked for, or one that cannot be loaded.
type tight struct {
	search.Pack
	fails  error
	loaded map[int]bool
	room   int
	loads  int
}

func (p *tight) Load(ctx context.Context, which ...int) error {
	p.loads++
	p.loaded = map[int]bool{}
	for _, i := range which[:min(len(which), p.room)] {
		p.loaded[i] = true
	}
	return cmp.Or(p.fails, p.Pack.Load(ctx, which...))
}

func (p *tight) Read(i int) ([]byte, error) {
	if !p.loaded[i] {
		return nil, archive.ErrTooMuch
	}
	return p.Pack.Read(i)
}

func tighten(e *search.Engine, p *tight) {
	search.WrapOpen(e, func(open search.OpenFunc) search.OpenFunc {
		return func(ctx context.Context, data []byte) (search.Pack, error) {
			a, err := open(ctx, data)
			p.Pack = a
			return p, err
		}
	})
}

// TestComparisonOfLargeMembers: members the archive had no room for beside the
// others are measured after them, and one that never has any keeps a fit that is
// not verified from winning.
func TestComparisonOfLargeMembers(t *testing.T) {
	t.Parallel()
	a1, a2 := "Firefly.S01E01.720p.HDTV.x264-A1.srt", "Firefly.S01E01.720p.HDTV.x264-A2.srt"
	b1 := fireflyUntitled[fireflySerenity-1]
	for _, c := range []struct {
		name  string
		row   string
		room  int
		loads int
	}{
		{name: "one at a time", room: 1, loads: 3, row: ""},
		{name: "never any room", room: 0, loads: 3, row: "order_undetermined"},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				const rel = "Firefly.S01.720p.HDTV.x264"
				names := append([]string{a1, a2}, fireflyUntitled[1:]...)
				r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, names...))
				s := firefly14(true)
				inst := r.seedSeries(&s, fireflySerenity)
				r.script().Member(a1, refusedCut).Member(a2, refusedCut).Member(b1, confident(t, 0.80))
				e, p := r.engine(), &tight{room: c.room}
				tighten(e, p)
				if err := search.RunFor(t.Context(), e, statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
					t.Error(err)
				}
				k := keyOf(t, s.root, mediasource.Item{Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: fireflySerenity}})
				if got := spellings(r.history(k)); !slices.Equal(got, []string{c.row}) || p.loads != c.loads {
					t.Errorf("rows %q after %d readings, want %q after %d", got, p.loads, c.row, c.loads)
				}
			})
		})
	}
}

// TestUnreadMemberTriesNext: an archive whose list was read and whose member
// was not fails like a fetch.
func TestUnreadMemberTriesNext(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		r.provider("p", "en").answer(nil, cand(1, "en", withRef("a"))).serve("a", nil, zipOf(t, "a.srt"))
		inst := r.seed(show, nil, ep1)[0]
		r.script(alignedAs(t, timing.Verified))
		e := r.engine()
		tighten(e, &tight{fails: archive.ErrReader})
		if err := search.RunFor(t.Context(), e, statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
			t.Error(err)
		}
		if got := spellings(r.history(keyOf(t, show, ep1))); !slices.Equal(got, []string{"fetch_failed"}) {
			t.Errorf("rows %q, want fetch_failed", got)
		}
	})
}

func TestComparisonUsesOneTrial(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		const rel = "Firefly.S01.1080p.WEB-DL.DDP5.1.H.264-FLUX"
		pack := append([]string{"Firefly.S01E01.720p.HDTV.x264-A1.srt", "Firefly.S01E01.720p.HDTV.x264-A2.srt"}, fireflyUntitled[1:]...)
		p := r.provider("p", "en")
		cands := []provider.Candidate{packCand(rel)}
		p.serve(rel, nil, zipOf(t, pack...))
		for _, grp := range []string{"B", "C", "D"} {
			single := "Firefly.S01E01.Serenity.720p.HDTV.x264-" + grp
			cands = append(cands, packCand(single))
			p.serve(single, nil, srtBytes)
		}
		p.answer(nil, cands...)
		s := firefly14(true)
		inst := r.seedSeries(&s, fireflySerenity)
		rec := r.script(refusedCut, refusedCut, refusedCut, refusedCut, refusedCut)
		r.mustRun(inst, statedb.Scan)
		if got := len(rec.Payloads()); got != 5 {
			t.Errorf("%d Align calls, want the pack's three members and two more candidates", got)
		}
		if got := p.fetches(); len(got) != 3 || got[0] != rel {
			t.Errorf("fetches %q, want the pack then two candidates: the comparison is one of the run's three", got)
		}
		k := keyOf(t, s.root, mediasource.Item{Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: fireflySerenity}})
		if got := spellings(r.history(k)); !slices.Equal(got, []string{"different_episode", "different_cut", "different_cut"}) {
			t.Errorf("rows %q, want one row for the compared pack", got)
		}
	})
}

func TestPackMemberServesItsVariant(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		const rel = "Show.S01.720p.HDTV.x264-A"
		pack := []string{"Show.S01E01.srt", "Show.S01E02.sdh.srt", "Show.S01E02.srt", "Show.S01E03.srt"}
		r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
		inst := r.seed(show, nil, episode(1), episode(2), episode(3))[1]
		rec := r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := alignedMembers(rec, pack); !slices.Equal(got, []string{"Show.S01E02.srt"}) {
			t.Errorf("aligned %q, want the Standard member, not the HI one before it", got)
		}
		if got := r.record(inst).Flags; got != (language.Flags{}) {
			t.Errorf("delivered flags %+v, want Standard", got)
		}
	})
}

// TestPackMemberFlagsBesideTitle: a flag word in the series' own title
// flags no member, so a Standard target takes the plain member, never the
// HI one beside it.
func TestPackMemberFlagsBesideTitle(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		root := show
		root.Title = "Rescue: HI-Surf"
		const rel = "Rescue.HI-Surf.S01.720p.HDTV.x264-A"
		pack := []string{"Rescue.HI-Surf.S01E01.srt", "Rescue.HI-Surf.S01E02.HI.srt", "Rescue.HI-Surf.S01E02.srt", "Rescue.HI-Surf.S01E03.srt"}
		r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
		inst := r.seed(root, nil, episode(1), episode(2), episode(3))[1]
		rec := r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := alignedMembers(rec, pack); !slices.Equal(got, []string{"Rescue.HI-Surf.S01E02.srt"}) {
			t.Errorf("aligned %q, want the Standard member", got)
		}
		if got := r.record(inst).Flags; got != (language.Flags{}) {
			t.Errorf("delivered flags %+v, want Standard", got)
		}
	})
}

// TestPackMemberOfAnotherLanguage: a pack of two languages delivers the
// item's member in the candidate's, never the other's before it.
func TestPackMemberOfAnotherLanguage(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		const rel = "Show.S01.720p.HDTV.x264-A"
		pack := []string{
			"Show.S01E01.fr.srt", "Show.S01E02.fr.srt", "Show.S01E03.fr.srt",
			"Show.S01E01.en.srt", "Show.S01E02.en.srt", "Show.S01E03.en.srt",
		}
		r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
		inst := r.seed(show, nil, episode(1), episode(2), episode(3))[1]
		rec := r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := alignedMembers(rec, pack); !slices.Equal(got, []string{"Show.S01E02.en.srt"}) {
			t.Errorf("aligned %q, want the English member", got)
		}
	})
}

func TestPackMemberParsesBaseName(t *testing.T) {
	t.Parallel()
	long := rank.Bound(strings.Repeat("x", 4096)) + ".S01E02.srt"
	for _, c := range []struct {
		name    string
		pack    []string
		want    string
		refusal string
	}{
		{
			name: "folders are not read", want: "Show.S01E01-E03/Show.S01E02.srt",
			pack: []string{"Show.S01E01-E03/Show.S01E01.srt", "Show.S01E01-E03/Show.S01E02.srt", "Show.S01E01-E03/Show.S01E03.srt"},
		},
		{
			name: "a name is read to its bound", refusal: search.RefusalEpisodeCount,
			pack: []string{"Show.S01E01.srt", long, "Show.S01E03.srt"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				const rel = "Show.S01.720p.HDTV.x264-A"
				r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, c.pack...))
				inst := r.seed(show, nil, episode(1), episode(2), episode(3))[1]
				rec := r.script(alignedAs(t, timing.Verified))
				r.mustRun(inst, statedb.Scan)
				got := alignedMembers(rec, c.pack)
				row := rowOf(t, r.history(keyOf(t, show, episode(2))), "p", rel)
				if c.want != "" && !slices.Equal(got, []string{c.want}) {
					t.Errorf("aligned %q, want %s", got, c.want)
				}
				if row.Refusal != c.refusal {
					t.Errorf("row %q, want %q", row.Refusal, c.refusal)
				}
			})
		})
	}
}

// TestPackOfSeveralSeasons: in an archive of two seasons whose files carry
// bare numbers, an episode takes the file in its own season's folder.
func TestPackOfSeveralSeasons(t *testing.T) {
	t.Parallel()
	const rel = "Show.COMPLETE.720p.WEB-X"
	pack := []string{"Season 1/01.srt", "Season 1/02.srt", "Season 2/01.srt", "Season 2/02.srt"}
	var items []mediasource.Item
	for s := 1; s <= 2; s++ {
		for n := 1; n <= 2; n++ {
			it, at := episode(n), media.Numbering{Scheme: media.TVDB, Season: s, Episode: n}
			it.Native = mediasource.NativeID(fmt.Sprintf("s%de%d", s, n))
			it.VideoPath = fmt.Sprintf("Show/Show.S%02dE%02d.mkv", s, n)
			it.Numbering, it.SeriesNumbering = at, at
			items = append(items, it)
		}
	}
	for i, want := range pack {
		t.Run(items[i].VideoPath[5:], func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
				inst := r.seed(show, nil, slices.Clone(items)...)[i]
				rec := r.script(alignedAs(t, timing.Unverified))
				r.mustRun(inst, statedb.Scan)
				if got := alignedMembers(rec, pack); !slices.Equal(got, []string{want}) {
					t.Errorf("aligned %q, want %s", got, want)
				}
			})
		})
	}
}

// breakingBad is Breaking Bad's root (TVDB 81189) in the aired order, the
// series testdata's recorded pilot ZIP answers for.
var breakingBad = mediasource.Root{
	Native: mediasource.NativeRef{ID: "81189", Kind: media.Episode}, Title: "Breaking Bad",
	External: media.ExternalIDs{TVDB: 81189}, Year: 2008, Order: mediasource.Order{ID: "official", Label: "Aired", KeyOrder: true},
	Scheme: media.TVDB,
}

// breakingBadSeason1 is its first season's 7 episodes, which no order of
// the series moves.
var breakingBadSeason1 = []string{
	"Pilot", "Cat's in the Bag...", "...And the Bag's in the River", "Cancer Man",
	"Gray Matter", "Crazy Handful of Nothin'", "A No-Rough-Stuff-Type Deal",
}

// seedBreakingBad seeds its first season with a reading listing no other
// order, so the order index is false, and returns S01E01's instance.
func (r *rig) seedBreakingBad() statedb.InstanceID {
	r.t.Helper()
	s := series{root: breakingBad, name: "Breaking.Bad", season: 1, titles: breakingBadSeason1}
	for i := range breakingBadSeason1 {
		s.own = append(s.own, i+1)
	}
	return r.seedSeries(&s, 1)
}

// placedOn is a title-matched candidate named release whose Covers the
// site's own episode list placed on aired S01E<episode>.
func placedOn(release string, episode int) provider.Candidate {
	c := packCand(release)
	c.Title, c.MatchedBy, c.Placed = "", rank.Title, true
	c.Covers = []media.Numbering{{Scheme: media.TVDB, Season: 1, Episode: episode}}
	return c
}

func placed(c provider.Candidate, at media.Numbering) provider.Candidate {
	c.Covers, c.Placed = []media.Numbering{at}, true
	return c
}

func TestSingleMemberArchive(t *testing.T) {
	t.Parallel()
	pilot, err := os.ReadFile(filepath.Join("testdata", "tv-file-12100.zip"))
	if err != nil {
		t.Fatal(err)
	}
	bbItem := mediasource.Item{Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1}}
	fireflyAired := firefly14(false)
	fireflyAired.other = nil
	heartOfGold := mediasource.Item{Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 12}}
	untitled := packCand("Firefly.DVDRip.XviD")
	untitled.MatchedBy = rank.Title
	pilotByTitle := packCand("Breaking.Bad.S01E01.DVDRip.XviD-ORPHEUS")
	pilotByTitle.MatchedBy = rank.Title
	double := func(r *rig) statedb.InstanceID {
		one, two := episode(1), episode(2)
		two.VideoPath = one.VideoPath
		return r.seed(show, nil, one, two)[0]
	}
	for _, c := range []struct {
		seed    func(r *rig) statedb.InstanceID
		root    mediasource.Root
		item    mediasource.Item
		cand    provider.Candidate
		name    string
		refusal string
		payload []byte
	}{
		{
			name: "the recorded pilot ZIP", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: placedOn("Breaking Bad 1x01 (DVDRip.ORPHEUS)", 1), payload: pilot,
		},
		{
			name: "the recorded pilot ZIP by its member's name", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: packCand("Breaking.Bad.S01E01.DVDRip.XviD-ORPHEUS"), payload: pilot,
		},
		{
			name: "a member naming another series", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: pilotByTitle, payload: zipOf(t, "Better.Call.Saul.S01E01.srt"), refusal: search.RefusalFormatUnsupported,
		},
		{
			name: "a member naming another season", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: packCand("Breaking.Bad.S01E01.DVDRip.XviD-ORPHEUS"), payload: zipOf(t, "Breaking.Bad.S02.srt"), refusal: search.RefusalFormatUnsupported,
		},
		{
			name: "a numbered member in another season's folder", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: packCand("Breaking.Bad.COMPLETE.DVDRip.XviD"), payload: zipOf(t, "Season 2/01.srt"), refusal: search.RefusalFormatUnsupported,
		},
		{
			name: "a numbered member in another season's folder the site places here", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: placed(packCand("Breaking.Bad.COMPLETE.DVDRip.XviD"), bbItem.Numbering), payload: zipOf(t, "Season 2/01.srt"), refusal: search.RefusalFormatUnsupported,
		},
		{
			name: "a member in its episode's folder", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: packCand("Breaking.Bad.S01E01.DVDRip.XviD-ORPHEUS"), payload: zipOf(t, "Subs/Breaking.Bad.S01E01/2_English.srt"),
		},
		{
			name: "a member in another episode's folder", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: packCand("Breaking.Bad.COMPLETE.DVDRip.XviD"), payload: zipOf(t, "Breaking.Bad.S01E02/en.srt"), refusal: search.RefusalFormatUnsupported,
		},
		{
			name: "a member in another episode's folder the site places here", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: placed(packCand("Breaking.Bad.COMPLETE.DVDRip.XviD"), bbItem.Numbering), payload: zipOf(t, "Breaking.Bad.S01E02/2_English.srt"), refusal: search.RefusalFormatUnsupported,
		},
		{
			name: "a numbered member in its season's folder", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: packCand("Breaking.Bad.COMPLETE.DVDRip.XviD"), payload: zipOf(t, "Season 1/01.srt"),
		},
		{
			name: "a member covering a double episode", seed: double, root: show, item: episode(1),
			cand: packCand("Show.S01E01E02.1080p.WEB-DL.x264-GRP"), payload: zipOf(t, "Show.S01E01E02.srt"),
		},
		{
			name: "a member covering half a double episode", seed: double, root: show, item: episode(1),
			cand: packCand("Show.S01E01E02.1080p.WEB-DL.x264-GRP"), payload: zipOf(t, "Show.S01E01.srt"), refusal: search.RefusalFormatUnsupported,
		},
		{
			name: "a member placed by its Covers", root: fireflyAired.root, item: heartOfGold,
			seed: func(r *rig) statedb.InstanceID { return r.seedSeries(&fireflyAired, 12) },
			cand: placedOn("Firefly 1x14 (DVDRip.XviD)", 12), payload: zipOf(t, "Firefly - 1x14 - Heart of Gold.en.srt"),
		},
		{
			name: "a member whose name names another episode", root: fireflyAired.root, item: heartOfGold,
			seed: func(r *rig) statedb.InstanceID { return r.seedSeries(&fireflyAired, 12) },
			cand: untitled, payload: zipOf(t, "Firefly - 1x14 - Heart of Gold.en.srt"), refusal: search.RefusalFormatUnsupported,
		},
		{
			name: "an HI-only member for a Standard pair", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: packCand("Breaking.Bad.S01E01.DVDRip.XviD-ORPHEUS"), refusal: search.RefusalFormatUnsupported,
			payload: zipOf(t, "Breaking Bad - 1x01 - Pilot.DVDRip.ORPHEUS.en.sdh.srt"),
		},
		{
			name: "a member naming another language", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: packCand("Breaking.Bad.S01E01.DVDRip.XviD-ORPHEUS"), refusal: search.RefusalFormatUnsupported,
			payload: zipOf(t, "Breaking.Bad.S01E01.DVDRip.XviD-ORPHEUS.fr.srt"),
		},
		{
			name: "a pack of two short of the season", seed: (*rig).seedBreakingBad, root: breakingBad, item: bbItem,
			cand: packCand("Breaking.Bad.S01.DVDRip.XviD-ORPHEUS"), refusal: search.RefusalEpisodeCount,
			payload: zipOf(t, "Breaking.Bad.S01E01.DVDRip.srt", "Breaking.Bad.S01E02.DVDRip.srt"),
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				token := c.cand.Ref.Token()
				r.provider("p", "en").answer(nil, c.cand).serve(token, nil, c.payload)
				inst := c.seed(r)
				r.script(alignedAs(t, timing.Verified))
				r.mustRun(inst, statedb.Scan)
				row := rowOf(t, r.history(keyOf(t, c.root, c.item)), "p", token)
				if row.Refusal != c.refusal || row.Delivered != (c.refusal == "") {
					t.Errorf("row %+v, want refusal %q", row, c.refusal)
				}
				if subs := r.subtitles(inst); len(subs) != 0 == (c.refusal != "") {
					t.Errorf("subtitles %q, want %d", subs, map[bool]int{true: 1}[c.refusal == ""])
				}
			})
		})
	}
}

// TestMovieMemberLanguage: a film's archive delivers the first member
// serving the pair whose name gives it no other language than the
// candidate's, and refuses when none is left.
func TestMovieMemberLanguage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		pack    []string
		want    string // the member aligned, "" for an archive refused
		refusal string
		hi      bool
	}{
		{name: "another language's member first", pack: []string{"Dune.2021.fr.srt", "Dune.2021.en.srt"}, want: "Dune.2021.en.srt"},
		{name: "a three-letter code", pack: []string{"Dune.2021.fre.srt", "Dune.2021.srt"}, want: "Dune.2021.srt"},
		{name: "the language before a flag word", pack: []string{"Dune.2021.fr.hi.srt", "Dune.2021.en.hi.srt"}, want: "Dune.2021.en.hi.srt", hi: true},
		{name: "a member of another language alone", pack: []string{"Dune.2021.fr.srt"}, refusal: search.RefusalFormatUnsupported},
		{name: "a region of the language", pack: []string{"Dune.2021.en-GB.srt"}, want: "Dune.2021.en-GB.srt"},
		{name: "a name giving no language", pack: []string{"Dune.2021.1080p.WEB-DL.x264-GRP.srt"}, want: "Dune.2021.1080p.WEB-DL.x264-GRP.srt"},
		{name: "a word an ISO 639-3 code spells", pack: []string{"Dune.2021.dts.srt"}, want: "Dune.2021.dts.srt"},
		{name: "a capitalised word", pack: []string{"Dune.Part.No.srt"}, want: "Dune.Part.No.srt"},
	} {
		t.Run(c.name, func(t *testing.T) {
			policy, hi := "default: [{tag: en}]", c.hi
			if hi {
				policy = "default: [{tag: en, variants: [hi]}]"
			}
			inRig(t, policy, func(t *testing.T, r *rig) {
				cand := movieCand("en", func(c *provider.Candidate) { c.Flags.HI = hi })
				r.provider("p", "en").answer(nil, cand).serve(cand.Ref.Token(), nil, zipOf(t, c.pack...))
				inst := r.seed(film, nil, movie())[0]
				rec := r.script(alignedAs(t, timing.Verified))
				r.mustRun(inst, statedb.Scan)
				if got := alignedMembers(rec, c.pack); c.want != "" && !slices.Equal(got, []string{c.want}) {
					t.Errorf("aligned %q, want %s", got, c.want)
				}
				row := rowOf(t, r.history(keyOf(t, film, movie())), "p", cand.Ref.Token())
				if row.Refusal != c.refusal || row.Delivered != (c.refusal == "") {
					t.Errorf("row %+v, want refusal %q", row, c.refusal)
				}
			})
		})
	}
}

func TestManualPlacedSingleMember(t *testing.T) {
	t.Parallel()
	idPlaced := packCand("Firefly 1x14 (DVDRip.XviD)")
	idPlaced.Covers = []media.Numbering{{Scheme: media.TVDB, Season: 1, Episode: 12}}
	for name, c := range map[string]provider.Candidate{
		"placed by the site's episode list": placedOn("Firefly 1x14 (DVDRip.XviD)", 12),
		"placed by an id lookup":            idPlaced,
	} {
		t.Run(name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				r.provider("p", "en").answer(nil, c).serve(c.Ref.Token(), nil, zipOf(t, "Firefly - 1x14 - Heart of Gold.en.srt"))
				s := firefly14(false)
				s.other = nil
				inst := r.seedSeries(&s, 12)
				e := r.engine()
				h := handleOf(t, r.candidates(e, inst, "en"))
				r.script(alignedAs(t, timing.Verified))
				if j := r.downloaded(e, h, language.Standard); j.Outcome != status.Succeeded {
					t.Fatalf("job %+v, want Succeeded", j)
				}
			})
		})
	}
}

// TestOtherSchemeCoversMember pins U6 on a one-member archive: an anime
// site's TVDB placement of "S02E05" on an episode numbered by TMDB, with no
// mapping between the two, is never written automatically, but is offered
// unconfirmed and its member taken on a manual download.
func TestOtherSchemeCoversMember(t *testing.T) {
	t.Parallel()
	root := show
	root.External.TMDB, root.Scheme = 1399, media.TMDB
	at := media.Numbering{Scheme: media.TMDB, Season: 2, Episode: 5}
	item := episode(5)
	item.Numbering, item.SeriesNumbering = at, at
	c := packCand("[Grp] Show S02E05 [1080p]")
	c.Title, c.Covers = "Show", []media.Numbering{{Scheme: media.TVDB, Season: 2, Episode: 5}}
	payload := zipOf(t, "[Grp] Show S02E05 [1080p].ass")
	t.Run("automatic", func(t *testing.T) {
		inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
			r.provider("p", "en").answer(nil, c).serve(c.Ref.Token(), nil, payload)
			inst := r.seed(root, textTrack, item)[0]
			r.script(alignedAs(t, timing.Verified))
			r.mustRun(inst, statedb.Scan)
			if subs := r.subtitles(inst); len(subs) != 0 {
				t.Errorf("subtitles %q, want none written", subs)
			}
		})
	})
	t.Run("manual", func(t *testing.T) {
		inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
			r.provider("p", "en").answer(nil, c).serve(c.Ref.Token(), nil, payload)
			inst := r.seed(root, textTrack, item)[0]
			e := r.engine()
			got := r.candidates(e, inst, "en")
			if len(got.Candidates) != 1 || got.Candidates[0].Automatic || got.Candidates[0].WhyNot != search.IdentityUnconfirmed {
				t.Fatalf("candidates %+v, want it offered unconfirmed", got.Candidates)
			}
			r.script(alignedAs(t, timing.Verified))
			if j := r.downloaded(e, handleOf(t, got), language.Standard); j.Outcome != status.Succeeded {
				t.Fatalf("job %+v, want Succeeded", j)
			}
		})
	})
}

// TestHalfAFilmNotTaken: a site's subtitle for one disc of a release cut in
// two is not taken for a whole video, nor a whole one for a disc.
func TestHalfAFilmNotTaken(t *testing.T) {
	t.Parallel()
	const whole = "Dune.2021.DVDRip.XviD-GRP"
	for _, c := range []struct {
		name    string
		release string // the candidate's
		site    string // the site's name of the candidate's file
		part    bool   // of several files
		video   string // the video's release
		file    string // the video's file name, its own when empty
		want    int    // subtitles delivered
	}{
		{name: "a release of the first disc", release: whole + ".CD1", video: whole},
		{name: "a file of the first disc under the whole release", release: whole, site: "grp-dune-cd1.srt", video: whole},
		{name: "a file of the second disc for a video that is it", release: whole, site: "grp-dune-cd2.srt", part: true, video: whole + ".CD2", want: 1},
		{name: "a file of the first disc for the second", release: whole, site: "grp-dune-cd1.srt", part: true, video: whole + ".CD2"},
		{name: "one of several files that names no disc", release: whole, site: "dune-a.srt", part: true, video: whole},
		{name: "a release of the disc the video is", release: whole + ".CD1", video: whole + ".CD1", want: 1},
		{name: "a video whose file alone says its disc", release: whole + ".CD1", video: whole, file: "Dune (2021) cd1.avi", want: 1},
		{name: "a whole one for a video that is a disc", release: whole, video: whole + ".CD1"},
		{name: "a release of two discs in one file", release: "Dune.2021.DVDRip.2CD.XviD-GRP", video: whole, want: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				cand := movieCand("en", func(p *provider.Candidate) { p.Release, p.File, p.Part = c.release, c.site, c.part })
				r.provider("p", "en").answer(nil, cand).serve(cand.Ref.Token(), nil, srtBytes)
				item := movie()
				item.ReleaseName = c.video
				item.VideoPath = filepath.Join(filepath.Dir(item.VideoPath), cmp.Or(c.file, "Dune.mkv"))
				inst := r.seed(film, nil, item)[0]
				r.script(alignedAs(t, timing.Verified))
				r.mustRun(inst, statedb.Scan)
				if got := r.subtitles(inst); len(got) != c.want {
					t.Errorf("subtitles %q, want %d", got, c.want)
				}
				if c.want == 0 {
					got := r.candidates(r.engine(), inst, "en").Candidates
					if len(got) != 1 || got[0].Automatic || got[0].WhyNot != search.PartialCoverage {
						t.Errorf("candidates %+v, want it offered with PartialCoverage", got)
					}
				}
			})
		})
	}
}

// TestSingleFileInDoubt: a file that stands alone and does not surely say that
// it is the episode is saved by itself only once its timing is verified.
func TestSingleFileInDoubt(t *testing.T) {
	t.Parallel()
	const undetermined, unconfirmed, different = search.RefusalOrderUndetermined, search.RefusalIdentityUnconfirmed, search.RefusalDifferentEpisode
	byID := func(release string) provider.Candidate {
		c := packCand(release)
		c.MatchedBy, c.MatchedID, c.Title = rank.ID, media.TVDB, ""
		return c
	}
	firefly := func(r *rig) statedb.InstanceID { s := firefly14(true); return r.seedSeries(&s, fireflySerenity) }
	partial := func(r *rig) statedb.InstanceID {
		s := firefly14(true)
		s.other = nil
		s.root.Order, s.own = mediasource.Order{ID: "official", Label: "Aired", KeyOrder: true}, nil
		for i := range s.titles {
			s.own = append(s.own, i+1)
		}
		inst := r.seedSeries(&s, fireflySerenity)
		r.readings[evidenceKey{src: "sonarr", root: s.root.Native}].Catalogue.Partial = true
		return inst
	}
	called := func(title string) func(*rig) statedb.InstanceID {
		return func(r *rig) statedb.InstanceID {
			root := show
			root.Title, root.AltTitles, root.Year = title, nil, 1998
			return r.seed(root, nil, episode(1))[0]
		}
	}
	plain := func(r *rig) statedb.InstanceID { return r.seed(show, nil, episode(1))[0] }
	double := func(r *rig) statedb.InstanceID {
		it := episode(1)
		it.ReleaseName = "Show.S01E01E02.1080p.WEB-DL.x264-GRP"
		return r.seed(show, nil, it)[0]
	}
	lettered := func(r *rig) statedb.InstanceID {
		it := episode(1)
		it.VideoPath, it.ReleaseName = "Show/Show.E01-E02.mkv", ""
		return r.seed(show, nil, it)[0]
	}
	unseasoned := func(r *rig) statedb.InstanceID {
		s := firefly14(true)
		s.pattern = "%s.EP%02[3]d.1080p.WEB-DL.DDP5.1.H.264-FLUX"
		return r.seedSeries(&s, fireflySerenity)
	}
	twoItems := func(r *rig) statedb.InstanceID {
		a, b := episode(1), episode(2)
		b.VideoPath, b.ReleaseName = a.VideoPath, a.ReleaseName
		return r.seed(show, nil, a, b)[0]
	}
	for _, c := range []struct {
		name    string
		seed    func(*rig) statedb.InstanceID
		release string
		member  string    // of a ZIP of one, "" for a bare file
		want    [3]string // its refusal with no reference, unverified and verified
	}{
		{name: "a plain number", seed: plain, release: "Show.S01E01.720p.HDTV.x264-OTHER"},
		{name: "its number, another episode's on the discs", seed: firefly, release: "Firefly.S01E11.720p.HDTV.x264-OTHER", want: [3]string{undetermined, undetermined, ""}},
		{name: "a number while one order is not known", seed: partial, release: "Firefly.S01E11.720p.HDTV.x264-OTHER", want: [3]string{undetermined, undetermined, ""}},
		{name: "a member that says nothing of such a release", seed: firefly, release: "Firefly.S01E11.720p.HDTV.x264-OTHER", member: "English.srt", want: [3]string{undetermined, undetermined, ""}},
		{name: "the video's own release", seed: firefly, release: "Firefly.S01E01.1080p.WEB-DL.DDP5.1.H.264-FLUX"},
		{name: "the video's own release under the other number", seed: firefly, release: "Firefly.S01E11.1080p.WEB-DL.DDP5.1.H.264-FLUX", want: [3]string{undetermined, undetermined, ""}},
		{name: "another series' name", seed: plain, release: "Another.Series.S01E01.720p.HDTV.x264-OTHER", want: [3]string{unconfirmed, unconfirmed, ""}},
		{name: "another series' name in the video's release", seed: plain, release: "Another.Series.S01E01.1080p.WEB-DL.x264-GRP", want: [3]string{unconfirmed, unconfirmed, ""}},
		{name: "a member of another series", seed: plain, release: "Show.S01E01.720p.HDTV.x264-OTHER", member: "Another.Series.S01E01.srt", want: [3]string{unconfirmed, unconfirmed, ""}},
		{name: "a spin-off", seed: called("NCIS"), release: "NCIS.Los.Angeles.S01E01.720p.HDTV.x264-OTHER", want: [3]string{unconfirmed, unconfirmed, ""}},
		{name: "a title with an exclamation mark", seed: called("American Dad!"), release: "American.Dad.S01E01.720p.HDTV.x264-OTHER"},
		{name: "a title with an ampersand", seed: called("Law & Order"), release: "Law.and.Order.S01E01.720p.HDTV.x264-OTHER"},
		{name: "the country of another series", seed: called("The Office"), release: "The.Office.US.S01E01.720p.HDTV.x264-OTHER", want: [3]string{unconfirmed, unconfirmed, ""}},
		{name: "the year of another series", seed: called("Charmed"), release: "Charmed.2018.S01E01.720p.HDTV.x264-OTHER", want: [3]string{unconfirmed, unconfirmed, ""}},
		{name: "a member that says nothing of several seasons", seed: plain, release: "Show.S01-S03.720p.HDTV.x264-OTHER", member: "English.srt", want: [3]string{undetermined, undetermined, ""}},
		{name: "as many as a video that states no season", seed: lettered, release: "Show.E01-E02.720p.HDTV.x264-OTHER"},
		{name: "another number with no season, in the video's release", seed: unseasoned, release: "Firefly.EP11.1080p.WEB-DL.DDP5.1.H.264-FLUX", want: [3]string{undetermined, undetermined, ""}},
		{name: "a group before the number", seed: plain, release: "[Group] S01E01"},
		{name: "more episodes than the video", seed: plain, release: "Show.S01E01E02.720p.HDTV.x264-OTHER", want: [3]string{different, different, different}},
		{name: "a folder of more episodes", seed: plain, release: "Show.S01E01.720p.HDTV.x264-OTHER", member: "Show.S01E01E02/en.srt", want: [3]string{different, different, different}},
		{name: "as many as the video's own release", seed: double, release: "Show.S01E01E02.720p.HDTV.x264-OTHER"},
		{name: "as many as the video's episodes", seed: twoItems, release: "Show.S01E01E02.720p.HDTV.x264-OTHER"},
	} {
		for i, verdict := range []string{"no reference", "unverified", "verified"} {
			t.Run(c.name+", "+verdict, func(t *testing.T) {
				inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
					cand := byID(c.release)
					payload := srtBytes
					if c.member != "" {
						payload = zipOf(t, c.member)
					}
					r.provider("p", "en").answer(nil, cand).serve(cand.Ref.Token(), nil, payload)
					inst := c.seed(r)
					res := alignedAs(t, [...]timing.Verdict{timing.Unverified, timing.Unverified, timing.Verified}[i])
					if i == 0 {
						res.Aligned.Outcome.Method = timing.MethodNone
					}
					r.script(res)
					r.mustRun(inst, statedb.Scan)
					in, _, err := r.db.Instance(t.Context(), inst)
					if err != nil {
						t.Fatal(err)
					}
					row := rowOf(t, r.history(in.Items[0]), "p", cand.Ref.Token())
					if row.Refusal != c.want[i] || row.Delivered != (c.want[i] == "") {
						t.Errorf("row %+v, want refusal %q", row, c.want[i])
					}
				})
			})
		}
	}
}

// TestFailedReadingTriedAgain: a file only the video can tell, when reading
// the video failed, is tried again after three days, and three times in all
// while it goes on failing; its site is not put off for it meanwhile.
func TestFailedReadingTriedAgain(t *testing.T) {
	t.Parallel()
	failed := alignedAs(t, timing.Unverified)
	failed.Aligned.Outcome.Method, failed.Err = timing.MethodNone, syncsched.ErrSyncFailed
	for _, c := range []struct {
		name    string
		works   int // the day the video can be read again, 0 for never
		days    []int
		refusal string
	}{
		{"read again on the second day", 2, []int{0, 3}, ""},
		{"never read", 0, []int{0, 3, 6}, search.RefusalReferenceUnread},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				cand := packCand("Firefly.S01E11.720p.HDTV.x264-OTHER")
				r.provider("p", "en").answer(nil, cand).serve(cand.Ref.Token(), nil, srtBytes)
				s := firefly14(true)
				inst := r.seedSeries(&s, fireflySerenity)
				in, _, err := r.db.Instance(t.Context(), inst)
				if err != nil {
					t.Fatal(err)
				}
				key := in.Items[0]
				var days []int
				for day := range 22 {
					answer := failed
					if c.works > 0 && day >= c.works {
						answer = alignedAs(t, timing.Verified)
					}
					r.script(answer)
					before := len(r.history(key))
					r.mustRun(inst, statedb.Scan)
					if len(r.history(key)) > before {
						days = append(days, day)
					}
					if day == 0 {
						if got := r.lastRefusal(key, "en", language.Standard); got != search.RefusalReferenceUnread {
							t.Errorf("the pair's reason is %q, want %q", got, search.RefusalReferenceUnread)
						}
					}
					time.Sleep(24 * time.Hour)
				}
				if !slices.Equal(days, c.days) {
					t.Errorf("fetched on days %v, want %v", days, c.days)
				}
				if last := r.history(key)[0]; last.Refusal != c.refusal || last.Delivered != (c.refusal == "") {
					t.Errorf("last row %+v, want refusal %q", last, c.refusal)
				}
			})
		})
	}
}

// TestSpanPackBareNumbers: in a pack named for several seasons a bare number
// needs its season stated, or its timing verified.
func TestSpanPackBareNumbers(t *testing.T) {
	t.Parallel()
	const rel = "Show.S01-S03.720p.HDTV.x264-OTHER"
	second := func(n int) mediasource.Item {
		it, at := episode(n), media.Numbering{Scheme: media.TVDB, Season: 2, Episode: n}
		it.Native, it.VideoPath = mediasource.NativeID(fmt.Sprintf("s2e%d", n)), fmt.Sprintf("Show/Show.S02E%02d.mkv", n)
		it.Numbering, it.SeriesNumbering = at, at
		return it
	}
	for _, c := range []struct {
		name, folder string
		verdict      timing.Verdict
		want         string
	}{
		{"no season", "", timing.Unverified, search.RefusalOrderUndetermined},
		{"no season, verified", "", timing.Verified, ""},
		{"its season's folder", "Season 2/", timing.Unverified, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				cand := packCand(rel)
				r.provider("p", "en").answer(nil, cand).serve(cand.Ref.Token(), nil, zipOf(t, c.folder+"01.srt", c.folder+"02.srt"))
				items := []mediasource.Item{second(1), second(2)}
				inst := r.seed(show, nil, items...)[0]
				r.script(alignedAs(t, c.verdict))
				r.mustRun(inst, statedb.Scan)
				if row := rowOf(t, r.history(keyOf(t, show, items[0])), "p", cand.Ref.Token()); row.Refusal != c.want {
					t.Errorf("row %+v, want refusal %q", row, c.want)
				}
			})
		})
	}
}
