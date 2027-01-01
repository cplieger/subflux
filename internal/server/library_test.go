package server_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/httpwire/httpwiretest"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirespec"
)

func TestLibraryAnswersWhatTheStoreHolds(t *testing.T) {
	r := newRig(t)
	x := series("7", "Ex", 1)
	x.AltTitles = []string{"X"}
	r.report(sonarr, x, episode(1, "/tv/ex/1.mkv"), episode(2, ""))
	film := mediasource.Root{Native: mediasource.NativeRef{ID: "1", Kind: media.Movie}, Title: "Film", External: media.ExternalIDs{TMDB: 603}, Scheme: media.TMDB}
	r.report(radarr, film, mediasource.Item{Native: "1", Variant: "f", VideoPath: "/m/film.mkv", Title: "Film"})
	key := keyOf(t, "tvdb-1-s01e01")
	row, _, err := statedbtest.ItemRow(t.Context(), r.db, key)
	r.must(err)
	r.must(r.db.NoteRefusal(t.Context(), row.Inst, english(t), language.Standard, "no_candidate"))

	want := wirespec.RootDoc{
		Key: key.Root(), Kind: media.Episode, Source: sonarr, Title: "Ex", Year: 2020, Link: "https://sonarr.example/series/7", AltTitles: []string{"X"},
		External: wirespec.ExternalIDsDoc{TVDB: 1}, TagLabels: []string{}, Counts: []wirespec.CoverageCountDoc{{Target: english(t), TargetName: "English", Variant: language.Standard, Items: 1, Missing: 1, Unknown: 1}},
		Order: &wirespec.OrderDoc{},
	}
	roots := get[wirespec.RootPage](r, "library.roots", "/api/library/roots")
	if roots.Total != 2 || len(roots.Items) != 2 || roots.Items[1].Title != "Film" || !reflect.DeepEqual(roots.Items[0], want) {
		t.Errorf("the titles: %+v, want the film and\n%+v", roots, want)
	}
	if got := get[wirespec.RootDoc](r, "library.root.get", "/api/library/roots/tvdb-1"); !reflect.DeepEqual(got, want) {
		t.Errorf("the series by itself: %+v, want\n%+v", got, want)
	}

	items := get[httpwire.List[wirespec.ItemRowDoc]](r, "library.items", "/api/library/roots/tvdb-1/items")
	numbered := func(e wirespec.Count) *wirespec.NumberingDoc {
		return &wirespec.NumberingDoc{Scheme: media.TVDB, Season: 1, Episode: e}
	}
	missing := wirespec.CoverageDoc{Target: english(t), TargetName: "English", Variant: language.Standard, Coverage: statedb.Missing}
	refused := missing
	refused.LastRefusal = search.NoCandidate
	wantItems := []wirespec.ItemRowDoc{
		{Key: key, Title: "Episode 1", Numbering: numbered(1), AirDate: "2020-01-02", Instance: row.Inst, Coverage: []wirespec.CoverageDoc{refused}},
		{Key: keyOf(t, "tvdb-1-s01e02"), Title: "Episode 2", Numbering: numbered(2), AirDate: "2020-01-02", Coverage: []wirespec.CoverageDoc{missing}},
	}
	if items.Total != 2 || !reflect.DeepEqual(items.Items, wantItems) {
		t.Errorf("the episodes: %+v, want\n%+v", items, wantItems)
	}
}

