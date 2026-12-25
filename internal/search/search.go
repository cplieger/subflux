// Package search finds subtitles for videos: it asks the sites, judges what they
// offer, times the best against the video and saves it.
package search

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cplieger/go/outbound/site"
	"github.com/cplieger/subflux/internal/align"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/episodematch"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/sites"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/timing"
)

// Why is why something was not done, a word of a fixed list.
type Why string

// The words. The first ones are said of a candidate, by which a person may still
// take it, the next of one that was fetched, the last of a whole search.
const (
	Unconfirmed   Why = "unconfirmed"     // it is not certain that it is for this title
	OtherForm     Why = "other_form"      // another form of the language than asked for
	OtherCut      Why = "other_cut"       // for another cut of the film
	BeforeRelease Why = "before_release"  // for a recording from before the release
	TooFar        Why = "release_too_far" // its release is further away than the settings allow

	PartOnly Why = "part_only" // for some of the episodes of the video only

	Unreadable Why = "unreadable"  // what came is no subtitle
	NotCertain Why = "not_certain" // nobody can say that what came is for this title or episode
	GoneThere  Why = "gone"        // the site has it no more
	SiteFailed Why = "site_failed" // the site did not hand it out now
	NotSaved   Why = "not_saved"   // it could not be put beside the video

	Nothing   Why = "nothing_found"
	Waiting   Why = "waiting"    // no site is asked again so soon
	Tried     Why = "all_tried"  // what the sites have was tried before
	LookOnly  Why = "look_only"  // the settings say that nothing is saved
	WaitsDisk Why = "waits_disk" // it is written down and saved when the disk allows
	NoSites   Why = "no_sites"   // none is switched on that has such titles
	Failed    Why = "sites_failed"
)

// ErrNotReady is a video for which nothing can be searched now. The State of the
// video says why.
var ErrNotReady = errors.New("nothing can be searched for this video now")

// Settings is what a search goes by.
type Settings struct {
	Languages language.Policy
	Sites     *sites.Set
	LeastOf   map[language.Tag]rank.Fit // for one language, else Least
	Inform    []string                  // who is told of a new subtitle
	Timing    timing.Config
	Least     rank.Fit
	Clean     timing.CleanOptions
	LookOnly  bool // without a person, fetch and time but save nothing beside a video
}

func (s *Settings) least(t language.Tag) rank.Fit {
	if f, own := s.LeastOf[t]; own {
		return f
	}
	return s.Least
}

// Orders says how a series is numbered elsewhere.
type Orders interface {
	Of(ctx context.Context, tvdb uint64, episodes []uint64) (store.Orders, bool, error)
}

// Engine searches. Make it with New.
type Engine struct {
	store  *store.Store
	lib    *library.Library
	disk   *disk.Disk
	align  *align.Aligner
	log    *slog.Logger
	busy   map[string]*sync.Mutex
	offers map[string]*held
	packs  packs
	orders Orders
	set    Settings
	mu     sync.Mutex
}

// New is an Engine without sites. Give it some with Set. Without orders it takes the
// numbers in every name as those of the series.
func New(st *store.Store, lib *library.Library, d *disk.Disk, a *align.Aligner, o Orders, log *slog.Logger) *Engine {
	return &Engine{orders: o, store: st, lib: lib, disk: d, align: a, log: log, busy: map[string]*sync.Mutex{}, offers: map[string]*held{}, set: Settings{Sites: &sites.Set{}}}
}

// Set brings it to the settings. What runs goes on with the old ones; close the
// old sites when it has ended.
func (e *Engine) Set(s Settings) { //nolint:gocritic // its own copy
	e.mu.Lock()
	defer e.mu.Unlock()
	e.set = s
	clear(e.offers) // their sites are the old ones
}

