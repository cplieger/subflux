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
	noLanguage  = api.Code{Name: "no_language", Status: http.StatusBadRequest, About: "Send a language tag a subtitle can have, such as fr or pt-BR."}
)

func translate(err error) *api.Error {
	for _, t := range []struct {
		is   error
		code api.Code
	}{
		{search.ErrNotReady, notReady}, {search.ErrNoOffer, noOffer}, {search.ErrLanguage, noLanguage},
		{disk.ErrAway, mediaAway}, {disk.ErrVideoGone, notReady}, {disk.ErrOtherVideo, notReady}, {disk.ErrChanged, api.Changed},
		{store.ErrBusy, busy}, {store.ErrNotOurs, api.Changed}, {timing.ErrFormatUnsupported, notSubtitle},
		{store.ErrUnknownVideo, notReady}, {store.ErrResting, notReady}, {store.ErrClash, notReady}, {store.ErrOtherEpisode, notReady},
	} {
		if errors.Is(err, t.is) {
			return api.Refuse(t.code, "")
		}
	}
	return nil
}

// Speech is a language and what a subtitle in it is for.
type Speech struct {
	// A language tag, such as "fr" or "pt-BR". Empty where nobody knows it.
	Language string       `json:"language"`
	Kind     SubtitleKind `json:"kind"`
}

func speechOf(s store.Speech) Speech { return Speech{Language: s.Lang, Kind: kindOf(s.Kind)} }

// Title is a film as a list shows it.
type Title struct {
	// Its kind and number in the public list, such as "movie-tmdb-603".
	ID   string `json:"id"`
	Name string `json:"name"`
	Year int    `json:"year,omitempty"`
	// The names of the sources that have it.
	Sources []string `json:"sources"`
	Videos  int      `json:"videos"`
	// How many wanted subtitles are missing, those that are locked not counted.
	Missing int `json:"missing"`
	// How many videos nothing can be said of now.
	Unknown int `json:"unknown"`
	// A tag in its source says to leave it alone.
	LeftOut bool `json:"left_out"`
}

// Want is a subtitle the settings ask for.
type Want struct {
	Speech
	// Whether it is there, there in a close form, missing, or not known.
	Have HaveWord `json:"have"`
	// Locked: it stays as it is, and nothing is searched.
	Locked bool `json:"locked"`
	// What the last search since the start of the app came to, left out if there
	// was none.
	Last *LastSearch `json:"last,omitempty"`
}

// LastSearch is what a search came to.
type LastSearch struct {
	At time.Time `json:"at"`
	// Empty when something was saved.
	Why  WhyWord `json:"why"`
	Site string  `json:"site,omitempty"`
}

// HaveWord says what there is of a wanted subtitle.
type HaveWord string

// Values lists the words.
func (HaveWord) Values() []string {
	return []string{string(library.There), string(library.Close), string(library.Missing), string(library.Unknown)}
}

// WhyWord says why nothing was saved.
type WhyWord string

// Values lists the words.
func (WhyWord) Values() []string {
	return []string{
		"", string(search.Unconfirmed), string(search.OtherForm), string(search.OtherCut), string(search.BeforeRelease), string(search.TooFar),
		string(search.Unreadable), string(search.GoneThere), string(search.SiteFailed), string(search.NotSaved), string(search.Nothing),
		string(search.Waiting), string(search.Tried), string(search.LookOnly), string(search.WaitsDisk), string(search.NoSites), string(search.Failed),
	}
}

// StateWord says why nothing can be said or done for a video. Empty is ready.
type StateWord string

// Values lists the words.
func (StateWord) Values() []string {
	return []string{string(library.Ready), string(library.NotLooked), string(library.Away), string(library.Gone), string(library.Shared), string(library.NotRead)}
}

// Video is one file of a title.
type Video struct {
	// A checksum of its path.
	ID     string    `json:"id"`
	Source string    `json:"source"`
	Path   string    `json:"path"`
	State  StateWord `json:"state"`
	Wants  []Want    `json:"wants"`
	// The subtitle files beside it.
	Subtitles []Subtitle `json:"subtitles"`
	// Files the app saved that are not where they were, while it is not certain
	// where they are.
	Lost []string `json:"lost"`
	// The subtitles inside it.
	Tracks []Track `json:"tracks"`
}

