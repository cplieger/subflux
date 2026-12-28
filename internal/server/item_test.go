package server_test

import (
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirespec"
)

const line = "1\n00:00:01,000 --> 00:00:02,000\nHello.\n"

func TestItemShowsWhatLiesBesideTheVideo(t *testing.T) {
	r := newRig(t)
	video, second := r.file("1.mkv", "video"), r.file("1 - 4K.mkv", "another")
	other := episode(1, second)
	other.Variant = "f2"
	r.report(sonarr, series("7", "Ex", 1), episode(1, video), other)
	key := keyOf(t, "tvdb-1-s01e01")
	rows, err := r.db.Copies(t.Context(), key)
	r.must(err)
	at := slices.IndexFunc(rows, func(c statedb.ItemRow) bool { return c.Item.VideoPath == video })
	inst, twin := rows[at].Inst, rows[1-at].Inst

	cues, err := timing.ParseCues([]byte(line))
	r.must(err)
	_, err = r.writer.Deliver(t.Context(), mediawrite.Delivery{
		Inst: inst, Tag: english(t), Target: english(t), Variant: language.Standard, Cues: cues, Timing: timing.Shift{Ms: 250}, Run: statedb.RunID{1}, Attempt: 1, Lock: true,
		Provenance: statedb.Provenance{Provider: "hdbits", Release: "Ex.S01E01", MatchedBy: rank.Hash, Fit: rank.Exact, Facts: rank.Facts{Hash: true}},
	})
	r.must(err)
	r.file("1.fr.srt", line)
	r.file("1.what.srt", line)
	r.must(r.db.PutEmbedded(t.Context(), inst, statedb.VideoProbe{
		Stamp: statedb.VideoStamp{Size: 5, MtimeNs: 1}, Length: 44 * time.Minute, Tracks: []statedb.EmbeddedTrack{{Codec: "pgs", Title: "Signs", Tag: english(t), Index: 2}, {Codec: "srt", Tag: english(t), Index: 3}},
	}))

	target := "/api/library/items/tvdb-1-s01e01?instance=" + inst.String()
	got := get[wirespec.ItemDoc](r, "library.item.get", target)
	if !got.Live || got.Unwritable || got.VideoName != "1.mkv" || got.LengthMs != 44*60*1000 || got.Root.Title != "Ex" || got.Item.Key != key || got.Item.Instance != inst {
		t.Errorf("the item: %+v", got)
	}
	if len(got.Copies) != 2 || !slices.Contains(got.Copies, wirespec.CopyDoc{Instance: inst, VideoName: "1.mkv", Path: video}) || !slices.Contains(got.Copies, wirespec.CopyDoc{Instance: twin, VideoName: "1 - 4K.mkv", Path: second}) {
		t.Errorf("its files: %+v, want both videos", got.Copies)
	}
	if want := []wirespec.TrackDoc{{Codec: "pgs", Title: "Signs", Tag: english(t), Index: 2, Ignored: true}, {Codec: "srt", Tag: english(t), Index: 3}}; !reflect.DeepEqual(got.Embedded, want) {
		t.Errorf("the tracks: %+v, want %+v", got.Embedded, want)
	}
	if !slices.Equal(got.Unparsed, []string{"1.what.srt"}) {
		t.Errorf("names nobody can read: %q", got.Unparsed)
	}
	files := map[wirespec.FileName]wirespec.FileDoc{}
	for _, f := range got.Files {
		files[f.Ref.Name] = f
	}
	ours, theirs := files["1.en.srt"], files["1.fr.srt"]
	if len(files) != 2 || !ours.Managed || !ours.Locked || ours.TagName != "English" || ours.Provenance == nil || ours.Provenance.Provider != "hdbits" ||
		ours.Timing == nil || ours.Timing.Kind != wirespec.TimingShift || *ours.Timing.Ms != 250 || ours.Ref.InstanceID != inst {
		t.Errorf("the subtitle of ours: %+v", ours)
	}
	if theirs.Managed || theirs.Locked || theirs.Provenance != nil || theirs.Timing != nil || theirs.TagName != "French" || theirs.Version == wirespec.FileTag(mediawrite.Expectation{}) {
		t.Errorf("the subtitle somebody put there: %+v, want it with a version to change it by", theirs)
	}

	if first := get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01"); first.Item.Instance != rows[0].Inst {
		t.Errorf("without a file named it answers %d, want the first, %d", first.Item.Instance, rows[0].Inst)
	}
	if other := get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01?instance="+twin.String()); other.VideoName != "1 - 4K.mkv" || len(other.Files) != 0 {
		t.Errorf("the other file: %+v", other)
	}
	if status, e := r.call("library.item.get", http.MethodGet, "/api/library/items/tvdb-1-s01e01?instance=99", "", nil); status != http.StatusNotFound || e.Code != "instance_unknown" {
		t.Errorf("a file that is not the item's: %d %s, want 404 instance_unknown", status, e.Code)
	}

	r.active = nil
	if idle := get[wirespec.ItemDoc](r, "library.item.get", target); idle.Live || idle.Files != nil || idle.Embedded != nil || idle.VideoName != "1.mkv" {
		t.Errorf("without settings in force: %+v", idle)
	}
}

