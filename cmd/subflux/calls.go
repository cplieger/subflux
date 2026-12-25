package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/go/api"
	jobcalls "github.com/cplieger/go/parts/jobs"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/sites"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/timing"
)

// The permissions of the app's own calls.
const (
	readLibrary = "library.read"
	scanLibrary = "library.scan"
	fetchSubs   = "subtitles.fetch"
	editSubs    = "subtitles.edit"
	deleteAny   = "subtitles.delete"
)

var permissions = []api.Permission{
	{Name: readLibrary, About: "See titles, what is missing, and the history."},
	{Name: scanLibrary, About: "Read the sources and the folders again."},
	{Name: fetchSubs, About: "Search, choose and download subtitles. It uses up the daily numbers of the sites."},
	{Name: editSubs, About: "Upload and lock subtitles, and delete those the app saved."},
	{Name: deleteAny, About: "Delete subtitle files the app did not save.", Grave: true},
	{Name: seeSettings, About: "See the settings, never their secrets."},
	{Name: editSettings, About: "Change the settings, but not the connections."},
	{Name: editConnections, About: "Change addresses and keys of the sources and the sites.", Grave: true, Fresh: true},
}

// The refusals of the app's own calls.
var (
	noTitle     = api.Code{Name: "no_such_title", Status: http.StatusNotFound, About: "No source has a title with this id now."}
	noVideo     = api.Code{Name: "no_such_video", Status: http.StatusNotFound, About: "The title has no video with this id. Its id changes when its file gets another name."}
	noSubtitle  = api.Code{Name: "no_such_subtitle", Status: http.StatusNotFound, About: "No subtitle with this id lies beside the video now."}
	noOffer     = api.Code{Name: "no_such_offer", Status: http.StatusNotFound, About: "The offer is not yours or older than half an hour. Ask for offers again."}
	noSuchSite  = api.Code{Name: "no_such_site", Status: http.StatusNotFound, About: "No site of this name is switched on."}
	notReady    = api.Code{Name: "video_not_ready", Status: http.StatusConflict, About: "Nothing can be done for this video now. Its state says why."}
	mediaAway   = api.Code{Name: "media_away", Status: http.StatusConflict, About: "The media folder is not there, or takes no file. Try again when it is."}
	busy        = api.Code{Name: "subtitle_busy", Status: http.StatusConflict, About: "Another change of this subtitle has not ended."}
	notSubtitle = api.Code{Name: "not_a_subtitle", Status: http.StatusUnprocessableEntity, About: "The file is no subtitle in SRT, ASS, SSA or WebVTT."}
	otherCut    = api.Code{Name: "other_cut", Status: http.StatusConflict, About: "The subtitle is for another cut of the video, so no timing fits."}
	noOriginal  = api.Code{Name: "timing_unchanged", Status: http.StatusConflict, About: "This subtitle has the timing its maker gave it."}
	badTiming   = api.Code{Name: "timing_out_of_range", Status: http.StatusBadRequest, About: "Move a subtitle by six hours at most, and stretch it by a tenth at most."}
	noLanguage  = api.Code{Name: "no_language", Status: http.StatusBadRequest, About: "Send a language tag a subtitle can have, such as fr or pt-BR."}
)

func translate(err error) *api.Error {
	for _, t := range []struct {
		is   error
		code api.Code
	}{
		{search.ErrNotReady, notReady},
		{search.ErrNoOffer, noOffer},
		{search.ErrLanguage, noLanguage},
		{disk.ErrAway, mediaAway},
		{disk.ErrVideoGone, notReady},
		{disk.ErrOtherVideo, notReady},
		{disk.ErrChanged, api.Changed},
		{store.ErrBusy, busy},
		{store.ErrNotOurs, api.Changed},
		{timing.ErrFormatUnsupported, notSubtitle},
		{subsync.ErrDifferentCut, otherCut},
		{search.ErrNoOriginal, noOriginal},
		{timing.ErrTimingInvalid, badTiming},
		{store.ErrUnknownVideo, notReady},
		{store.ErrResting, notReady},
		{store.ErrClash, notReady},
		{store.ErrOtherEpisode, notReady},
	} {
		if errors.Is(err, t.is) {
			return api.Refuse(t.code, "")
		}
	}
	return nil
}

// speech is a language and what a subtitle in it is for.
type speech struct {
	// A language tag, such as "fr" or "pt-BR". Empty where nobody knows it.
	Language string       `json:"language"`
	Kind     subtitleKind `json:"kind"`
}

func speechOf(s store.Speech) speech { return speech{Language: s.Lang, Kind: kindOf(s.Kind)} }

// titleKind is what a title is.
type titleKind string

const (
	aFilm   titleKind = "film"
	aSeries titleKind = "series"
)

// Values lists the kinds.
func (titleKind) Values() []string { return []string{string(aFilm), string(aSeries)} }

func titleKindOf(t *store.Title) titleKind {
	if t.IsSeries() {
		return aSeries
	}
	return aFilm
}

// title is a film or a series as a list shows it.
type title struct {
	// Its kind and number in the public list, such as "movie-tmdb-603".
	ID   string    `json:"id"`
	Kind titleKind `json:"kind"`
	Name string    `json:"name"`
	Year int       `json:"year,omitempty"`
	// The names of the sources that have it.
	Sources []string `json:"sources"`
	// How many video files it has.
	Files int `json:"files"`
	// How many wanted subtitles are missing, those that are locked not counted.
	Missing int `json:"missing"`
	// The languages they are missing in.
	MissingIn []string `json:"missing_in"`
	// How many videos nothing can be said of now.
	Unknown int `json:"unknown"`
	// A tag in its source says to leave it alone.
	LeftOut bool `json:"left_out"`
}

// want is a subtitle the settings ask for.
type want struct {
	speech
	// Whether it is there, there in a close form, missing, or not known.
	Have haveWord `json:"have"`
	// Locked: it stays as it is, and nothing is searched.
	Locked bool `json:"locked"`
	// What the last search since the start of the app came to, left out if there
	// was none.
	Last *lastSearch `json:"last,omitempty"`
}

// lastSearch is what a search came to.
type lastSearch struct {
	At time.Time `json:"at"`
	// Empty when something was saved.
	Why  whyWord `json:"why"`
	Site string  `json:"site,omitempty"`
}

// haveWord says what there is of a wanted subtitle.
type haveWord string