// Subtitle is a file beside a video.
type Subtitle struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Speech
	Bytes int64 `json:"bytes"`
	// Saved by the app. Else it is somebody else's, and never changed by itself.
	Ours bool `json:"ours"`
	// Changes with the content. Send it to delete the file. Left out for files of
	// others, which are not read.
	Checksum string     `json:"checksum,omitempty"`
	Site     string     `json:"site,omitempty"`
	Release  string     `json:"release,omitempty"`
	Saved    *time.Time `json:"saved,omitempty"`
	// Nobody could check that its timing fits.
	Doubtful bool `json:"doubtful,omitempty"`
	// It may be a file of ours that was given another name.
	Maybe bool `json:"maybe,omitempty"`
	// A change of it waits for the disk.
	Waits bool `json:"waits,omitempty"`
}

// Track is a subtitle inside a video.
type Track struct {
	Speech
	Format string `json:"format"`
	Title  string `json:"title,omitempty"`
}

// TitleDetail is a film with its videos.
type TitleDetail struct {
	Title
	Detail []Video `json:"files"`
}

// Showing filters the list of titles.
type Showing string

// Values lists the filters.
func (Showing) Values() []string { return []string{"all", "missing", "unknown"} }

type titlesList struct {
	api.Page
	// Only titles with something missing, or with videos nothing is known of.
	Show Showing `query:"show,optional"`
	// Only titles whose name holds this.
	Text string `query:"text,optional" max:"200"`
	// Only titles that miss this language.
	Language string `query:"language,optional" max:"35"`
}

func nameOf(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:8])
}