func TestItemWithoutAVideo(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(2, ""))
	got := get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e02")
	if got.Live || got.VideoName != "" || got.Files != nil || len(got.Copies) != 0 || got.Item.Instance != 0 || got.Item.Title != "Episode 2" {
		t.Errorf("an episode that is not there yet: %+v", got)
	}
	if status, e := r.call("library.item.get", http.MethodGet, "/api/library/items/tvdb-1-s01e09", "", nil); status != http.StatusNotFound || e.Code != "item_unknown" {
		t.Errorf("an episode nobody lists: %d %s, want 404 item_unknown", status, e.Code)
	}
}

func TestItemSaysWhyItsFilesAreUnread(t *testing.T) {
	r := newRig(t)
	empty := t.TempDir() // counts as a share that is not mounted
	for what, c := range map[string]struct {
		video string
		roots []string
		want  wirespec.Unread
	}{
		"the video has gone":          {filepath.Join(r.media, "1.mkv"), []string{r.media}, wirespec.UnreadVideoGone},
		"its folder has gone":         {filepath.Join(r.media, "gone", "1.mkv"), []string{r.media}, wirespec.UnreadVideoGone},
		"no media folder contains it": {"/elsewhere/1.mkv", []string{r.media}, wirespec.UnreadOutsideRoot},
		"its share is not mounted":    {filepath.Join(empty, "1.mkv"), []string{r.media, empty}, wirespec.UnreadRootUnavailable},
	} {
		t.Run(what, func(t *testing.T) {
			r := newRig(t, c.roots...)
			r.report(sonarr, series("7", "Ex", 1), episode(1, c.video))
			got := get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01")
			if got.Unread != c.want || !got.Live || got.Files != nil || got.Item.Title != "Episode 1" || got.VideoName != "1.mkv" {
				t.Errorf("unread %v, want %v, with the rest of the item: %+v", got.Unread, c.want, got)
			}
		})
	}
}

// TestItemSaysThatNobodyLookedInside: no tracks inside a video is another thing
// than a video nobody has looked into.
func TestItemSaysThatNobodyLookedInside(t *testing.T) {
	r := newRig(t)
	inst := r.beside()
	inside := func() []wirespec.TrackDoc {
		return get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01").Embedded
	}
	if got := inside(); got != nil {
		t.Errorf("before anybody looked: %+v, want null", got)
	}
	r.must(r.db.PutEmbedded(t.Context(), inst, statedb.VideoProbe{}))
	if got := inside(); got != nil {
		t.Errorf("after a look that failed: %+v, want null", got)
	}
	r.must(r.db.PutEmbedded(t.Context(), inst, statedb.VideoProbe{Stamp: statedb.VideoStamp{Size: 5, MtimeNs: 1}}))
	if got := inside(); got == nil || len(got) != 0 {
		t.Errorf("with nothing inside: %+v, want an empty list", got)
	}
}

func TestLabels(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(1, r.file("1.mkv", "video")))
	rows, err := r.db.Copies(t.Context(), keyOf(t, "tvdb-1-s01e01"))
	r.must(err)
	target := "/api/instances/" + rows[0].Inst.String() + "/labels"
	want := wirespec.LabelsDoc{Servers: []wirespec.ServerLabelsDoc{
		{Server: "plex", Labels: []wirespec.LabelDoc{{File: "1.en.srt", LanguageTag: "en", Display: "English (SRT)"}}}, {Server: "jellyfin", Labels: []wirespec.LabelDoc{}, NotHeld: true},
	}}
	if got := get[wirespec.LabelsDoc](r, "instances.labels", target); !reflect.DeepEqual(got, want) {
		t.Errorf("the labels: %+v, want %+v", got, want)
	}
	if status, e := r.call("instances.labels", http.MethodGet, "/api/instances/99/labels", "", nil); status != http.StatusNotFound || e.Code != "instance_unknown" {
		t.Errorf("a video that is not there: %d %s, want 404 instance_unknown", status, e.Code)
	}
	r.active = nil
	if status, e := r.call("instances.labels", http.MethodGet, target, "", nil); status != http.StatusServiceUnavailable || e.Code != "not_configured" {
		t.Errorf("without settings in force: %d %s, want 503 not_configured", status, e.Code)
	}
}