// alone waits until nobody else searches for video.
func (e *Engine) alone(video string) (done func()) {
	e.mu.Lock()
	m := e.busy[video]
	if m == nil {
		m = &sync.Mutex{}
		e.busy[video] = m
	}
	e.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// run is one search for one video.
type run struct {
	title   *store.Title
	tries   map[string]store.Try // by site and key
	who     string               // the person who asked, empty for nobody
	chose   bool                 // they chose this very subtitle
	release rank.Release
	video   library.Video
	subject subject
	query   provider.Query
	set     Settings
}

// Outcome is what became of one subtitle that was searched for.
type Outcome struct {
	store.Speech
	Path  string // where it was saved, or will be
	Site  string
	Why   Why // empty: saved
	Waits bool
}

// Search looks for everything that is missing beside the video at path of t. For
// who, a person, also the sites are asked that had nothing lately.
func (e *Engine) Search(ctx context.Context, t *store.Title, path, who string) ([]Outcome, error) {
	defer e.alone(path)()
	r, err := e.begin(ctx, t, path, who)
	if err != nil {
		return nil, err
	}
	wants, err := e.toFind(ctx, r)
	if err != nil || len(wants) == 0 {
		return nil, err
	}
	err = e.readOrders(ctx, r)
	if err != nil {
		return nil, err
	}
	waits, err := e.waits(ctx, r)
	if err != nil {
		return nil, err
	}
	asks := r.asks(wants, waits)
	e.ask(ctx, r, asks)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	out := make([]Outcome, len(wants))
	found := make([][]offer, len(wants))
	for i := range wants {
		found[i] = r.offers(&wants[i], asks)
	}
	if rerr := e.remember(ctx, r, wants, asks, found); rerr != nil {
		return nil, rerr
	}
	for i := range wants {
		if out[i], err = e.take(ctx, r, &wants[i], found[i]); err != nil {
			return out[:i], err
		}
		if out[i].Why == Nothing {
			out[i].Why = whyNothing(&wants[i], asks)
		}
	}
	return out, nil
}

// missing is what to search for.
func (r *run) missing() []want {
	var out []want
	for _, w := range r.video.Wants {
		if w.Have == library.Missing && !w.Locked {
			out = append(out, wantOf(w.Speech))
		}
	}
	return out
}

// toFind is what to search for, once it is certain that it can be saved.
func (e *Engine) toFind(ctx context.Context, r *run) ([]want, error) {
	wants, err := e.withoutWaiting(ctx, r.video.Path, r.missing())
	if err != nil || len(wants) == 0 || r.set.LookOnly && r.who == "" {
		return wants, err
	}
	if err := e.disk.CanWrite(r.video.Path); err != nil {
		return nil, fmt.Errorf("before anything is asked for: %w", err)
	}
	return wants, nil
}

// withoutWaiting is wants without those for which a subtitle waits for the disk.
func (e *Engine) withoutWaiting(ctx context.Context, path string, wants []want) ([]want, error) {
	plans, err := e.store.Plans(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(wants, func(w want) bool {
		return slices.ContainsFunc(plans, func(p store.Plan) bool {
			return p.Job == store.Save && p.Video == path && (p.Lock == w.Speech || p.After != nil && p.After.Speech == w.Speech)
		})
	}), nil
}

// begin looks at the video afresh and makes what every search needs.
func (e *Engine) begin(ctx context.Context, t *store.Title, path, who string) (*run, error) {
	if _, err := e.lib.Look(ctx, filepath.Dir(path)); err != nil {
		return nil, err
	}
	locks, err := e.lib.Locks(ctx)
	if err != nil {
		return nil, err
	}
	r := &run{title: t, who: who, tries: map[string]store.Try{}}
	if r.video, err = e.lib.Video(ctx, t, path, locks); err != nil {
		return nil, err
	}
	if r.video.State == library.NotRead {
		if err = e.lib.ReadTracks(ctx, path); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrNotReady, r.video.State, err)
		}
		if r.video, err = e.lib.Video(ctx, t, path, locks); err != nil {
			return nil, err
		}
	}
	if unready := r.ready(); unready != nil {
		return nil, unready
	}
	tries, err := e.store.TriesOf(ctx, path, r.video.Version)
	if err != nil {
		return nil, err
	}
	for i := range tries {
		r.tries[tries[i].Site+"\x00"+tries[i].Key] = tries[i]
	}
	e.mu.Lock()
	r.set = e.set
	e.mu.Unlock()
	r.describe()
	if r.subject.kind == media.Episode && len(r.subject.episodes) == 0 {
		return nil, fmt.Errorf("%w: its source changed its episodes", ErrNotReady)
	}
	return r, nil
}