// Values lists the words.
func (haveWord) Values() []string {
	return []string{string(library.There), string(library.Close), string(library.Missing), string(library.Unknown)}
}

// whyWord says why nothing was saved, or why the app would not take an offer by
// itself; empty if it was or would.
// Of an offer: unconfirmed, its site cannot say for certain that it is for this
// title; other_form, a close form of the language, such as another country's;
// other_cut, for another cut of the film; before_release, for a recording from
// before the release, such as from a cinema; part_only, for a part of the
// video, or for more episodes than it holds; release_too_far, its release is
// further from that of the video than the settings allow.
// Of one that was fetched: unreadable, it is no subtitle; not_certain, nothing
// says for sure that it is for this title or episode; gone, the site has it no
// more; site_failed, the site did not hand it out now; not_saved, it could not be
// put beside the video and is tried again; waits_disk, it is written down and saved
// as soon as the disk allows.
// Of a search: nothing_found; waiting, the sites had nothing lately and are not
// asked again so soon, unless a person starts the search; all_tried, what the
// sites have was tried before; look_only, the settings say to save nothing,
// and choices.list has it; no_sites, no site that is on has such titles; sites_failed.
type whyWord string

// Values lists the words.
func (whyWord) Values() []string {
	return []string{
		"", string(search.Unconfirmed), string(search.OtherForm), string(search.OtherCut), string(search.BeforeRelease), string(search.PartOnly), string(search.TooFar),
		string(search.Unreadable), string(search.NotCertain), string(search.GoneThere), string(search.SiteFailed), string(search.NotSaved), string(search.Nothing),
		string(search.Waiting), string(search.Tried), string(search.LookOnly), string(search.WaitsDisk), string(search.NoSites), string(search.Failed),
	}
}

// stateWord says why nothing can be said or done for a video. Empty is ready.
type stateWord string

// Values lists the words.
func (stateWord) Values() []string {
	return []string{string(library.Ready), string(library.NotLooked), string(library.Away), string(library.Gone), string(library.Shared), string(library.NotRead)}
}

// video is one file of a title.
type video struct {
	// A checksum of its path.
	ID     string `json:"id"`
	Source string `json:"source"`
	Path   string `json:"path"`
	// The episodes it holds, none for a film.
	Episodes []episode `json:"episodes"`
	State    stateWord `json:"state"`
	Wants    []want    `json:"wants"`
	// The subtitle files beside it.
	Subtitles []subtitle `json:"subtitles"`
	// Files the app saved that are not where they were, while it is not certain
	// where they are.
	Lost []string `json:"lost"`
	// The subtitles inside it.
	Tracks []track `json:"tracks"`
}

// episode is one of a series, in the order in which it was first shown. Season 0
// holds the specials.
type episode struct {
	Season int    `json:"season"`
	Number int    `json:"number"`
	Name   string `json:"name,omitempty"`
}

// episodesOf are the episodes of t in the video at path.
func episodesOf(t *store.Title, path string) []episode {
	out := []episode{}
	for i := range t.Episodes {
		if e := &t.Episodes[i]; t.IsSeries() && e.File != "" && t.Files[e.File].Path == path {
			out = append(out, episode{e.Season, e.Number, e.Name})
		}
	}
	return out
}

// subtitle is a file beside a video.
type subtitle struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	speech
	Bytes int64 `json:"bytes"`
	// Saved by the app. Else it is somebody else's, and never changed by itself.
	Ours bool `json:"ours"`
	// Changes with the content. Send it with every change of the file. Where it is
	// left out, as for most files of others, subtitles.text gives it.
	Checksum string     `json:"checksum,omitempty"`
	Site     string     `json:"site,omitempty"`
	Release  string     `json:"release,omitempty"`
	Saved    *time.Time `json:"saved,omitempty"`
	// Nobody could check that its timing fits.
	Doubtful bool `json:"doubtful,omitempty"`
	// How its timing differs from that of its maker, which timings.reset brings
	// back. Left out if it does not.
	Timing *shift `json:"timing,omitempty"`
	// It may be a file of ours that was given another name.
	Maybe bool `json:"maybe,omitempty"`
	// A change of it waits for the disk.
	Waits bool `json:"waits,omitempty"`
}

// track is a subtitle inside a video.
type track struct {
	speech
	Format string `json:"format"`
	Title  string `json:"title,omitempty"`
}

// titleDetail is a title with its videos.
type titleDetail struct {
	title
	Videos []video `json:"videos"`
}

// showing filters the list of titles.
type showing string

// Values lists the filters.
func (showing) Values() []string {
	return []string{"all", string(library.Missing), string(library.Unknown)}
}

type titlesList struct {
	api.Page
	// Only titles with something missing, or with videos nothing is known of.
	Show showing `query:"show,optional"`
	// Only titles whose name holds this.
	Text string `query:"text,optional" max:"200"`
	// Only titles that miss this language.
	Language string `query:"language,optional" max:"35"`
}

func nameOf(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:8])
}

// add counts the videos of t, as one source has it, into l.
func (l *title) add(t *store.Title, videos []library.Video, lang string) {
	l.Sources = append(l.Sources, t.Source)
	l.LeftOut = l.LeftOut && t.LeftOut
	l.Files += len(videos)
	for i := range videos {
		if videos[i].State != library.Ready {
			l.Unknown++
		}
		if t.LeftOut {
			continue
		}
		for _, w := range videos[i].Wants {
			if w.Have == library.Missing && !w.Locked && (lang == "" || w.Lang == lang) {
				l.miss(w.Lang)
			}
		}
	}
}

func (l *title) miss(lang string) {
	l.Missing++
	if !slices.Contains(l.MissingIn, lang) {
		l.MissingIn = append(l.MissingIn, lang)
	}
}

