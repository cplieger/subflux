package search_test

import (
	"path/filepath"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
)

// discs seeds a series of three aired episodes, Ashes, Bridges and Castles, which its source
// shows in the DVD order: Prologue, which the aired list lacks, then Ashes and Bridges. It
// answers their videos, and Prologue's key. Prologue is in the video called in.
func (r *rig) discs(in string) ([]statedb.InstanceID, media.Key) {
	r.t.Helper()
	root := firefly
	root.Title, root.Native.ID, root.External = "Embers", "embers", media.ExternalIDs{TVDB: 4242}
	at := func(e int) media.Numbering { return media.Numbering{Scheme: media.TVDB, Season: 1, Episode: e} }
	item := func(id, title string, n media.Numbering, own int) mediasource.Item {
		return mediasource.Item{
			Native: mediasource.NativeID(id), Title: title, VideoPath: filepath.Join("Embers", id+".mkv"), ReleaseName: "Embers." + title + ".1080p.BluRay.x264-DISC",
			Numbering: n, SeriesNumbering: at(own),
		}
	}
	byID, ok := media.ByID(media.TVDB, 900_001)
	if !ok {
		r.t.Fatal("no key for the episode's own id")
	}
	a, b, c := item("a", "Ashes", at(1), 2), item("b", "Bridges", at(2), 3), item("c", "Castles", at(3), 0)
	p := item("p", "Prologue", byID, 1)
	p.VideoPath = filepath.Join("Embers", in+".mkv")
	ev := airedReading([]mediasource.Item{a, b, c}, map[string][]media.Numbering{"dvd": {at(2), at(3)}})
	ev.Catalogue.Orders[0].Places = append(ev.Catalogue.Orders[0].Places, mediasource.Place{})
	ev.Catalogue.Orders[0].Extra = []mediasource.ExtraPlace{{Season: 1, Episode: 1}}
	r.readings[evidenceKey{src: "sonarr", root: root.Native}] = &ev
	return r.seed(root, textTrack, p, a, b), keyOf(r.t, root, p)
}

// TestForeignEpisodeByHand: an episode only the DVD order has is asked for under its number
// there. What a site lists under that number in the aired order is another episode, so it is
// shown as unconfirmed, and a person can still take it.
func TestForeignEpisodeByHand(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		c := packCand("Embers.S01E01.720p.HDTV.x264-OTHER")
		c.Covers = []media.Numbering{{Scheme: media.TVDB, Season: 1, Episode: 1}}
		p := r.provider("p", "en").answer(nil, c).serve(c.Ref.Token(), nil, zipOf(t, "Embers.S01E01.srt"))
		insts, key := r.discs("p")
		e := r.engine()
		got := r.candidates(e, insts[0], "en")
		if q := p.lastQuery(); q.Numbering != c.Covers[0] || !q.Foreign {
			t.Errorf("the site is asked for %+v, foreign %v; want the number on the disc, and that it is foreign", q.Numbering, q.Foreign)
		}
		if len(got.Candidates) != 1 || got.Candidates[0].Automatic || got.Candidates[0].WhyNot != search.IdentityUnconfirmed {
			t.Fatalf("%+v, want the result shown as unconfirmed", got.Candidates)
		}
		r.script(alignedAs(t, timing.Verified))
		if j := r.downloaded(e, got.Candidates[0].Handle, language.Standard); j.Outcome != status.Succeeded {
			t.Fatalf("job %+v, want it saved", j)
		}
		if rows := r.history(key); len(rows) != 1 || !rows[0].Delivered {
			t.Errorf("the history of %s is %+v, want the download", key, rows)
		}
	})
}

// TestForeignEpisodeByItself: a scan takes a name with the episode's own title. A number
// alone, which is another episode's in the aired order, has to be verified, and so has a file
// of a season pack.
func TestForeignEpisodeByItself(t *testing.T) {
	t.Parallel()
	aired := []string{"Embers.S01E01.srt", "Embers.S01E02.srt", "Embers.S01E03.srt"}
	for name, c := range map[string]struct {
		release string
		pack    []string
		verdict timing.Verdict
		saved   bool
	}{
		"its title":                      {"Embers.S01E01.Prologue.720p.HDTV.x264-OTHER", nil, timing.Unverified, true},
		"another's number, not verified": {"Embers.S01E01.720p.HDTV.x264-OTHER", nil, timing.Unverified, false},
		"another's number, verified":     {"Embers.S01E01.720p.HDTV.x264-OTHER", nil, timing.Verified, true},
		"another's title":                {"Embers.S01E01.Ashes.720p.HDTV.x264-OTHER", nil, timing.Verified, false},
		"a pack, not verified":           {"Embers.S01.720p.HDTV.x264-OTHER", aired, timing.Unverified, false},
		"a pack, verified":               {"Embers.S01.720p.HDTV.x264-OTHER", aired, timing.Verified, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inRig(t, "en", func(t *testing.T, r *rig) {
				payload := srtBytes
				if c.pack != nil {
					payload = zipOf(t, c.pack...)
				}
				cand := provider.Candidate{Ref: provider.NewRef("a"), Lang: mustTag("en"), Release: c.release, MatchedBy: rank.ID, MatchedID: media.TVDB}
				r.provider("p", "en").answer(nil, cand).serve("a", nil, payload)
				insts, _ := r.discs("p")
				r.timing = timing.Config{Sync: true}
				res := alignedAs(t, c.verdict)
				r.script(res, res, res)
				r.mustRun(insts[0], statedb.Scan)
				if got := r.subtitles(insts[0]); (len(got) == 1) != c.saved {
					t.Errorf("saved %q, want saved %v", got, c.saved)
				}
			})
		})
	}
}