// TestOtherOrder: a series says which order its source shows it in, an episode how the source
// numbers it, and one that only this order has is found under its season there.
func TestOtherOrder(t *testing.T) {
	r := newRig(t)
	show := series("7", "Ex", 1)
	show.Order = mediasource.Order{ID: "dvd", Label: "DVD Order", Catalogue: "dvd"}
	moved, extra := episode(2, "/tv/b.mkv"), episode(9, "/tv/c.mkv")
	moved.SeriesNumbering.Episode = 1
	extra.Numbering, _ = media.ByID(media.TVDB, 900_001)
	next := episode(3, "/tv/d.mkv")
	next.Numbering.Season, next.SeriesNumbering.Season = 2, 2 // between the two of season 1
	r.report(sonarr, show, moved, extra, next)
	if got := get[wirespec.RootDoc](r, "library.root.get", "/api/library/roots/tvdb-1").Order; got == nil || *got != (wirespec.OrderDoc{ID: "dvd", Label: "DVD Order"}) {
		t.Errorf("the order is %+v, want the DVD order", got)
	}
	numbered := func(e wirespec.Count) *wirespec.NumberingDoc {
		return &wirespec.NumberingDoc{Scheme: media.TVDB, Season: 1, Episode: e}
	}
	items := get[httpwire.List[wirespec.ItemRowDoc]](r, "library.items", "/api/library/roots/tvdb-1/items?season=1").Items
	if len(items) != 2 || !reflect.DeepEqual(items[0].Numbering, numbered(2)) || !reflect.DeepEqual(items[0].SourceNumbering, numbered(1)) ||
		items[1].Numbering != nil || !reflect.DeepEqual(items[1].SourceNumbering, numbered(9)) {
		t.Errorf("season 1 is %+v, want the moved episode with both numbers and the other with its own", items)
	}
	if got := get[wirespec.LackingDoc](r, "library.lacking", "/api/library/roots/tvdb-1/lacking?season=1"); got.Videos != 2 {
		t.Errorf("%d videos of season 1 lack a subtitle, want both", got.Videos)
	}
}

// TestNotifyAgain: whoever hears of a written subtitle hears of its video once more.
func TestNotifyAgain(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(1, "/tv/a.mkv"))
	inst := get[httpwire.List[wirespec.ItemRowDoc]](r, "library.items", "/api/library/roots/tvdb-1/items").Items[0].Instance
	told := make(chan string, 1)
	t.Cleanup(r.db.OnWritten(func(roots []media.RootKey, videos []string) { told <- fmt.Sprint(roots, videos) }))
	if status, e := r.call("instances.notify", http.MethodPost, fmt.Sprintf("/api/instances/%d/notify", inst), "", nil); status != http.StatusNoContent {
		t.Fatalf("%d %s", status, e.Code)
	}
	if got := <-told; got != "[tvdb-1] [/tv/a.mkv]" {
		t.Errorf("told of %s, want the video and its series", got)
	}
	if status, e := r.call("instances.notify", http.MethodPost, "/api/instances/99/notify", "", nil); status != http.StatusNotFound || e.Code != "instance_unknown" {
		t.Errorf("a video nobody has: %d %s", status, e.Code)
	}
}

func TestFindTitles(t *testing.T) {
	r := newRig(t)
	ex := series("7", "Exposé", 1)
	r.report(sonarr, ex, episode(1, "/tv/1.mkv"))
	r.report(sonarr, series("8", "Why", 2), episode(1, "/tv/2.mkv"))
	r.report(radarr, mediasource.Root{Native: mediasource.NativeRef{ID: "1", Kind: media.Movie}, Title: "Film", External: media.ExternalIDs{TMDB: 603}, Scheme: media.TMDB}, mediasource.Item{Native: "1", Variant: "f", VideoPath: "/m/film.mkv", Title: "Film"})
	for query, want := range map[string][]string{
		"q=EXPO": {"Exposé"}, "q=expose+xyz": nil, "sort=-title": {"Why", "Film", "Exposé"}, "sort=-missing": {"Exposé", "Film", "Why"}, "kind=movie": {"Film"}, "status=missing&target=en&kind=episode": {"Exposé", "Why"}, "status=locked": nil, "sort=missing": {"Exposé", "Film", "Why"}, "q=y&kind=movie": nil,
	} {
		var got []string
		for _, d := range get[wirespec.RootPage](r, "library.roots", "/api/library/roots?"+query).Items {
			got = append(got, d.Title)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s finds %q, want %q", query, got, want)
		}
	}
	got := get[wirespec.RootPage](r, "library.roots", "/api/library/roots?kind=movie&counts=true&limit=1")
	var want httpwire.Counted
	want.Count("kind", map[string]int64{"episode": 2, "movie": 1})
	want.Count("status", map[string]int64{"missing": 1, "substitute": 0, "locked": 0})
	if !reflect.DeepEqual(got.Counts, want.Counts) || got.MissingSubtitles == nil || *got.MissingSubtitles != 1 {
		t.Errorf("the counts: %+v and %v subtitles, want %+v and 1", got.Counts, got.MissingSubtitles, want.Counts)
	}
	if status, e := r.call("library.roots", http.MethodGet, "/api/library/roots?sort=size", "", nil); status != http.StatusBadRequest || e.Code != "bad_query" {
		t.Errorf("an order nobody knows: %d %s, want 400 bad_query", status, e.Code)
	}
}