// overview is every title once, whatever number of sources has it.
func (a *app) overview(ctx context.Context, lang string) ([]title, error) {
	at := map[store.ID]int{}
	var out []title
	err := a.eachTitle(ctx, func(t *store.Title, videos []library.Video) {
		if t.ID == "" {
			return
		}
		i, known := at[t.ID]
		if !known {
			i = len(out)
			at[t.ID] = i
			out = append(out, title{ID: string(t.ID), Kind: titleKindOf(t), Name: t.Name, Year: t.Year, Sources: []string{}, MissingIn: []string{}, LeftOut: true})
		}
		out[i].add(t, videos, lang)
	})
	slices.SortFunc(out, func(a, b title) int {
		return cmp.Or(cmp.Compare(b.Missing, a.Missing), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
	})
	return out, err
}

// shows reports whether a list asked for in this way holds t.
func (in *titlesList) shows(t *title) bool {
	switch {
	case in.Show == showing(library.Missing) && t.Missing == 0, in.Show == showing(library.Unknown) && t.Unknown == 0, in.Language != "" && t.Missing == 0:
		return false
	}
	return strings.Contains(strings.ToLower(t.Name), strings.ToLower(in.Text))
}

func (a *app) listTitles(ctx context.Context, in titlesList) (api.List[title], error) {
	var none api.List[title]
	lang := ""
	if in.Language != "" {
		tag, ok := language.Parse(in.Language)
		if !ok {
			return none, api.Faulty("query.language", "not_allowed")
		}
		lang = tag.String()
	}
	all, err := a.overview(ctx, lang)
	if err != nil {
		return none, err
	}
	missing, unknown := string(library.Missing), string(library.Unknown)
	counts := map[string]int{"all": len(all), missing: 0, unknown: 0}
	for i := range all {
		counts[missing] += min(all[i].Missing, 1)
		counts[unknown] += min(all[i].Unknown, 1)
	}
	all = slices.DeleteFunc(all, func(t title) bool { return !in.shows(&t) })
	total, from := len(all), 0
	if in.Position != "" { // the title after which the page begins
		if from = slices.IndexFunc(all, func(t title) bool { return t.ID == in.Position }) + 1; from == 0 {
			return none, api.Refuse(api.InvalidNext, "")
		}
	}
	to := min(from+in.Limit, total)
	out := api.List[title]{Items: append([]title{}, all[from:to]...), Total: &total, Counts: map[string]map[string]int{"show": counts}}
	if to < total {
		out.Next = &all[to-1].ID
	}
	out.Missing = a.unreached()
	return out, nil
}

// unreached are the sources that did not answer the last time.
func (a *app) unreached() (names []string) {
	for _, p := range a.problems.Open() {
		if p.Code == sourceAway {
			names = append(names, p.ID)
		}
	}
	return names
}

type titleRef struct {
	Title string `path:"title" max:"100"`
}

type titleAsked struct {
	titleRef
	// Of a series, only the videos of this season; 0 are the specials. What is
	// counted is the whole series all the same.
	Season *int `query:"season,optional" min:"0" max:"65535"`
}

func (a *app) getTitle(ctx context.Context, in titleAsked) (titleDetail, error) {
	titles, err := a.store.TitlesByID(ctx, store.ID(in.Title))
	if err != nil {
		return titleDetail{}, err
	}
	if len(titles) == 0 {
		return titleDetail{}, api.Refuse(noTitle, "")
	}
	locks, err := a.lib.Locks(ctx)
	if err != nil {
		return titleDetail{}, err
	}
	out := titleDetail{Videos: []video{}, MissingIn: []string{}, ID: in.Title, Kind: titleKindOf(&titles[0]), Name: titles[0].Name, Year: titles[0].Year, Sources: []string{}, LeftOut: true}
	for i := range titles {
		videos, err := a.lib.Videos(ctx, &titles[i], locks)
		if err != nil {
			return titleDetail{}, err
		}
		out.add(&titles[i], videos, "")
		for j := range videos {
			one := a.video(&titles[i], &videos[j])
			if in.Season != nil && !slices.ContainsFunc(one.Episodes, func(e episode) bool { return e.Season == *in.Season }) {
				continue
			}
			out.Videos = append(out.Videos, one)
		}
	}
	return out, nil
}

func (a *app) video(t *store.Title, v *library.Video) video {
	out := video{ID: nameOf(v.Path), Source: t.Source, Path: v.Path, Episodes: episodesOf(t, v.Path), State: stateWord(v.State), Wants: []want{}, Subtitles: []subtitle{}, Lost: []string{}, Tracks: []track{}}
	a.mu.Lock()
	last := a.last[v.Path]
	a.mu.Unlock()
	for _, w := range v.Wants {
		one := want{speech: speechOf(w.Speech), Have: haveWord(w.Have), Locked: w.Locked}
		for _, o := range last.outcomes {
			if o.Speech == w.Speech {
				one.Last = &lastSearch{At: last.at, Why: whyWord(o.Why), Site: o.Site}
			}
		}
		out.Wants = append(out.Wants, one)
	}
	for i := range v.Files {
		f := &v.Files[i]
		out.Subtitles = append(out.Subtitles, subtitleOf(f))
	}
	for i := range v.Lost {
		out.Lost = append(out.Lost, filepath.Base(v.Lost[i].Path))
	}
	for i := range v.Tracks.List {
		if t := &v.Tracks.List[i]; !t.Sound {
			out.Tracks = append(out.Tracks, track{speech: speechOf(t.Speech), Format: t.Codec, Title: t.Title})
		}
	}
	return out
}

func subtitleOf(f *disk.Found) subtitle {
	s := subtitle{ID: nameOf(f.Path), Name: filepath.Base(f.Path), speech: speechOf(f.Speech), Bytes: f.Size, Maybe: f.Maybe, Waits: f.Waits}
	o := f.Ours
	if o == nil {
		return s
	}
	s.Ours, s.Checksum, s.Site, s.Release, s.Saved, s.Doubtful = !o.Theirs, o.SHA256, o.Site, o.Release, &o.Saved, o.Doubtful
	if o.Shift != (store.Shift{}) {
		s.Timing = &shift{Offset: o.Shift.Offset.Milliseconds(), Rate: cmp.Or(o.Shift.Rate, 1)}
	}
	return s
}

type videoRef struct {
	Title string `path:"title" max:"100"`
	Video string `path:"video" max:"16"`
}

// find is the video of a call and the title of the source that has it.
func (a *app) find(ctx context.Context, title, video string) (*store.Title, string, error) {
	titles, err := a.store.TitlesByID(ctx, store.ID(title))
	if err != nil {
		return nil, "", err
	}
	if len(titles) == 0 {
		return nil, "", api.Refuse(noTitle, "")
	}
	for i := range titles {
		for _, f := range titles[i].Files {
			if nameOf(f.Path) == video {
				return &titles[i], f.Path, nil
			}
		}
	}
	return nil, "", api.Refuse(noVideo, "")
}

// offer is a subtitle a site has.
type offer struct {
	ID      string `json:"id"`
	Site    string `json:"site"`
	Release string `json:"release"`
	speech
	// How near its release is to that of the video.
	Fit fitWord `json:"fit"`
	// Why the app would not take it by itself; empty if it would.
	Why whyWord `json:"why"`
	// What became of it for this video before: saved, or a word of why. Left out if
	// it was never fetched.
	Before string `json:"before,omitempty"`
	// Translated by a machine.
	Machine bool `json:"machine"`
}

// fitWord says how near the release of a subtitle is to that of the video, the
// nearest last: conflict, they are of different cuts, or one is from before the
// release; other, nothing is known that they share; same_source, both from a disc
// or both from the web; same_release, made by the same group; exact, for this very
// file.
type fitWord string

// Values lists the words.
func (fitWord) Values() []string {
	return []string{"conflict", "other", string(sameSource), string(sameRelease), "exact"}
}

// siteAnswer is how one site answered.
type siteAnswer struct {
	Site  string     `json:"site"`
	State answerWord `json:"state"`
	// How many of its subtitles are among the offers.
	Count int `json:"count"`
	// How many more it had that are not listed: for another title, another kind or
	// language, or beyond the first fifty.
	LeftOut int `json:"left_out"`
	// When a site that rests is asked again.
	Until *time.Time `json:"until,omitempty"`
	// What went wrong, or what the site lacks.
	Text string `json:"text,omitempty"`
}

// answerWord says how a site answered.
type answerWord string

// Values lists the words.
func (answerWord) Values() []string {
	return []string{string(search.Answered), string(search.Resting), string(search.Refused), string(search.Broken), string(search.NotAsked)}
}

// offerList are what the sites have, the best first, and how each site answered.
type offerList struct {
	Items []offer      `json:"items"`
	Sites []siteAnswer `json:"sites"`
}

type offersOf struct {
	videoRef
	Body speech
}

func (a *app) listOffers(ctx context.Context, in offersOf) (offerList, error) {
	t, path, err := a.find(ctx, in.Title, in.Video)
	if err != nil {
		return offerList{}, err
	}
	offers, answers, err := a.engine.Offers(ctx, t, path, store.Speech{Lang: in.Body.Language, Kind: in.Body.Kind.stored()}, api.Caller(ctx).ID)
	if err != nil {
		return offerList{}, err
	}
	out := offerList{Items: []offer{}, Sites: []siteAnswer{}}
	for i := range offers {
		o := &offers[i]
		out.Items = append(out.Items, offer{
			ID: o.ID, Site: o.Site, Release: o.Release, speech: speechOf(o.Speech), Fit: fitWord(o.Fit), Why: whyWord(o.Why), Before: o.Before, Machine: o.Machine,
		})
	}
	for _, s := range answers {
		one := siteAnswer{Site: s.Site, State: answerWord(s.State), Count: s.Count, LeftOut: s.Out, Text: s.Text}
		if !s.Until.IsZero() {
			one.Until = &s.Until
		}
		out.Sites = append(out.Sites, one)
	}
	a.watchSites()
	return out, nil
}

// saved is what became of one subtitle.
type saved struct {
	// The name of the file, empty if none was saved.
	Name string `json:"name"`
	// Why nothing was saved; empty if it was. waits_disk: it is written down and
	// saved as soon as the disk allows.
	Why whyWord `json:"why"`
}

func (a *app) savedAs(t *store.Title, o *search.Outcome) saved {
	a.titles.Changed(string(t.ID))
	out := saved{Why: whyWord(o.Why)}
	if o.Path != "" {
		out.Name = filepath.Base(o.Path)
	}
	return out
}

type offerRef struct {
	videoRef
	Offer string `path:"offer" max:"40"`
}

func (a *app) takeOffer(ctx context.Context, in offerRef) (saved, error) {
	t, path, err := a.find(ctx, in.Title, in.Video)
	if err != nil {
		return saved{}, err
	}
	got, err := a.engine.Take(ctx, t, path, in.Offer, api.Caller(ctx).ID)
	if err != nil {
		return saved{}, err
	}
	return a.savedAs(t, &got), nil
}

type upload struct {
	videoRef
	Language string       `query:"language" max:"35"`
	Kind     subtitleKind `query:"kind,optional"`
	Body     api.Upload
}

func (a *app) upload(ctx context.Context, in upload) (saved, error) {
	t, path, err := a.find(ctx, in.Title, in.Video)
	if err != nil {
		return saved{}, err
	}
	text, err := io.ReadAll(in.Body)
	if err != nil {
		return saved{}, err
	}
	got, err := a.engine.Upload(ctx, t, path, store.Speech{Lang: in.Language, Kind: cmp.Or(in.Kind, plain).stored()}, text, api.Caller(ctx).ID)
	if err != nil {
		return saved{}, err
	}
	return a.savedAs(t, &got), nil
}

type subtitleRef struct {
	videoRef
	Subtitle string `path:"subtitle" max:"16"`
}

// subtitleText is the content of a subtitle.
type subtitleText struct {
	Text string `json:"text"`
	// Changes with the content. Every change of the file names it.
	Checksum string `json:"checksum"`
}

// path is where the subtitle of a call lies.
func (a *app) path(ctx context.Context, in *subtitleRef) (t *store.Title, video, path string, err error) {
	if t, video, err = a.find(ctx, in.Title, in.Video); err != nil {
		return nil, "", "", err
	}
	v, err := a.lib.Video(ctx, t, video, nil)
	if err != nil {
		return nil, "", "", err
	}
	i := slices.IndexFunc(v.Files, func(f disk.Found) bool { return nameOf(f.Path) == in.Subtitle })
	if i < 0 {
		return nil, "", "", api.Refuse(noSubtitle, "")
	}
	return t, video, v.Files[i].Path, nil
}

func (a *app) readSubtitle(ctx context.Context, in subtitleRef) (subtitleText, error) {
	_, _, path, err := a.path(ctx, &in)
	if err != nil {
		return subtitleText{}, err
	}
	text, sum, err := a.disk.Read(path)
	return subtitleText{Text: strings.ToValidUTF8(string(text), "\ufffd"), Checksum: sum}, err
}

// choice is a subtitle the app would have saved while search.by_itself says choose.
type choice struct {
	Title string `json:"title"`
	// The title's name; empty while no source lists it.
	Of    string `json:"of"`
	Video string `json:"video"`
	speech
	At      time.Time `json:"at"`
	Site    string    `json:"site"`
	Release string    `json:"release"`
	// Its timing was measured against the video and is right. Else there was nothing
	// to measure it with, or its release is that of the video.
	Checked bool `json:"checked"`
	// How it was moved to fit the video. Left out if it was not.
	Timing *shift `json:"timing,omitempty"`
}

type choiceList struct{ api.Page }

func (a *app) listChoices(ctx context.Context, in choiceList) (api.List[choice], error) {
	out := api.List[choice]{Items: []choice{}}
	list, err := a.store.Choices(ctx)
	if err != nil {
		return out, err
	}
	var failed error
	list = slices.DeleteFunc(list, func(c store.Choice) bool {
		fits, ferr := a.stillFits(ctx, &c)
		failed = errors.Join(failed, ferr)
		return !fits
	})
	if failed != nil {
		return out, failed
	}
	slices.SortStableFunc(list, func(x, y store.Choice) int { return y.At.Compare(x.At) })
	from := 0
	if in.Position != "" {
		from = slices.IndexFunc(list, func(c store.Choice) bool { return choiceID(&c) == in.Position }) + 1
		if from == 0 {
			return out, api.Refuse(api.InvalidNext, "")
		}
	}
	to, total := min(from+in.Limit, len(list)), len(list)
	for i := range list[from:to] {
		one, err := a.choice(ctx, &list[from+i])
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, one)
	}
	if out.Total = &total; to < total {
		next := choiceID(&list[to-1])
		out.Next = &next
	}
	return out, nil
}