// TestBesideAForeignEpisode: Ashes is found as if Prologue were not there: with Prologue in the
// same video, and in a pack of the aired order that holds as many episodes of it as the source
// lists. A pack as long as the DVD's season may be one of the aired order, so its numbers
// have to be verified.
func TestBesideAForeignEpisode(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		in, release string
		pack        []string
		verdict     timing.Verdict
		saved       bool
	}{
		"both in one video":               {"a", "Embers.S01E01.Ashes.720p.HDTV.x264-OTHER", nil, timing.Unverified, true},
		"both, by Prologue's title alone": {"a", "Embers.S01E01.Prologue.720p.HDTV.x264-OTHER", nil, timing.Unverified, false},
		"a pack of the aired order":       {"p", "Embers.S01.720p.HDTV.x264-OTHER", []string{"Embers.S01E01.srt", "Embers.S01E02.srt"}, timing.Unverified, true},
		"a pack with titles":              {"p", "Embers.S01.720p.BluRay.x264-OTHER", []string{"Embers.S01E01.Prologue.srt", "Embers.S01E02.Ashes.srt", "Embers.S01E03.Bridges.srt"}, timing.Unverified, true},
		"a pack of numbers, not verified": {"p", "Embers.S01.720p.BluRay.x264-OTHER", []string{"Embers.S01E01.srt", "Embers.S01E02.srt", "Embers.S01E03.srt"}, timing.Unverified, false},
		"a pack of numbers, verified":     {"p", "Embers.S01.720p.BluRay.x264-OTHER", []string{"Embers.S01E01.srt", "Embers.S01E02.srt", "Embers.S01E03.srt"}, timing.Verified, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inRig(t, "en", func(t *testing.T, r *rig) {
				payload := srtBytes
				if c.pack != nil {
					payload = zipOf(t, c.pack...)
				}
				cand := provider.Candidate{Ref: provider.NewRef("a"), Lang: mustTag("en"), Release: c.release, MatchedBy: rank.ID, MatchedID: media.TVDB}
				r.provider("p", "en").answer(nil, cand).serve("a", nil, payload)
				insts, _ := r.discs(c.in)
				ashes := insts[0]
				if c.in == "p" {
					ashes = insts[1]
				}
				r.timing = timing.Config{Sync: true}
				res := alignedAs(t, c.verdict)
				r.script(res, res, res)
				r.mustRun(ashes, statedb.Scan)
				if got := r.subtitles(ashes); (len(got) == 1) != c.saved {
					t.Errorf("saved %q, want saved %v", got, c.saved)
				}
			})
		})
	}
}

// TestUploadForAForeignEpisode: a person's own file for the half that only the DVD order has
// is taken out of its archive by the name of that half.
func TestUploadForAForeignEpisode(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		insts, key := r.discs("b")
		r.script(alignedAs(t, timing.Verified))
		if j := r.uploaded(r.engine(), insts[0], uploadOf(key, "a.zip", zipOf(t, "Embers.S01E01.Prologue.srt"))); j.Outcome != status.Succeeded {
			t.Errorf("job %+v, want it saved", j)
		}
	})
}

// TestForeignEpisodesAreNoSeason: what a site lacks for three episodes kept by their ids says
// nothing of a fourth, which can be of any season.
func TestForeignEpisodesAreNoSeason(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		for i := range 4 {
			it := episode(i + 1)
			it.SeriesNumbering.Season = i + 1
			n, ok := media.ByID(media.TVDB, uint64(900_001+i))
			if !ok {
				t.Fatal("no key for the episode's own id")
			}
			it.Numbering = n
			r.pick(r.seed(show, nil, it)[0], statedb.Scan)
			if got := p.calls(); got != i+1 {
				t.Errorf("after episode %d the site was asked %d times, want once for each", i+1, got)
			}
		}
	})
}