func TestListsTurnTheirPages(t *testing.T) {
	r := newRig(t)
	var eps []mediasource.Item
	for e := range 5 {
		eps = append(eps, episode(e+1, fmt.Sprintf("/tv/%d.mkv", e+1)))
	}
	r.report(sonarr, series("7", "Ex", 1), eps...)
	const target = "/api/library/roots/tvdb-1/items?limit=2"
	at := func(cursor string) httpwire.List[wirespec.ItemRowDoc] {
		return get[httpwire.List[wirespec.ItemRowDoc]](r, "library.items", target+"&cursor="+url.QueryEscape(cursor))
	}
	first := get[httpwire.List[wirespec.ItemRowDoc]](r, "library.items", target)
	second := at(first.NextCursor)
	last := at(second.NextCursor)
	for i, c := range []struct {
		page       httpwire.List[wirespec.ItemRowDoc]
		items      int
		prev, next bool
	}{{first, 2, false, true}, {second, 2, true, true}, {last, 1, true, false}} {
		if c.page.Offset != int64(2*i) || c.page.Total != 5 || len(c.page.Items) != c.items || (c.page.PrevCursor != "") != c.prev || (c.page.NextCursor != "") != c.next {
			t.Errorf("page %d: %+v", i+1, c.page)
		}
	}
	if back := at(last.PrevCursor); !reflect.DeepEqual(back.Items, second.Items) || back.Offset != 2 {
		t.Errorf("back from the last page: %+v, want the second", back)
	}
	r.report(sonarr, series("7", "Ex", 1), eps[:4]...)
	if end := at(second.NextCursor); len(end.Items) != 2 || end.Offset != 2 || end.Total != 4 || end.NextCursor != "" || end.PrevCursor == "" {
		t.Errorf("after the last episode left: %+v, want the last page there is", end)
	}
	other := target + "&cursor=" + url.QueryEscape(first.NextCursor)
	r.report(sonarr, series("8", "Why", 2), episode(1, "/tv/w.mkv"))
	if status, e := r.call("library.items", http.MethodGet, "/api/library/roots/tvdb-2/items"+other[len("/api/library/roots/tvdb-1/items"):], "", nil); status != http.StatusBadRequest || e.Code != "cursor_invalid" {
		t.Errorf("a place in another series: %d %s, want 400 cursor_invalid", status, e.Code)
	}
}