// stillFits reports whether the video is there as it was when c was made for it.
func (a *app) stillFits(ctx context.Context, c *store.Choice) (bool, error) {
	if len(c.Of) == 0 {
		return false, nil
	}
	titles, err := a.store.TitlesByID(ctx, c.Of[0].Title)
	if err != nil {
		return false, err
	}
	for i := range titles {
		if len(titles[i].At(c.Video)) == 0 {
			continue
		}
		v, err := a.lib.Video(ctx, &titles[i], c.Video, nil)
		return err == nil && v.Version.Same(c.Version), err
	}
	return false, nil
}

func choiceID(c *store.Choice) string { return nameOf(c.Video + "\x00" + c.Lang + "\x00" + c.Kind) }

func (a *app) choice(ctx context.Context, c *store.Choice) (choice, error) {
	out := choice{Video: nameOf(c.Video), speech: speechOf(c.Speech), At: c.At, Site: c.Site, Release: c.Release, Checked: c.Checked}
	if c.Shift != (store.Shift{}) {
		out.Timing = &shift{Offset: c.Shift.Offset.Milliseconds(), Rate: cmp.Or(c.Shift.Rate, 1)}
	}
	if len(c.Of) == 0 {
		return out, nil
	}
	out.Title = string(c.Of[0].Title)
	titles, err := a.store.TitlesByID(ctx, c.Of[0].Title)
	if len(titles) > 0 {
		out.Of = titles[0].Name
	}
	return out, err
}