// ready is an error for a video nothing can be searched for.
func (r *run) ready() error {
	switch {
	case r.video.State != library.Ready:
		return fmt.Errorf("%w: %s", ErrNotReady, r.video.State)
	case r.title.ID == "":
		return fmt.Errorf("%w: its title has no public number", ErrNotReady)
	case len(r.video.Of) == 0:
		return fmt.Errorf("%w: it is not a video of this title", ErrNotReady)
	case r.title.LeftOut && r.who == "":
		return fmt.Errorf("%w: its title is left out", ErrNotReady)
	}
	return nil
}

// describe says which title it is and which release the video is of.
func (r *run) describe() {
	t := r.title
	name := strings.TrimSuffix(filepath.Base(r.video.Path), filepath.Ext(r.video.Path))
	for _, f := range t.Files {
		if f.Path == r.video.Path && f.Release != "" {
			name = f.Release
		}
	}
	imdb, _ := strconv.ParseUint(strings.TrimPrefix(t.IMDb, "tt"), 10, 64)
	if t.IsSeries() {
		r.describeEpisode(name, imdb)
		return
	}
	number, _ := strconv.ParseUint(strings.TrimPrefix(string(t.ID), "movie-tmdb-"), 10, 64)
	r.release = rank.Read(name, media.Movie)
	r.subject = subject{titles: append([]string{t.Name}, t.Names...), year: t.Year, kind: media.Movie, identifying: media.TMDB}
	r.query = provider.Query{
		Video: name, Titles: r.subject.titles, Year: t.Year, Kind: media.Movie, Identifying: media.TMDB,
		External: media.ExternalIDs{TMDB: number, IMDb: imdb},
	}
}

// describeEpisode is describe for a video of a series. A site is asked for the
// first of its episodes.
func (r *run) describeEpisode(name string, imdb uint64) {
	t := r.title
	number, _ := strconv.ParseUint(strings.TrimPrefix(string(t.ID), "series-tvdb-"), 10, 64)
	r.release = rank.Read(name, media.Episode)
	r.subject = subject{
		titles: append([]string{t.Name}, t.Names...), year: t.Year, kind: media.Episode, identifying: media.TVDB,
		series: make(episodematch.Series, len(t.Episodes)),
	}
	today := time.Now().Format(time.DateOnly)
	for i := range t.Episodes {
		e := &t.Episodes[i]
		r.subject.series[i] = episodematch.Episode{
			Title: e.Name, Season: e.Season, Number: e.Number, Absolute: e.Absolute, Shown: e.Aired != "" && e.Aired <= today,
		}
		if slices.ContainsFunc(r.video.Of, func(o store.Of) bool { return o.Episode == e.Episode }) {
			r.subject.episodes = append(r.subject.episodes, i)
		}
	}
	if len(r.subject.episodes) == 0 {
		return
	}
	first := &t.Episodes[r.subject.episodes[0]]
	r.query = provider.Query{
		Video: name, Titles: r.subject.titles, Year: t.Year, Kind: media.Episode, Identifying: media.TVDB,
		External:  media.ExternalIDs{TVDB: number, TMDB: t.TMDB, IMDb: imdb},
		Numbering: media.Numbering{Season: first.Season, Episode: first.Number}, Absolute: first.Absolute, EpisodeTitle: first.Name,
	}
}

// readOrders notes which numbers of the series mean other episodes elsewhere. When
// that cannot be known, nothing is searched without a person.
func (e *Engine) readOrders(ctx context.Context, r *run) error {
	if r.subject.kind != media.Episode || e.orders == nil {
		return nil
	}
	own := make([]uint64, 0, len(r.title.Episodes))
	for i := range r.title.Episodes {
		if r.title.Episodes[i].File != "" {
			own = append(own, r.title.Episodes[i].TVDB)
		}
	}
	got, known, err := e.orders.Of(ctx, r.query.External.TVDB, own)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil && r.who == "":
		return fmt.Errorf("%w: how the series is numbered elsewhere could not be read: %w", ErrNotReady, err)
	case err != nil, !known, got.Partial, !r.agrees(&got):
		r.subject.unordered = true
	}
	r.subject.doubted = got.Doubted
	return nil
}