// TestTitleWithLanguagesOfItsOwn: a person sets them for one series, sees that they
// decide, and gives the series back to the rules.
func TestTitleWithLanguagesOfItsOwn(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(1, "/tv/ex/1.mkv"))
	r.report(sonarr, series("8", "Why", 2), episode(1, "/tv/why/1.mkv"))
	const at = "/api/library/roots/tvdb-1/"
	type answer struct {
		WantedBy language.WantedBy
		Own      []string // nil: the rules decide
		Lacks    []string
		Other    []string // what the other series lacks
	}
	lacks := func(root string) (tags []string) {
		for _, c := range get[wirespec.RootDoc](r, "library.root.get", "/api/library/roots/"+root).Counts {
			tags = append(tags, c.Target.String())
		}
		return tags
	}
	check := func(step string, want answer) {
		t.Helper()
		doc := get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01")
		got := answer{WantedBy: doc.WantedBy, Lacks: lacks("tvdb-1"), Other: lacks("tvdb-2")}
		if doc.Root.OwnLanguages != nil {
			got.Own = []string{}
			for _, w := range doc.Root.OwnLanguages {
				got.Own = append(got.Own, w.Tag.String())
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", step, got, want)
		}
	}
	save := func(body string) (int, httpwire.Envelope) {
		return r.call("library.set_languages", http.MethodPost, at+"set-languages", body, nil)
	}
	en := []string{"en"}
	check("before", answer{WantedBy: language.WantedByDefault, Lacks: en, Other: en})

	if status, e := save(`{"languages":[{"tag":"fr","variants":["standard"],"hi_counts":true}]}`); status != http.StatusOK {
		t.Fatalf("French = %d %+v", status, e)
	}
	check("French", answer{WantedBy: language.WantedByTitle, Own: []string{"fr"}, Lacks: []string{"fr"}, Other: en})
	if status, e := save(`{"languages":[]}`); status != http.StatusOK {
		t.Fatalf("none = %d %+v", status, e)
	}
	check("none", answer{WantedBy: language.WantedByTitle, Own: []string{}, Other: en})

	for _, nothing := range []string{`{}`, `{"languages":null}`} {
		if status, e := save(nothing); status != http.StatusBadRequest || e.Code != httpwire.CodeInvalidBody {
			t.Errorf("%s = %d %+v, want invalid_body", nothing, status, e)
		}
	}
	twice := `{"tag":"fr","variants":["standard"],"hi_counts":true}`
	if status, e := save(`{"languages":[` + twice + `,` + twice + `]}`); status != http.StatusBadRequest || e.Code != httpwire.CodeInvalidBody || len(e.Fields) != 1 || e.Fields[0].Path != "languages[1].tag" {
		t.Errorf("one language twice = %d %+v, want invalid_body at languages[1].tag", status, e)
	}
	if status, e := r.call("library.reset_languages", http.MethodPost, at+"reset-languages", "", nil); status != http.StatusNoContent {
		t.Fatalf("back to the rules = %d %+v", status, e)
	}
	check("back", answer{WantedBy: language.WantedByDefault, Lacks: en, Other: en})
}

// TestTitleWithATag: a title shows its tags, and that the rule for one of them decides.
func TestTitleWithATag(t *testing.T) {
	r := newRig(t)
	rules := language.Settings{Default: []language.Wanted{}, Tagged: []language.TagRule{{
		Label: "Kids", Targets: []language.Wanted{{Tag: english(t), Variants: []language.Variant{language.HI}, HICounts: true}},
	}}}
	r.must(r.db.Activate(t.Context(), statedb.Activation{Languages: language.NewPolicy(&rules)}))
	x := series("7", "Ex", 1)
	x.Labels = []string{"4k", "kids"}
	r.report(sonarr, x, episode(1, "/tv/ex/1.mkv"))
	doc := get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01")
	if c := doc.Item.Coverage; doc.WantedBy != language.WantedByTag || !slices.Equal(doc.Root.TagLabels, x.Labels) || len(c) != 1 || c[0].Variant != language.HI {
		t.Errorf("wanted by %v with the tags %q: %+v, want one for the deaf by its tag", doc.WantedBy, doc.Root.TagLabels, c)
	}
}