// overview is every title once, whatever number of sources has it.
func (a *app) overview(ctx context.Context, lang string) ([]Title, error) {
	at := map[store.ID]int{}
	var out []Title
	err := a.eachTitle(ctx, func(t *store.Title, videos []library.Video) {
		if t.ID == "" {
			return
		}
		i, known := at[t.ID]
		if !known {
			i = len(out)
			at[t.ID] = i
			out = append(out, Title{ID: string(t.ID), Name: t.Name, Year: t.Year, Sources: []string{}, LeftOut: t.LeftOut})
		}
		line := &out[i]
		line.Sources = append(line.Sources, t.Source)
		line.LeftOut = line.LeftOut && t.LeftOut
		line.Videos += len(videos)
		for j := range videos {
			missing := 0
			for _, w := range videos[j].Wants {
				if w.Have == library.Missing && !w.Locked && (lang == "" || w.Lang == lang) {
					missing++
				}
			}
			if !t.LeftOut {
				line.Missing += missing
			}
			if videos[j].State != library.Ready {
				line.Unknown++
			}
		}
	})
	slices.SortFunc(out, func(a, b Title) int {
		return cmp.Or(cmp.Compare(b.Missing, a.Missing), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
	})
	return out, err
}

func (a *app) listTitles(ctx context.Context, in titlesList) (api.List[Title], error) {
	lang := ""
	if in.Language != "" {
		tag, ok := language.Parse(in.Language)
		if !ok {
			return api.List[Title]{}, api.Faulty("query.language", "not_allowed")
		}
		lang = tag.String()
	}
	all, err := a.overview(ctx, lang)
	if err != nil {
		return api.List[Title]{}, err
	}
	counts := map[string]int{"all": len(all)}
	text := strings.ToLower(in.Text)
	kept := all[:0]
	for i := range all {
		t := &all[i]
		if t.Missing > 0 {
			counts["missing"]++
		}
		if t.Unknown > 0 {
			counts["unknown"]++
		}
		if in.Show == "missing" && t.Missing == 0 || in.Show == "unknown" && t.Unknown == 0 || !strings.Contains(strings.ToLower(t.Name), text) ||
			lang != "" && t.Missing == 0 {
			continue
		}
		kept = append(kept, *t)
	}
	out := api.List[Title]{Items: []Title{}, Counts: map[string]map[string]int{"show": counts}}
	total := len(kept)
	out.Total = &total
	from := 0
	if in.Position != "" { // the title after which the page begins
		if from = slices.IndexFunc(kept, func(t Title) bool { return t.ID == in.Position }) + 1; from == 0 {
			return api.List[Title]{}, api.Refuse(api.InvalidNext, "")
		}
	}
	to := min(from+in.Limit, total)
	out.Items = append(out.Items, kept[from:to]...)
	if to < total {
		out.Next = &kept[to-1].ID
	}
	_, out.Missing = a.unreached()
	return out, nil
}

// unreached are the sources that did not answer the last time.
func (a *app) unreached() (all bool, names []string) {
	for _, p := range a.problems.Open() {
		if p.Code == sourceAway {
			names = append(names, p.ID)
		}
	}
	return len(names) == 0, names
}

type titleRef struct {
	Title string `path:"title" max:"100"`
}

func (a *app) getTitle(ctx context.Context, in titleRef) (TitleDetail, error) {
	titles, err := a.store.TitlesByID(ctx, store.ID(in.Title))
	if err != nil {
		return TitleDetail{}, err
	}
	if len(titles) == 0 {
		return TitleDetail{}, api.Refuse(noTitle, "")
	}
	locks, err := a.lib.Locks(ctx)
	if err != nil {
		return TitleDetail{}, err
	}
	first := &titles[0]
	out := TitleDetail{Detail: []Video{}, ID: in.Title, Name: first.Name, Year: first.Year, Sources: []string{}, LeftOut: true}
	for i := range titles {
		t := &titles[i]
		out.Sources = append(out.Sources, t.Source)
		out.LeftOut = out.LeftOut && t.LeftOut
		videos, err := a.lib.Videos(ctx, t, locks)
		if err != nil {
			return TitleDetail{}, err
		}
		for j := range videos {
			v := a.video(t, &videos[j])
			for _, w := range v.Wants {
				if w.Have == HaveWord(library.Missing) && !w.Locked && !t.LeftOut {
					out.Missing++
				}
			}
			if v.State != "" {
				out.Unknown++
			}
			out.Detail = append(out.Detail, v)
		}
	}
	out.Videos = len(out.Detail)
	return out, nil
}

func (a *app) video(t *store.Title, v *library.Video) Video {
	out := Video{ID: nameOf(v.Path), Source: t.Source, Path: v.Path, State: StateWord(v.State), Wants: []Want{}, Subtitles: []Subtitle{}, Lost: []string{}, Tracks: []Track{}}
	a.mu.Lock()
	last := a.last[v.Path]
	a.mu.Unlock()
	for _, w := range v.Wants {
		one := Want{Speech: speechOf(w.Speech), Have: HaveWord(w.Have), Locked: w.Locked}
		for _, o := range last.outcomes {
			if o.Speech == w.Speech {
				one.Last = &LastSearch{At: last.at, Why: WhyWord(o.Why), Site: o.Site}
			}
		}
		out.Wants = append(out.Wants, one)
	}
	for i := range v.Files {
		f := &v.Files[i]
		s := Subtitle{ID: nameOf(f.Path), Name: filepath.Base(f.Path), Speech: speechOf(f.Speech), Bytes: f.Size, Maybe: f.Maybe, Waits: f.Waits}
		if o := f.Ours; o != nil {
			s.Ours, s.Checksum, s.Site, s.Release, s.Saved, s.Doubtful = true, o.SHA256, o.Site, o.Release, &o.Saved, o.Doubtful
		}
		out.Subtitles = append(out.Subtitles, s)
	}
	for i := range v.Lost {
		out.Lost = append(out.Lost, filepath.Base(v.Lost[i].Path))
	}
	for i := range v.Tracks.List {
		if t := &v.Tracks.List[i]; !t.Sound {
			out.Tracks = append(out.Tracks, Track{Speech: speechOf(t.Speech), Format: t.Codec, Title: t.Title})
		}
	}
	return out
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

// Offer is a subtitle a site has.
type Offer struct {
	ID      string `json:"id"`
	Site    string `json:"site"`
	Release string `json:"release"`
	Speech
	// How near its release is to that of the video: conflict, other, same_source,
	// same_release or exact.
	Fit string `json:"fit"`
	// Why the app would not take it by itself; empty if it would.
	Why WhyWord `json:"why"`
	// What became of it for this video before; left out if it was never fetched.
	Before string `json:"before,omitempty"`
	// Translated by a machine.
	Machine bool `json:"machine"`
}

// SiteAnswer is how one site answered.
type SiteAnswer struct {
	Site  string     `json:"site"`
	State AnswerWord `json:"state"`
	Count int        `json:"count"`
	// When a site that rests is asked again.
	Until *time.Time `json:"until,omitempty"`
	// What went wrong, or what the site lacks.
	Text string `json:"text,omitempty"`
}

// AnswerWord says how a site answered.
type AnswerWord string

// Values lists the words.
func (AnswerWord) Values() []string {
	return []string{string(search.Answered), string(search.Resting), string(search.Refused), string(search.Broken), string(search.NotAsked)}
}

// Offers are what the sites have, the best first, and how each site answered.
type Offers struct {
	Items []Offer      `json:"items"`
	Sites []SiteAnswer `json:"sites"`
}

type offersOf struct {
	videoRef
	Body Speech
}

func (a *app) listOffers(ctx context.Context, in offersOf) (Offers, error) {
	t, path, err := a.find(ctx, in.Title, in.Video)
	if err != nil {
		return Offers{}, err
	}
	offers, answers, err := a.engine.Offers(ctx, t, path, store.Speech{Lang: in.Body.Language, Kind: in.Body.Kind.stored()}, api.Caller(ctx).ID)
	if err != nil {
		return Offers{}, err
	}
	out := Offers{Items: []Offer{}, Sites: []SiteAnswer{}}
	for i := range offers {
		o := &offers[i]
		out.Items = append(out.Items, Offer{
			ID: o.ID, Site: o.Site, Release: o.Release, Speech: speechOf(o.Speech), Fit: o.Fit, Why: WhyWord(o.Why), Before: o.Before, Machine: o.Machine,
		})
	}
	for _, s := range answers {
		one := SiteAnswer{Site: s.Site, State: AnswerWord(s.State), Count: s.Count, Text: s.Text}
		if !s.Until.IsZero() {
			one.Until = &s.Until
		}
		out.Sites = append(out.Sites, one)
	}
	a.watchSites()
	return out, nil
}

// Saved is what became of one subtitle.
type Saved struct {
	// The name of the file, empty if none was saved.
	Name string `json:"name"`
	// Why nothing was saved; empty if it was. waits_disk: it is written down and
	// saved as soon as the disk allows.
	Why WhyWord `json:"why"`
}

func (a *app) savedAs(t *store.Title, o *search.Outcome) Saved {
	a.titles.Changed(string(t.ID))
	out := Saved{Why: WhyWord(o.Why)}
	if o.Path != "" {
		out.Name = filepath.Base(o.Path)
	}
	return out
}

type offerRef struct {
	videoRef
	Offer string `path:"offer" max:"40"`
}

func (a *app) takeOffer(ctx context.Context, in offerRef) (Saved, error) {
	t, path, err := a.find(ctx, in.Title, in.Video)
	if err != nil {
		return Saved{}, err
	}
	got, err := a.engine.Take(ctx, t, path, in.Offer, api.Caller(ctx).ID)
	if err != nil {
		return Saved{}, err
	}
	return a.savedAs(t, &got), nil
}

type upload struct {
	videoRef
	Language string       `query:"language" max:"35"`
	Kind     SubtitleKind `query:"kind,optional"`
	Body     api.Upload
}

func (a *app) upload(ctx context.Context, in upload) (Saved, error) {
	t, path, err := a.find(ctx, in.Title, in.Video)
	if err != nil {
		return Saved{}, err
	}
	text, err := io.ReadAll(in.Body)
	if err != nil {
		return Saved{}, err
	}
	got, err := a.engine.Upload(ctx, t, path, store.Speech{Lang: in.Language, Kind: cmp.Or(in.Kind, Plain).stored()}, text, api.Caller(ctx).ID)
	if err != nil {
		return Saved{}, err
	}
	return a.savedAs(t, &got), nil
}

type deletion struct {
	videoRef
	Subtitle string `path:"subtitle" max:"16"`
	// The checksum the subtitle was shown with. Needed for one the app saved.
	Checksum string `query:"checksum,optional" max:"64"`
}

func (a *app) deleteSubtitle(ctx context.Context, in deletion) (api.None, error) {
	t, path, err := a.find(ctx, in.Title, in.Video)
	if err != nil {
		return api.None{}, err
	}
	if _, err := a.lib.Look(ctx, folderOf(path)); err != nil {
		return api.None{}, err
	}
	v, err := a.lib.Video(ctx, t, path, nil)
	if err != nil {
		return api.None{}, err
	}
	i := slices.IndexFunc(v.Files, func(f disk.Found) bool { return nameOf(f.Path) == in.Subtitle })
	if i < 0 {
		return api.None{}, api.Refuse(noSubtitle, "")
	}
	f := &v.Files[i]
	sum := in.Checksum
	if f.Ours == nil {
		if err := api.May(ctx, deleteAny); err != nil {
			return api.None{}, err
		}
		if _, now, err := a.disk.Read(f.Path); err != nil {
			return api.None{}, err
		} else if sum == "" {
			sum = now
		}
	}
	p := &store.Plan{
		At: time.Now().UTC(), Job: store.Delete, Path: f.Path, SHA256: sum, Video: path,
		Tell: []store.Event{{At: time.Now().UTC(), Speech: f.Speech, What: "deleted", Path: f.Path, Of: v.Of, ByHand: true}},
	}
	if err := a.disk.Do(ctx, p); err != nil && !errors.Is(err, disk.ErrWaits) {
		return api.None{}, err
	}
	_, err = a.lib.Look(ctx, folderOf(path))
	a.titles.Changed(string(t.ID))
	return api.None{}, err
}

type lockOf struct {
	titleRef
	Body LockEdit
}

// LockEdit says what of a title stays as it is.
type LockEdit struct {
	Speech
	// Locked or free.
	Locked bool `json:"locked"`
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
	l := store.Lock{At: time.Now().UTC(), By: api.Caller(ctx).ID, Title: store.ID(in.Title), Lang: tag.String(), Kind: in.Body.Kind.stored()}
	if in.Body.Locked {
		err = a.store.SetLocks(ctx, l)
	} else {
		err = a.store.EndLocks(ctx, l)
	}
	a.titles.Changed(in.Title)
	return api.None{}, err
}

// Line is one line of the history of a title.
type Line struct {
	At time.Time `json:"at"`
	Speech
	// saved, not_saved, deleted, removed_by_other or changed_by_other.
	What    string `json:"what"`
	Name    string `json:"name,omitempty"`
	Site    string `json:"site,omitempty"`
	Release string `json:"release,omitempty"`
	// A person did it.
	ByHand bool `json:"by_hand"`
}

// History is the last lines of a title, the newest first.
type History struct {
	Items []Line `json:"items"`
}

func (a *app) history(ctx context.Context, in titleRef) (History, error) {
	list, err := a.store.History(ctx, store.ID(in.Title), 200)
	if err != nil {
		return History{}, err
	}
	out := History{Items: []Line{}}
	for i := range list {
		e := &list[i]
		one := Line{At: e.At, Speech: speechOf(e.Speech), What: e.What, Site: e.Site, Release: e.Release, ByHand: e.ByHand}
		if e.Path != "" {
			one.Name = filepath.Base(e.Path)
		}
		out.Items = append(out.Items, one)
	}
	return out, nil
}

// Source is one server that says which titles there are.
type Source struct {
	Name string `json:"name"`
	// It answered the last time.
	Reached bool `json:"reached"`
	// When its whole list was last read; left out if it never was.
	Whole  *time.Time `json:"whole,omitempty"`
	Titles int        `json:"titles"`
	// Titles without a number in the public list. Nothing is searched for them.
	NotPlaced []string `json:"not_placed"`
}

// Sources are all of them.
type Sources struct {
	Items []Source `json:"items"`
}

type none struct{}

func (a *app) listSources(ctx context.Context, _ none) (Sources, error) {
	_, names := a.now()
	_, away := a.unreached()
	out := Sources{Items: []Source{}}
	for _, name := range names {
		mark, err := a.store.SourceOf(ctx, name)
		if err != nil {
			return Sources{}, err
		}
		titles, err := a.store.Titles(ctx, name)
		if err != nil {
			return Sources{}, err
		}
		s := Source{Name: name, Reached: !slices.Contains(away, name), Titles: len(titles), NotPlaced: []string{}}
		if !mark.Whole.IsZero() {
			s.Whole = &mark.Whole
		}
		for i := range titles {
			if titles[i].ID == "" && len(s.NotPlaced) < 100 {
				s.NotPlaced = append(s.NotPlaced, titles[i].Name)
			}
		}
		out.Items = append(out.Items, s)
	}
	return out, nil
}

// SiteState is a site as it stands.
type SiteState struct {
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

// SiteStates are all sites the app knows.
type SiteStates struct {
	Items []SiteState `json:"items"`
}

func (a *app) listSites(context.Context, none) (SiteStates, error) {
	out := SiteStates{Items: []SiteState{}}
	a.mu.Lock()
	set := a.sites
	a.mu.Unlock()
	for i := range a.settings.sites {
		e := &a.settings.sites[i].entry
		s := SiteState{Name: string(e.ID), About: e.Summary, Credit: e.Credit.Text, CreditURL: e.Credit.URL}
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
	}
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
		{Name: "titles.list", Method: http.MethodGet, Path: "/api/titles", Needs: readLibrary, About: "All titles, those that miss most first.", Shows: []string{"titles"}, Handle: api.Do(a.listTitles)},
		{Name: "titles.get", Method: http.MethodGet, Path: "/api/titles/{title}", Needs: readLibrary, About: "One title: its videos, what lies beside and inside them, and what is missing.", Codes: []api.Code{noTitle}, Shows: []string{"titles"}, Handle: api.Do(a.getTitle)},
		{Name: "titles.history", Method: http.MethodGet, Path: "/api/titles/{title}/history", Needs: readLibrary, About: "What happened to the subtitles of a title.", Shows: []string{"titles"}, Handle: api.Do(a.history)},
		{Name: "titles.lock", Method: http.MethodPut, Path: "/api/titles/{title}/lock", Needs: editSubs, About: "Locks one language of a title, so that nothing is searched or replaced, or frees it.", Codes: []api.Code{noTitle, noLanguage}, Handle: api.Do(a.lock)},
		{
			Name: "offers.list", Method: http.MethodPost, Path: "/api/titles/{title}/videos/{video}/offers", Needs: fetchSubs, Hold: 2 * time.Minute,
			About: "Asks every site what it has for a video in one language. It takes up to half a minute. Only you can take one of the offers, for half an hour.",
			Codes: append(slices.Clone(video), noLanguage), Handle: api.Do(a.listOffers),
		},
		{
			Name: "offers.take", Method: http.MethodPost, Path: "/api/titles/{title}/videos/{video}/offers/{offer}", Needs: fetchSubs, Hold: 5 * time.Minute,
			About: "Fetches an offer, times it, saves it and locks it. One the app had saved by itself is replaced.",
			Codes: append(slices.Clone(video), noOffer, notSubtitle, busy), Handle: api.Do(a.takeOffer),
		},
		{
			Name: "subtitles.upload", Method: http.MethodPost, Path: "/api/titles/{title}/videos/{video}/subtitles", Needs: editSubs, MaxBody: disk.MaxText,
			About: "Saves a subtitle of your own beside a video, as it is, and locks it.", Codes: append(slices.Clone(video), notSubtitle, noLanguage, busy), Handle: api.Do(a.upload),
		},
		{
			Name: "subtitles.delete", Method: http.MethodDelete, Path: "/api/titles/{title}/videos/{video}/subtitles/{subtitle}", Needs: editSubs, MayNeed: []string{deleteAny},
			About: "Deletes a subtitle file. One the app did not save needs subtitles.delete.", Codes: append(slices.Clone(video), noSubtitle, busy, api.Changed), Handle: api.Do(a.deleteSubtitle),
		},
		{Name: "sources.list", Method: http.MethodGet, Path: "/api/sources", Needs: readLibrary, About: "The sources, when they were read, and what of theirs could not be placed.", Shows: []string{"titles"}, Handle: api.Do(a.listSources)},
		{Name: "sites.list", Method: http.MethodGet, Path: "/api/sites", Needs: seeSettings, About: "Every site the app knows, and how those that are on are doing.", Shows: []string{"sites"}, Handle: api.Do(a.listSites)},
		{Name: "sites.restart", Method: http.MethodPost, Path: "/api/sites/{site}/restart", Needs: editConnections, About: "Lets a site that refused the key go on with the same key.", Codes: []api.Code{noSuchSite}, Handle: api.Do(a.restartSite)},
		jobcalls.Start(a.runner, searchJob, "/api/searches", fetchSubs, "Searches everything that is missing of one title, also at sites that had nothing lately.",
			func(ctx context.Context, in searchFor) (string, any, error) {
				titles, err := a.store.TitlesByID(ctx, store.ID(in.Body.Title))
				if err == nil && len(titles) == 0 {
					err = api.Refuse(noTitle, "")
				}
				return in.Body.Title, api.Caller(ctx).ID, err
			}, noTitle),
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