// agrees reports whether o has the episodes of the video where the title has them:
// one of the two can be older.
func (r *run) agrees(o *store.Orders) bool {
	return !slices.ContainsFunc(r.video.Of, func(of store.Of) bool {
		return !slices.ContainsFunc(o.Aired, func(n store.Numbered) bool { return n.TVDB == of.TVDB && n.Episode == of.Episode })
	})
}

// hash is the video's number at OpenSubtitles, which names the very file: its
// size and the sums of its first and last 64 KiB. It is 0 if it cannot be made.
func (e *Engine) hash(video string) uint64 {
	const block = 64 << 10
	f, v, err := e.disk.Open(video)
	if err != nil || v.Size < 2*block {
		if err == nil {
			_ = f.Close()
		}
		return 0
	}
	defer f.Close()
	sum := uint64(v.Size)
	buf := make([]byte, block)
	for _, at := range []int64{0, v.Size - block} {
		if n, err := f.ReadAt(buf, at); n < block {
			e.log.Warn("a video could not be read for its number at OpenSubtitles", "error", errorWithoutPath(err))
			return 0
		}
		for i := 0; i < block; i += 8 {
			sum += binary.LittleEndian.Uint64(buf[i:])
		}
	}
	return sum
}

func errorWithoutPath(err error) error {
	if p, ok := errors.AsType[*os.PathError](err); ok {
		return p.Err
	}
	return err
}

// again is how long a site is not asked again after it had nothing n times in a
// row: a week, doubled each time, three months at most.
func again(n int) time.Duration {
	const week, most = 7 * 24 * time.Hour, 91 * 24 * time.Hour
	if n > 4 {
		return most
	}
	return min(week<<max(n-1, 0), most)
}

type waitKey struct {
	store.Speech
	site string
}

// waits are those that are not over, for a site that has to wait for every
// episode of the video.
func (e *Engine) waits(ctx context.Context, r *run) (map[waitKey]store.Wait, error) {
	out := map[waitKey]store.Wait{}
	for _, of := range r.video.Of {
		list, err := e.store.WaitsOf(ctx, of.Place)
		if err != nil {
			return nil, err
		}
		for i := range list {
			out[waitKey{list[i].Speech, list[i].Site}] = list[i]
		}
	}
	return out, nil
}

// ask is what one site is asked, and what it answered.
type ask struct {
	site  *sites.Site
	langs []language.Tag
	wants []store.Speech // those it can serve and is asked for
	waits []store.Speech // those it had nothing for lately
	err   error
	cands []provider.Candidate
	empty map[store.Speech]int // how often it had nothing before
}

func (r *run) asks(wants []want, waits map[waitKey]store.Wait) []*ask {
	var out []*ask
	for i := range r.set.Sites.List {
		s := &r.set.Sites.List[i]
		if s.Entry.Kinds != nil && !slices.Contains(s.Entry.Kinds, r.subject.kind) {
			continue
		}
		a := &ask{site: s, empty: map[store.Speech]int{}}
		var tags []language.Tag
		for _, w := range wants {
			offered := r.set.Languages.AutoQuery([]language.Tag{w.tag}, s.Entry.Languages.Tags())
			if len(offered) == 0 {
				continue
			}
			had, waited := waits[waitKey{w.Speech, string(s.Entry.ID)}]
			if waited && had.Empty > 0 && r.who == "" && time.Since(had.Asked) < again(had.Empty) {
				a.waits = append(a.waits, w.Speech)
				continue
			}
			a.empty[w.Speech] = had.Empty
			a.wants, tags = append(a.wants, w.Speech), append(tags, w.tag)
		}
		a.langs = r.set.Languages.AutoQuery(tags, s.Entry.Languages.Tags())
		out = append(out, a)
	}
	return out
}

const (
	// patience is how long one site may take for its answer, the wait for its
	// turn included, and less when a person waits.
	patience       = 3 * time.Minute
	patiencePerson = 30 * time.Second
	// fetchTime is the same for one subtitle.
	fetchTime = 3 * time.Minute
)