func TestUnknownTitle(t *testing.T) {
	r := newRig(t)
	for row, body := range map[string]string{"library.set_languages": `{"languages":[]}`, "library.reset_languages": ""} {
		target := "/api/library/roots/tvdb-9/" + strings.ReplaceAll(strings.TrimPrefix(row, "library."), "_", "-")
		if status, e := r.call(row, http.MethodPost, target, body, nil); status != http.StatusNotFound || e.Code != "root_unknown" {
			t.Errorf("%s = %d %s, want 404 root_unknown", target, status, e.Code)
		}
	}
	for row, target := range map[string]string{"library.root.get": "/api/library/roots/tvdb-9", "library.items": "/api/library/roots/tvdb-9/items"} {
		if status, e := r.call(row, http.MethodGet, target, "", nil); status != http.StatusNotFound || e.Code != "root_unknown" {
			t.Errorf("%s = %d %s, want 404 root_unknown", target, status, e.Code)
		}
	}
}

// TestPoster: a picture comes from the source once and from subflux's own copy after
// that, and is another one when another install stands behind the source.
func TestPoster(t *testing.T) {
	r := newRig(t)
	show := series("7", "Ex", 1)
	r.library.Put(sourcetest.LibRoot{Root: show})
	_, err := r.db.ConfirmScope(t.Context(), sonarr, 0, "an install")
	r.must(err)
	r.report(sonarr, show, episode(1, r.media+"/1.mkv"))
	r.report(sonarr, series("8", "No picture", 2), episode(1, r.media+"/2.mkv"))
	get := func(target string, header ...string) *httptest.ResponseRecorder {
		t.Helper()
		req := func() *http.Request { return request(t, http.MethodGet, target, "", header...) }
		rec := httptest.NewRecorder()
		r.api.ServeHTTP(rec, req())
		httpwiretest.Contract(t, r.api, []httpwiretest.Case{{Row: "library.poster", Request: req()}})
		return rec
	}
	const at = "/api/library/roots/tvdb-1/poster"
	first := get(at)
	if first.Code != http.StatusOK || first.Header().Get("Content-Type") != "image/jpeg" || !strings.HasSuffix(first.Body.String(), "poster:7") {
		t.Fatalf("the picture: %d %s %q", first.Code, first.Header().Get("Content-Type"), first.Body)
	}
	if wide := get(at + "?wide=true"); wide.Code != http.StatusOK || !strings.HasSuffix(wide.Body.String(), "wide:7") {
		t.Errorf("the wide picture: %d %q", wide.Code, wide.Body)
	}
	r.source.Fail("Poster", &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errors.New("nobody may ask the source again")})
	if again := get(at, "If-None-Match", first.Header().Get("ETag")); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Errorf("an unchanged picture: %d with %d bytes, want 304 with none", again.Code, again.Body.Len())
	}
	_, err = r.db.ConfirmScope(t.Context(), sonarr, 0, "another install")
	r.must(err)
	r.source.Fail("Poster", nil)
	if doubtful := get(at); doubtful.Code != http.StatusServiceUnavailable {
		t.Errorf("while nobody knows the number in another install: %d, want no picture", doubtful.Code)
	}
	r.source.Fail("Poster", &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errors.New("it is asked")})
	r.report(sonarr, show, episode(1, r.media+"/1.mkv"))
	if other := get(at); other.Code != http.StatusServiceUnavailable {
		t.Errorf("under the same number in another install: %d, want that one asked and not the old copy", other.Code)
	}
	r.source.Fail("Poster", nil)
	r.report(sonarr, series("8", "No picture", 2), episode(1, r.media+"/2.mkv"))
	for target, want := range map[string]string{"/api/library/roots/tvdb-2/poster": "image_not_found", "/api/library/roots/tvdb-9/poster": "root_unknown"} {
		rec := get(target)
		if e, err := httpwire.DecodeEnvelope(rec.Body.Bytes()); err != nil || rec.Code != http.StatusNotFound || string(e.Code) != want {
			t.Errorf("%s = %d %s, want 404 %s", target, rec.Code, rec.Body, want)
		}
	}
}