type choiceRef struct {
	videoRef
	Language string       `query:"language" max:"35"`
	Kind     subtitleKind `query:"kind,optional"`
}

func (a *app) readChoice(ctx context.Context, in choiceRef) (subtitleText, error) {
	_, path, err := a.find(ctx, in.Title, in.Video)
	if err != nil {
		return subtitleText{}, err
	}
	tag, ok := language.Parse(in.Language)
	if !ok {
		return subtitleText{}, api.Refuse(noLanguage, "")
	}
	c, known, err := a.store.ChoiceOf(ctx, path, store.Speech{Lang: tag.String(), Kind: in.Kind.stored()})
	if err == nil && known {
		known, err = a.stillFits(ctx, &c)
	}
	if err == nil && !known {
		err = api.Refuse(noSubtitle, "")
	}
	return subtitleText{Text: strings.ToValidUTF8(string(c.Text), "\ufffd"), Checksum: disk.Sum(c.Text)}, err
}

// seen says which content of a subtitle the caller means.
type seen struct {
	// The checksum it was shown with.
	Checksum string `json:"checksum" min:"64" max:"64"`
}

// shift moves a subtitle: a time t becomes t times rate plus offset.
type shift struct {
	// In milliseconds; less than zero is earlier.
	Offset int64 `json:"offset"`
	// One is as it is; a film at 25 pictures a second against 23.976 is 1.0427.
	Rate float64 `json:"rate"`
}

// proposal is how a subtitle would fit its video better. Offset 0 and rate 1 mean
// that it fits as it is. Send both on to timings.save to change it.
type proposal struct {
	shift
	// Measured against the video and found right. Else look at it first.
	Sure bool `json:"sure"`
	// False: there is nothing in the video to go by.
	Found bool `json:"found"`
}

type proposalOf struct {
	subtitleRef
	Body seen
}

func (a *app) proposeTiming(ctx context.Context, in proposalOf) (proposal, error) {
	t, video, path, err := a.path(ctx, &in.subtitleRef)
	if err != nil {
		return proposal{}, err
	}
	p, err := a.engine.Propose(ctx, t, video, path, in.Body.Checksum, api.Caller(ctx).ID)
	return proposal{Offset: p.Offset.Milliseconds(), Rate: p.Rate, Sure: p.Sure, Found: p.Found}, err
}

// timingEdit is a change of the timing.
type timingEdit struct {
	seen
	shift
}

type timingOf struct {
	subtitleRef
	Body timingEdit
}

func (a *app) saveTiming(ctx context.Context, in timingOf) (done, error) {
	t, video, path, err := a.path(ctx, &in.subtitleRef)
	if err != nil {
		return done{}, err
	}
	b := &in.Body
	if limit := (6 * time.Hour).Milliseconds(); b.Offset > limit || b.Offset < -limit {
		return done{}, api.Refuse(badTiming, "")
	}
	err = a.engine.Retime(ctx, t, video, path, b.Checksum, time.Duration(b.Offset)*time.Millisecond, b.Rate, api.Caller(ctx).ID)
	return a.after(t, err)
}

func (a *app) resetTiming(ctx context.Context, in proposalOf) (done, error) {
	t, video, path, err := a.path(ctx, &in.subtitleRef)
	if err != nil {
		return done{}, err
	}
	return a.after(t, a.engine.Original(ctx, t, video, path, in.Body.Checksum, api.Caller(ctx).ID))
}

// done says that a change was taken.
type done struct {
	// The disk is away or takes nothing: it is written down and done as soon as
	// it can be.
	Waits bool `json:"waits"`
}