// ask asks all sites at once. A site that failed keeps what it had answered.
func (e *Engine) ask(ctx context.Context, r *run, asks []*ask) {
	if slices.ContainsFunc(asks, func(a *ask) bool { return len(a.langs) > 0 }) {
		r.query.OSHash = e.hash(r.video.Path)
	}
	limit := patience
	if r.who != "" {
		limit, ctx = patiencePerson, site.First(ctx)
	}
	var all sync.WaitGroup
	for _, a := range asks {
		if len(a.langs) == 0 {
			continue
		}
		all.Go(func() {
			own, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			q := r.query
			q.Langs = a.langs
			a.cands, a.err = a.site.Search(own, q)
		})
	}
	all.Wait()
}

// offers are what the sites have for w, the best first.
func (r *run) offers(w *want, asks []*ask) []offer {
	var out []offer
	for _, a := range asks {
		for i := range a.cands {
			if !slices.Contains(a.langs, a.cands[i].Lang) {
				continue
			}
			if o, ours := r.judge(w, a.site, &a.cands[i], i); ours {
				out = append(out, o)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b offer) int { return w.before(&a, &b) })
	return out
}

// tried is what became of o for this video before.
func (r *run) tried(o *offer) (store.Try, bool) {
	t, was := r.tries[string(o.site.Entry.ID)+"\x00"+o.key]
	return t, was
}

// fetched reports whether o was fetched for this video and is still to be saved.
func (r *run) fetched(o *offer) bool {
	t, _ := r.tried(o)
	return t.Text != nil
}

// failedFor is how long a subtitle is not asked for again when nobody knows
// whether its site counted the last time.
const failedFor = 24 * time.Hour

// uncertainFor is the same for one that nobody could place: more episodes of a
// season were shown since, or their titles are known now.
const uncertainFor = 30 * 24 * time.Hour

// open reports whether o may be taken without a person: it was not tried, or a
// kill fell between its fetch and its save. After one in the middle of the fetch
// nobody knows whether the site counted it.
func (r *run) open(o *offer) bool {
	t, was := r.tried(o)
	if o.why != "" || !was || t.Text != nil {
		return o.why == ""
	}
	age := time.Since(t.At)
	return (t.Why == "" || t.Why == string(SiteFailed)) && age > failedFor || t.Why == string(NotCertain) && age > uncertainFor
}

// remember stores which sites had something for which want. A site that failed,
// also after a part of its answer, says nothing.
func (e *Engine) remember(ctx context.Context, r *run, wants []want, asks []*ask, found [][]offer) error {
	var list []store.Wait
	for _, a := range asks {
		if a.err != nil {
			e.log.Info("a site did not answer", "site", a.site.Entry.ID, "error", a.err)
			continue
		}
		for i := range wants {
			if slices.Contains(a.wants, wants[i].Speech) {
				list = append(list, r.answered(a, wants[i].Speech, found[i])...)
			}
		}
	}
	if len(list) == 0 {
		return nil
	}
	return e.store.SetWaits(ctx, list...)
}

// answered is what is noted of the answer of a, for each episode of the video.
func (r *run) answered(a *ask, s store.Speech, found []offer) []store.Wait {
	empty := a.empty[s] + 1
	if slices.ContainsFunc(found, func(o offer) bool { return o.site == a.site && r.open(&o) }) {
		empty = 0
	}
	out := make([]store.Wait, len(r.video.Of))
	for i, of := range r.video.Of {
		out[i] = store.Wait{Asked: time.Now().UTC(), Of: of, Speech: s, Site: string(a.site.Entry.ID), Empty: empty}
	}
	return out
}

// whyNothing says why there was no candidate at all for w.
func whyNothing(w *want, asks []*ask) Why {
	asked, failed, waits := false, false, false
	for _, a := range asks {
		waits = waits || slices.Contains(a.waits, w.Speech)
		if slices.Contains(a.wants, w.Speech) {
			asked, failed = true, failed || a.err != nil
		}
	}
	switch {
	case failed:
		return Failed
	case asked:
		return Nothing
	case waits:
		return Waiting
	}
	return NoSites
}