func TestUnidentifiedSaysWhy(t *testing.T) {
	r := newRig(t)
	nameless := series("1", "Nameless", 0)
	nameless.Scheme, nameless.Unidentified = media.None, mediasource.ReasonNoID
	e := episode(3, "/tv/n.mkv")
	e.Numbering, e.SeriesNumbering.Scheme = media.Numbering{}, media.None
	r.report(sonarr, nameless, e)
	r.report(sonarr, series("2", "Twin", 7), episode(1, "/tv/a.mkv"))
	r.report(sonarr, series("3", "Double", 7), episode(1, "/tv/b.mkv"))
	got := get[httpwire.List[wirespec.UnidentifiedDoc]](r, "library.unidentified", "/api/library/unidentified").Items
	doc := func(native, title string, n wirespec.NumberingDoc, item string, reason mediasource.Reason, others ...wirespec.ClaimantDoc) wirespec.UnidentifiedDoc {
		return wirespec.UnidentifiedDoc{
			Source: sonarr, Kind: media.Episode, Title: title, Year: 2020, Link: "https://sonarr.example/series/" + native, ItemTitle: item, Numbering: &n, Reason: reason, Others: append([]wirespec.ClaimantDoc{}, others...),
		}
	}
	one := wirespec.NumberingDoc{Scheme: media.TVDB, Season: 1, Episode: 1}
	want := []wirespec.UnidentifiedDoc{
		doc("1", "Nameless", wirespec.NumberingDoc{Scheme: media.None, Season: 1, Episode: 3}, "Episode 3", mediasource.ReasonNoID),
		doc("2", "Twin", one, "Episode 1", mediasource.ReasonConflict, wirespec.ClaimantDoc{Source: sonarr, Title: "Double"}),
		doc("3", "Double", one, "Episode 1", mediasource.ReasonConflict, wirespec.ClaimantDoc{Source: sonarr, Title: "Twin"}),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("not placed\n%+v, want\n%+v", got, want)
	}
}