// after ends a change of a file of t.
func (a *app) after(t *store.Title, err error) (done, error) {
	a.titles.Changed(string(t.ID))
	if errors.Is(err, disk.ErrWaits) {
		return done{Waits: true}, nil
	}
	return done{}, err
}

type deletion struct {
	subtitleRef
	// The checksum the subtitle was shown with; subtitles.text gives that of a
	// file the app did not save.
	Checksum string `query:"checksum" min:"64" max:"64"`
}

func (a *app) deleteSubtitle(ctx context.Context, in deletion) (done, error) {
	t, video, path, err := a.path(ctx, &in.subtitleRef)
	if err != nil {
		return done{}, err
	}
	if _, err = a.lib.Look(ctx, folderOf(path)); err != nil {
		return done{}, err
	}
	v, err := a.lib.Video(ctx, t, video, nil)
	if err != nil {
		return done{}, err
	}
	i := slices.IndexFunc(v.Files, func(f disk.Found) bool { return f.Path == path })
	if i < 0 {
		return done{}, api.Refuse(noSubtitle, "")
	}
	f := &v.Files[i]
	if f.Ours == nil || f.Ours.Theirs { // changing its timing did not make it ours to delete
		if merr := api.May(ctx, deleteAny); merr != nil {
			return done{}, merr
		}
	}
	now := time.Now().UTC()
	return a.after(t, errors.Join(a.disk.Do(ctx, &store.Plan{
		At: now, Job: store.Delete, Path: path, SHA256: in.Checksum, Video: video, Inform: a.toInform(),
		Tell: []store.Event{{At: now, Speech: f.Speech, What: "deleted", Path: path, Of: v.Of, ByHand: true}},
	}), a.lookAgain(ctx, path)))
}

// toInform are the names of the servers that are told of a change.
func (a *app) toInform() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.informs
}

func (a *app) lookAgain(ctx context.Context, path string) error {
	_, err := a.lib.Look(context.WithoutCancel(ctx), folderOf(path))
	return err
}

type lockOf struct {
	titleRef
	Body lockEdit
}

// lockEdit says what of a title stays as it is.
type lockEdit struct {
	speech
	// Locked or free.
	Locked bool `json:"locked"`
	// Only this video, by its id. Of a series without it: every episode there is.
	Video string `json:"video,omitempty" max:"64"`
}

func (a *app) lock(ctx context.Context, in lockOf) (api.None, error) {
	tag, ok := language.Parse(in.Body.Language)
	if !ok {
		return api.None{}, api.Refuse(noLanguage, "")
	}
	titles, err := a.store.TitlesByID(ctx, store.ID(in.Title))
	if err != nil {
		return api.None{}, err
	}
	if len(titles) == 0 {
		return api.None{}, api.Refuse(noTitle, "")
	}
	places, err := a.placesOf(ctx, titles, in.Title, in.Body.Video)
	if err != nil {
		return api.None{}, err
	}
	list := make([]store.Lock, len(places))
	for i, of := range places {
		list[i] = store.Lock{At: time.Now().UTC(), By: api.Caller(ctx).ID, Of: of, Lang: tag.String(), Kind: in.Body.Kind.stored()}
	}
	if in.Body.Locked {
		err = a.store.SetLocks(ctx, list...)
	} else {
		err = a.store.EndLocks(ctx, list...)
	}
	a.titles.Changed(in.Title)
	return api.None{}, err
}

// placesOf are the episodes in one video, or without it all that titles list, which
// are one title in several sources.
func (a *app) placesOf(ctx context.Context, titles []store.Title, id, video string) ([]store.Of, error) {
	if video != "" {
		t, path, err := a.find(ctx, id, video)
		if err != nil {
			return nil, err
		}
		return t.At(path), nil
	}
	var out []store.Of
	for i := range titles { // two sources can know different episodes
		for _, e := range titles[i].Episodes {
			out = append(out, store.Of{Title: titles[i].ID, Episode: e.Episode, TVDB: e.TVDB})
		}
	}
	return out, nil
}

// happened is what a line of the history tells: saved; not_saved, it was good but
// could not be put beside the video; chosen, it would have been saved, but the
// settings say to save nothing; deleted; removed_by_other and changed_by_other,
// somebody else did that to a file of the app.
type happened string

// Values lists the words.
func (happened) Values() []string {
	return []string{"saved", "not_saved", "chosen", "deleted", "removed_by_other", "changed_by_other"}
}

// line is one line of the history of a title.
type line struct {
	At time.Time `json:"at"`
	speech
	What    happened `json:"what"`
	Name    string   `json:"name,omitempty"`
	Site    string   `json:"site,omitempty"`
	Release string   `json:"release,omitempty"`
	// A person or a key asked for exactly this; else the app chose.
	ByHand bool `json:"by_hand"`
}

// history is the last lines of a title, the newest first.
type history struct {
	Items []line `json:"items"`
}

func (a *app) history(ctx context.Context, in titleRef) (history, error) {
	list, err := a.store.History(ctx, store.ID(in.Title), 200)
	if err != nil {
		return history{}, err
	}
	out := history{Items: []line{}}
	for i := range list {
		out.Items = append(out.Items, lineOf(&list[i]))
	}
	return out, nil
}

func lineOf(e *store.Event) line {
	out := line{At: e.At, speech: speechOf(e.Speech), What: happened(e.What), Site: e.Site, Release: e.Release, ByHand: e.ByHand}
	if e.Path != "" {
		out.Name = filepath.Base(e.Path)
	}
	return out
}

type historyList struct {
	api.Page
	// Only lines that tell this.
	What happened `query:"what,optional"`
}

// titledLine is one line of the whole history.
type titledLine struct {
	line
	Title string `json:"title"`
	// The title's name; empty while no source lists it.
	Of string `json:"of"`
}

func (a *app) wholeHistory(ctx context.Context, in historyList) (api.List[titledLine], error) {
	out := api.List[titledLine]{Items: []titledLine{}}
	var before uint64
	if in.Position != "" {
		var err error
		if before, err = strconv.ParseUint(in.Position, 10, 64); err != nil || before == 0 {
			return out, api.Refuse(api.InvalidNext, "")
		}
	}
	list, err := a.store.Lines(ctx, string(in.What), before, in.Limit+1)
	if err != nil {
		return out, err
	}
	if len(list) > in.Limit {
		list = list[:in.Limit]
		next := strconv.FormatUint(list[in.Limit-1].ID, 10)
		out.Next = &next
	}
	for i := range list {
		one := titledLine{line: lineOf(&list[i].Event)}
		if len(list[i].Of) > 0 {
			one.Title = string(list[i].Of[0].Title)
			titles, err := a.store.TitlesByID(ctx, list[i].Of[0].Title)
			if err != nil {
				return out, err
			}
			if len(titles) > 0 {
				one.Of = titles[0].Name
			}
		}
		out.Items = append(out.Items, one)
	}
	return out, nil
}