func TestHistoryOfATitleOrAnItem(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(1, "/tv/1.mkv"), episode(2, "/tv/2.mkv"))
	for i, k := range []string{"tvdb-1-s01e01", "tvdb-1-s01e02", "tvdb-1-s01e01"} {
		r.must(r.db.RecordAttempts(t.Context(), []statedb.Download{{Target: english(t), Variant: language.Standard, Items: []media.Key{keyOf(t, k)}, Attempt: i + 1, Refusal: "fetch_failed", Run: statedb.RunID{1}}}))
	}
	for target, want := range map[string][]wirespec.Count{
		"/api/history": {3, 2, 1}, "/api/history?root=tvdb-1": {3, 2, 1}, "/api/history?item=tvdb-1-s01e01": {3, 1}, "/api/history?root=tvdb-2": nil,
		"/api/history?root=tvdb-1&item=tvdb-1-s01e01": {3, 1}, "/api/history?root=tvdb-2&item=tvdb-1-s01e01": nil,
		"/api/history?q=ex&kind=episode&target=en&result=refused": {3, 2, 1}, "/api/history?q=other": nil, "/api/history?kind=movie": nil,
		"/api/history?target=fr": nil, "/api/history?result=delivered": nil, "/api/history?site=hdbits": nil,
	} {
		var got []wirespec.Count
		for _, h := range get[httpwire.List[wirespec.HistoryDoc]](r, "history.list", target).Items {
			got = append(got, h.Attempt)
			if h.Refusal != "fetch_failed" || h.Delivered || h.Target != english(t) || h.Run != (wirespec.Hex16{1}) {
				t.Errorf("%s: %+v", target, h)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s answers the tries %v, want %v", target, got, want)
		}
	}

	k := keyOf(t, "tvdb-1-s01e01")
	timed := timing.Outcome{Confidence: 0.9, OffsetMs: -120, Decision: timing.Decision{Action: timing.ActionReference}, Method: timing.MethodReference, Verdict: timing.Verified}
	graded := statedb.Provenance{Provider: "hdbits", Release: "Ex.S01E01", MatchedBy: rank.Hash, Fit: rank.Exact, Facts: rank.Facts{Hash: true, Source: rank.Same}, Timing: timed}
	uploaded := statedb.Provenance{Manual: true, Uploaded: true, Release: "mine.srt"}
	r.must(r.db.RecordAttempts(t.Context(), []statedb.Download{{Target: english(t), Variant: language.Standard, Items: []media.Key{k}, Provenance: graded}, {Target: english(t), Variant: language.Standard, Items: []media.Key{k}, Provenance: uploaded}}))
	newest := get[httpwire.List[wirespec.HistoryDoc]](r, "history.list", "/api/history?limit=2").Items
	if got, want := newest[0].Provenance, (wirespec.ProvenanceDoc{Manual: true, Uploaded: true, Release: "mine.srt", Facts: wirespec.FactsDoc{}}); !reflect.DeepEqual(got, want) {
		t.Errorf("an upload: %+v, want %+v", got, want)
	}
	if got, want := newest[1].Provenance, (wirespec.ProvenanceDoc{
		Provider: "hdbits", Release: "Ex.S01E01", MatchedBy: rank.Hash, Fit: rank.Exact, Facts: wirespec.FactsDoc{Hash: true, Source: rank.Same},
		Timing: &wirespec.OutcomeDoc{Confidence: 0.9, OffsetMs: -120, Decision: &wirespec.DecisionDoc{Action: timing.ActionReference}, Method: timing.MethodReference, Verdict: timing.Verified},
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("a graded download: %+v, want %+v", got, want)
	}
}

// TestHistoryOutlivesItsVideo: a try keeps its place in the history when its
// video leaves the library, and names it no more.
func TestHistoryOutlivesItsVideo(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(1, "/tv/1.mkv"), episode(2, "/tv/2.mkv"))
	rows, err := r.db.Copies(t.Context(), keyOf(t, "tvdb-1-s01e01"))
	r.must(err)
	r.must(r.db.RecordAttempts(t.Context(), []statedb.Download{{Target: english(t), Variant: language.Standard, Items: []media.Key{keyOf(t, "tvdb-1-s01e01")}, Inst: rows[0].Inst, Refusal: "fetch_failed"}}))
	instance := func() statedb.InstanceID {
		list := get[httpwire.List[wirespec.HistoryDoc]](r, "history.list", "/api/history").Items
		if len(list) != 1 {
			t.Fatalf("%d tries, want one", len(list))
		}
		return list[0].Instance
	}
	if got := instance(); got != rows[0].Inst {
		t.Errorf("the try names %d, want %d", got, rows[0].Inst)
	}
	r.report(sonarr, series("7", "Ex", 1), episode(2, "/tv/2.mkv"))
	if got := instance(); got != 0 {
		t.Errorf("after its video has gone the try names %d", got)
	}
}

func TestSetLock(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(1, "/tv/1.mkv"))
	row, _, err := statedbtest.ItemRow(t.Context(), r.db, keyOf(t, "tvdb-1-s01e01"))
	r.must(err)
	target := fmt.Sprintf("/api/instances/%d/locks/en/standard/set-lock", row.Inst)
	if status, e := r.call("instances.set_lock", http.MethodPost, target, `{"locked":true}`, nil); status != http.StatusConflict || e.Code != "not_lockable" {
		t.Errorf("a language the video has nothing of: %d %s, want 409 not_lockable", status, e.Code)
	}
	r.must(r.db.PutExternal(t.Context(), row.Inst, []statedb.LocalFile{{Name: "1.en.srt", Tag: english(t)}}))
	for _, locked := range []bool{true, true, false} {
		if status, e := r.call("instances.set_lock", http.MethodPost, target, fmt.Sprintf(`{"locked":%v}`, locked), nil); status != http.StatusNoContent {
			t.Fatalf("set-lock %v = %d %s %q", locked, status, e.Code, e.Message)
		}
		items := get[httpwire.List[wirespec.ItemRowDoc]](r, "library.items", "/api/library/roots/tvdb-1/items").Items
		if got := items[0].Coverage[0].Locked; got != locked {
			t.Errorf("after set-lock %v the episode says %v", locked, got)
		}
	}
	r.active = nil
	if status, e := r.call("instances.set_lock", http.MethodPost, target, `{"locked":true}`, nil); status != http.StatusServiceUnavailable || e.Code != "not_configured" {
		t.Errorf("without settings in force: %d %s, want 503 not_configured", status, e.Code)
	}
	if status, e := r.call("instances.set_lock", http.MethodPost, "/api/instances/999/locks/en/standard/set-lock", `{"locked":true}`, nil); status != http.StatusNotFound || e.Code != "instance_unknown" {
		t.Errorf("a video that is not there: %d %s, want 404 instance_unknown", status, e.Code)
	}
}

// TestWaits: an episode names the sites that a search by itself does not ask yet, and
// none that it asks again now, that waits for another episode, or that waits longer than the
// settings allow.
func TestWaits(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(1, "/tv/1.mkv"), episode(2, "/tv/2.mkv"))
	next := time.Now().Add(7 * 24 * time.Hour).Truncate(time.Millisecond).UTC()
	first, second := keyOf(t, "tvdb-1-s01e01"), keyOf(t, "tvdb-1-s01e02")
	r.must(r.db.PutNoResults(t.Context(), []statedb.NoResult{
		{Key: first, Provider: "gestdown", Tag: english(t), Count: 2, Next: next},
		{Key: first, Provider: "hdbits", Tag: english(t), Count: 1, Next: time.Now().Add(-time.Minute)},
		{Key: second, Provider: "subdl", Tag: english(t), Count: 1, Next: next},
		{Key: first, Provider: "jimaku", Tag: english(t), Count: 9, Next: next.Add(90 * 24 * time.Hour)},
	}))
	got := get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01").Waits
	if want := []wirespec.WaitDoc{{NextAt: next, Site: "gestdown", Target: english(t), Times: 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("the episode waits for %+v, want %+v", got, want)
	}
}

// TestCompare: two names are graded as a search grades them, and nothing is asked for.
func TestCompare(t *testing.T) {
	r := newRig(t)
	for query, want := range map[string]string{
		"video=Ex.S01E01.1080p.WEB-DL.x264-GRP&subtitle=Ex.S01E01.720p.WEB-DL.x264-GRP":                                 "same_release same",
		"video=Ex.S01E01.1080p.WEB-DL.x264-GRP&subtitle=Ex.S01E01.720p.WEB-DL.x264-OTHER":                               "same_source differs",
		"video=Ex.S01E01.1080p.WEB-DL.x264-GRP&subtitle=Ex.S01E01.BluRay.x264-OTHER":                                    "other differs",
		"kind=movie&video=Film.2001.Extended.1080p.BluRay.x264-GRP&subtitle=Film.2001.Theatrical.1080p.BluRay.x264-GRP": "conflict same",
	} {
		got := get[wirespec.CompareDoc](r, "releases.compare", "/api/releases/compare?"+query)
		fit, err := got.Fit.MarshalText()
		r.must(err)
		group, err := got.Facts.Group.MarshalText()
		r.must(err)
		if said := string(fit) + " " + string(group); said != want {
			t.Errorf("%s: %s, want %s", query, said, want)
		}
	}
	if status, e := r.call("releases.compare", http.MethodGet, "/api/releases/compare?video=Ex.S01E01", "", nil); status != http.StatusBadRequest {
		t.Errorf("without a subtitle: %d %s, want 400", status, e.Code)
	}
}