// source is one server that says which titles there are.
type source struct {
	Name string `json:"name"`
	// It answered the last time.
	Reached bool `json:"reached"`
	// When its whole list was last read; left out if it never was.
	Whole  *time.Time `json:"whole,omitempty"`
	Titles int        `json:"titles"`
	// Titles without a number in the public list, and series in another order than
	// the one in which they were first shown. Nothing is searched for them.
	NotPlaced []string `json:"not_placed"`
	// Folders it names that are in none of the media folders, or that hold none of
	// its videos. Nothing is known of the titles in them.
	Unknown []string `json:"unknown_folders"`
}

// sources are all of them.
type sources struct {
	Items []source `json:"items"`
}

type none struct{}

func (a *app) listSources(ctx context.Context, _ none) (sources, error) {
	_, names := a.now()
	away := a.unreached()
	out := sources{Items: []source{}}
	for _, name := range names {
		mark, err := a.store.SourceOf(ctx, name)
		if err != nil {
			return sources{}, err
		}
		titles, err := a.store.Titles(ctx, name)
		if err != nil {
			return sources{}, err
		}
		s := source{Name: name, Reached: !slices.Contains(away, name), Titles: len(titles), NotPlaced: []string{}}
		if !mark.Whole.IsZero() {
			s.Whole = &mark.Whole
		}
		for i := range titles {
			if titles[i].ID == "" && len(s.NotPlaced) < 100 {
				s.NotPlaced = append(s.NotPlaced, titles[i].Name)
			}
		}
		folders, err := a.lib.Misplaced(ctx, name)
		if err != nil {
			return sources{}, err
		}
		s.Unknown = append([]string{}, folders[:min(len(folders), 20)]...)
		out.Items = append(out.Items, s)
	}
	return out, nil
}

// siteState is a site as it stands.
type siteState struct {
	Name  string `json:"name"`
	About string `json:"about"`
	On    bool   `json:"on"`
	// It refused the key and is asked nothing more.
	Stopped bool `json:"stopped"`
	// It wants to be left alone until then.
	Until *time.Time `json:"until,omitempty"`
	// Where its conditions ask for a line beside its results.
	Credit    string `json:"credit,omitempty"`
	CreditURL string `json:"credit_url,omitempty"`
}

// siteStates are all sites the app knows.
type siteStates struct {
	Items []siteState `json:"items"`
}

func (a *app) listSites(context.Context, none) (siteStates, error) {
	out := siteStates{Items: []siteState{}}
	a.mu.Lock()
	set := a.sites
	a.mu.Unlock()
	for i := range a.settings.sites {
		e := &a.settings.sites[i].entry
		s := siteState{Name: string(e.ID), About: e.Summary, Credit: e.Credit.Text, CreditURL: e.Credit.URL}
		if j := siteAt(set, s.Name); j >= 0 {
			now := set.List[j].State()
			s.On, s.Stopped = true, now.Stopped
			if now.Until.After(time.Now()) {
				s.Until = &now.Until
			}
		}
		out.Items = append(out.Items, s)
	}
	return out, nil
}

func siteAt(set *sites.Set, name string) int {
	return slices.IndexFunc(set.List, func(s sites.Site) bool { return string(s.Entry.ID) == name })
}

type siteRef struct {
	Site string `path:"site" max:"40"`
}

func (a *app) restartSite(_ context.Context, in siteRef) (api.None, error) {
	a.mu.Lock()
	set := a.sites
	a.mu.Unlock()
	i := siteAt(set, in.Site)
	if i < 0 {
		return api.None{}, api.Refuse(noSuchSite, "")
	}
	set.List[i].Restart()
	a.watchSites()
	a.siteKind.Changed(in.Site)
	return api.None{}, nil
}

type searchFor struct {
	Body struct {
		// The id of a title.
		Title string `json:"title" min:"1" max:"100"`
		// Of a series, only this season; 0 are the specials.
		Season *int `json:"season,omitempty" min:"0" max:"65535"`
		// Only this video, by its id.
		Video string `json:"video,omitempty" max:"64"`
	}
}

// target names the job.
func (s *searchFor) target() string {
	switch {
	case s.Body.Video != "":
		return s.Body.Title + "/" + s.Body.Video
	case s.Body.Season != nil:
		return s.Body.Title + "/" + ofSeason + strconv.Itoa(*s.Body.Season)
	}
	return s.Body.Title
}

type readSource struct {
	Body struct {
		// The name of a source.
		Source string `json:"source" min:"1" max:"40"`
		// Confirm that a source which lists nothing any more is really empty:
		// all its titles are forgotten then, not what hangs on them.
		Emptied bool `json:"emptied,omitempty"`
	}
}

func (a *app) calls() []api.Call {
	video := []api.Code{noTitle, noVideo, notReady, mediaAway}
	return []api.Call{
		{Name: "titles.list", Method: http.MethodGet, Path: "/api/titles", Needs: readLibrary, About: "All titles, those that miss most first.", Shows: []string{titlesKind}, Handle: api.Do(a.listTitles)},
		{Name: "titles.get", Method: http.MethodGet, Path: "/api/titles/{title}", Needs: readLibrary, About: "One title: its videos, what lies beside and inside them, and what is missing.", Codes: []api.Code{noTitle}, Shows: []string{titlesKind}, Handle: api.Do(a.getTitle)},
		{Name: "history.list", Method: http.MethodGet, Path: "/api/history", Needs: readLibrary, About: "What happened to the subtitles of every title, the newest first. With what=chosen: what the app would have saved while the settings say to save nothing.", Shows: []string{titlesKind}, Handle: api.Do(a.wholeHistory)},
		{Name: "titles.history", Method: http.MethodGet, Path: "/api/titles/{title}/history", Needs: readLibrary, About: "What happened to the subtitles of a title.", Shows: []string{titlesKind}, Handle: api.Do(a.history)},
		{Name: "titles.lock", Method: http.MethodPut, Path: "/api/titles/{title}/lock", Needs: editSubs, About: "Locks one language of a title or of one of its videos, so that nothing is searched or replaced, or frees it.", Codes: []api.Code{noTitle, noVideo, noLanguage}, Handle: api.Do(a.lock)},
		{
			Name: "offers.list", Method: http.MethodPost, Path: "/api/titles/{title}/videos/{video}/offers", Needs: fetchSubs, Hold: 2 * time.Minute,
			About: "Asks every site what it has for a video in one language and kind, and saves nothing. It mostly takes some seconds, and half a minute where a site is slow. Only you can take one of the offers, for half an hour.",
			Codes: append(slices.Clone(video), noLanguage), Handle: api.Do(a.listOffers),
		},
		{
			Name: "offers.take", Method: http.MethodPost, Path: "/api/titles/{title}/videos/{video}/offers/{offer}", Needs: fetchSubs, Hold: 5 * time.Minute,
			About: "Fetches an offer you chose, times it, saves it and locks it, so that the app leaves it alone. One the app had saved by itself is replaced. Send no body.",
			Codes: append(slices.Clone(video), noOffer), Handle: api.Do(a.takeOffer),
		},
		{
			Name: "subtitles.upload", Method: http.MethodPost, Path: "/api/titles/{title}/videos/{video}/subtitles", Needs: editSubs, MaxBody: disk.MaxText,
			About: "Saves a subtitle of your own beside a video, as it is, and locks it.", Codes: append(slices.Clone(video), notSubtitle, noLanguage, busy), Handle: api.Do(a.upload),
		},
		{
			Name: "subtitles.delete", Method: http.MethodDelete, Path: "/api/titles/{title}/videos/{video}/subtitles/{subtitle}", Needs: editSubs, MayNeed: []string{deleteAny},
			About: "Deletes a subtitle file. One the app did not save needs subtitles.delete.", Codes: append(slices.Clone(video), noSubtitle, busy, api.Changed), Handle: api.Do(a.deleteSubtitle),
		},
		{Name: "choices.list", Method: http.MethodGet, Path: "/api/choices", Needs: readLibrary, About: "What the app would have saved while search.by_itself says choose, the newest first: fetched and timed, but not put beside the video.", Shows: []string{titlesKind}, Handle: api.Do(a.listChoices)},
		{Name: "choices.text", Method: http.MethodGet, Path: "/api/titles/{title}/videos/{video}/choice", Needs: readLibrary, About: "The content of a choice, as it would have been saved.", Codes: append(slices.Clone(video), noSubtitle, noLanguage), Handle: api.Do(a.readChoice)},
		{Name: "subtitles.text", Method: http.MethodGet, Path: "/api/titles/{title}/videos/{video}/subtitles/{subtitle}", Needs: readLibrary, About: "The content of a subtitle.", Codes: append(slices.Clone(video), noSubtitle, api.Changed), Handle: api.Do(a.readSubtitle)},
		{
			Name: "timings.propose", Method: http.MethodPost, Path: "/api/titles/{title}/videos/{video}/subtitles/{subtitle}/proposal", Needs: editSubs, Hold: 15 * time.Minute,
			About: "Measures how a subtitle would fit its video better, and changes nothing. It can take minutes.", Codes: append(slices.Clone(video), noSubtitle, notSubtitle, otherCut, api.Changed), Handle: api.Do(a.proposeTiming),
		},
		{
			Name: "timings.save", Method: http.MethodPost, Path: "/api/titles/{title}/videos/{video}/subtitles/{subtitle}/timing", Needs: editSubs,
			About: "Moves a subtitle and locks it. One the app did not save belongs to it from then on.", Codes: append(slices.Clone(video), noSubtitle, notSubtitle, badTiming, busy, api.Changed), Handle: api.Do(a.saveTiming),
		},
		{
			Name: "timings.reset", Method: http.MethodPost, Path: "/api/titles/{title}/videos/{video}/subtitles/{subtitle}/original", Needs: editSubs,
			About: "Gives a subtitle the timing back that its maker gave it, before the app or a person changed it.", Codes: append(slices.Clone(video), noSubtitle, notSubtitle, noOriginal, badTiming, busy, api.Changed), Handle: api.Do(a.resetTiming),
		},
		{Name: "sources.list", Method: http.MethodGet, Path: "/api/sources", Needs: readLibrary, About: "The sources, when they were read, and what of theirs could not be placed.", Shows: []string{titlesKind}, Handle: api.Do(a.listSources)},
		{Name: "sites.list", Method: http.MethodGet, Path: "/api/sites", Needs: seeSettings, About: "Every site the app knows, and how those that are on are doing.", Shows: []string{sitesKind}, Handle: api.Do(a.listSites)},
		{Name: "sites.restart", Method: http.MethodPost, Path: "/api/sites/{site}/restart", Needs: editConnections, About: "Lets a site that refused the key go on with the same key.", Codes: []api.Code{noSuchSite}, Handle: api.Do(a.restartSite)},
		jobcalls.Start(a.runner, searchJob, "/api/searches", fetchSubs, "Searches everything that is missing of one title, or of one season or video of it, also at sites that had nothing lately. The app chooses and locks nothing; to choose yourself use offers.list.",
			func(ctx context.Context, in searchFor) (string, any, error) {
				titles, err := a.store.TitlesByID(ctx, store.ID(in.Body.Title))
				if err == nil && len(titles) == 0 {
					err = api.Refuse(noTitle, "")
				}
				if err == nil && in.Body.Video != "" {
					_, _, err = a.find(ctx, in.Body.Title, in.Body.Video)
				}
				return in.target(), api.Caller(ctx).ID, err
			}, noTitle, noVideo),
		jobcalls.Start(a.runner, readJob, "/api/sources/reads", scanLibrary, "Reads the whole list of a source again.",
			func(_ context.Context, in readSource) (string, any, error) {
				if _, names := a.now(); !slices.Contains(names, in.Body.Source) {
					return "", nil, api.Refuse(noSource, "")
				}
				return in.Body.Source, in.Body.Emptied, nil
			}, noSource),
		jobcalls.Start(a.runner, lookJob, "/api/looks", scanLibrary, "Looks at every media folder again.",
			func(context.Context, none) (string, any, error) { return "", nil, nil }),
	}
}

var noSource = api.Code{Name: "no_such_source", Status: http.StatusNotFound, About: "No source of this name stands in the settings."}
