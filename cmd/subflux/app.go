package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/go/api"
	"github.com/cplieger/go/process/job"
	"github.com/cplieger/go/process/problem"
	"github.com/cplieger/subflux/internal/align"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/orders"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/sites"
	"github.com/cplieger/subflux/internal/skyhook"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg"
	"github.com/cplieger/subflux/internal/timing"
)

// app is the parts of the app and what holds them together.
type app struct {
	log      *slog.Logger
	store    *store.Store
	disk     *disk.Disk
	lib      *library.Library
	engine   *search.Engine
	orders   *orders.Book
	settings *sections
	runner   *job.Runner
	problems *problem.List
	titles   *api.Kind
	siteKind *api.Kind
	proxy    func(*http.Request) (*url.URL, error)
	media    atomic.Pointer[[]string]
	last     map[string]searched // by path of the video
	saved    chan struct{}       // somebody saved a setting
	sources  []string
	servers  map[string]*audience
	informs  []string                     // the names of servers
	paths    map[string][]library.Mapping // of each source; only apply uses it
	stopped  []string                     // the sites that refuse their key
	away     []string                     // the media folders that are not there
	sites    *sites.Set
	searches searchSettings
	paces    *sites.Paces
	robots   provider.Robots
	mu       sync.Mutex
	applying sync.Mutex
}

// searched is what the last search for a video came to, since the start.
type searched struct {
	at       time.Time
	outcomes []search.Outcome
}

// The problems the app can have.
const (
	sourceAway   = "source_unreachable"
	folderAway   = "folder_away"
	siteStopped  = "site_refuses"
	settingBad   = "setting_unusable"
	sourceEmpty  = "source_empty"
	misplaced    = "folder_unknown"
	serverAway   = "server_unreachable"
	serverFolder = "server_folder_unknown"
	copyFailed   = "copy_failed"
)

var problemKinds = []problem.ProblemKind{
	{Code: sourceAway, About: "A source does not answer, so new videos are not noticed. Check its address and key.", Grave: true, Where: "sources"},
	{Code: sourceEmpty, About: "A source lists no title any more, although it did. Nothing was forgotten. If that is right, read it again and confirm it.", Grave: true, Where: "read.start"},
	{Code: folderAway, About: "A media folder is not there, or empty like a disk that is not mounted. Nothing is concluded from it, and what is to be saved waits.", Grave: true, Where: "folders"},
	{Code: misplaced, About: "A source names folders that are in none of your media folders, or that hold none of its videos, so nothing is known of those titles. sources.list says which. Give the source the name they have here, or add them to folders.", Grave: true, Where: "sources"},
	{Code: siteStopped, About: "A site refuses the key. It is asked nothing more until the key changes or somebody lets it go on.", Where: "sites.restart"},
	{Code: serverAway, About: "A Plex or a Jellyfin does not answer or refuses the key, so it does not show new subtitles. It is told as soon as it answers.", Where: "servers"},
	{Code: serverFolder, About: "A Plex or a Jellyfin has no library with the folder of a new subtitle, so it does not show it. Give the server the name the folder has there.", Where: "servers"},
	{Code: copyFailed, About: "The nightly copy of the data could not be made. Look for space and rights in the folder copies of the data folder.", Where: "copy.start"},
	{Code: settingBad, About: "A part of the settings cannot be used. What it is about is switched off.", Grave: true},
}

// lists is who says how the episodes of a series are numbered. A build for trying
// the app has another.
var lists = func(proxy func(*http.Request) (*url.URL, error), log *slog.Logger) orders.Shows {
	return skyhook.New(&http.Client{Timeout: time.Minute}, proxy, log)
}

func newApp(st *store.Store, log *slog.Logger, proxy func(*http.Request) (*url.URL, error)) *app {
	a := &app{log: log, store: st, proxy: proxy, last: map[string]searched{}, sites: &sites.Set{}, paces: sites.NewPaces(st, log)}
	a.media.Store(&[]string{})
	a.disk = disk.New(st, func() []string { return *a.media.Load() }, log)
	a.lib = library.New(st, a.disk, ffmpeg.Runner{}.Probe, log)
	a.orders = orders.New(lists(proxy, log), st)
	a.engine = search.New(st, a.lib, a.disk, align.New(st, a.disk, log), a.orders, log)
	return a
}

// plan is what the settings come to, all of one moment.
type plan struct {
	sites    *sites.Set
	sources  []library.Source
	names    []string // of the sources
	servers  map[string]*audience
	informs  []string // the names of the servers
	media    []string
	bad      []string // sections that cannot be used
	policy   language.Policy
	ignored  []string
	searches searchSettings
}

// plan reads all settings in one moment.
func (a *app) plan(ctx context.Context) (*plan, error) {
	p := &plan{}
	var on []sites.Setting
	var entries []provider.Entry
	err := a.store.DB().View(ctx, func(r *bolttable.ReadTx) error {
		folders, err1 := a.settings.folders.In(r)
		sources, err2 := a.settings.sources.In(r)
		languages, err3 := a.settings.languages.In(r)
		searches, err4 := a.settings.search.In(r)
		servers, err5 := a.settings.servers.In(r)
		if err := errors.Join(err1, err2, err3, err4, err5); err != nil {
			return err
		}
		p.readServers(a.log, &servers.Value)
		p.media, p.searches = folders.Value.Media, searches.Value
		p.readLanguages(&languages.Value)
		for i := range sources.Value.Sources {
			s, err := sources.Value.Sources[i].reader(a.orders)
			if err != nil {
				a.log.Error("a source cannot be used", "source", sources.Value.Sources[i].ID, "error", err)
				p.bad = append(p.bad, "sources")
				continue
			}
			p.sources, p.names = append(p.sources, s), append(p.names, s.Name)
		}
		for i := range a.settings.sites {
			s := &a.settings.sites[i]
			one, err := s.read(r)
			if err != nil {
				a.log.Error("a site cannot be used", "site", s.entry.ID, "error", err)
				p.bad = append(p.bad, "site_"+string(s.entry.ID))
				continue
			}
			on, entries = append(on, one), append(entries, s.entry)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	p.sites, err = sites.Open(ctx, entries, on, a.paces, &a.robots, a.proxy)
	return p, err
}

func (p *plan) readServers(log *slog.Logger, all *serverSettings) {
	p.servers = map[string]*audience{}
	for i := range all.Servers {
		s := &all.Servers[i]
		c, err := s.server()
		if err != nil { // what it has to be told waits until this is repaired
			log.Error("a media server cannot be used", "server", s.ID, "error", err)
			p.bad = append(p.bad, "servers")
		}
		p.servers[s.ID], p.informs = &audience{server: c, paths: s.Paths, fresh: time.Now()}, append(p.informs, s.ID)
	}
}

func (p *plan) readLanguages(l *languageSettings) {
	policy, faults := policyOf(l)
	if len(faults) > 0 {
		p.bad = append(p.bad, "languages")
	}
	p.policy = policy
	for _, f := range l.Ignored {
		p.ignored = append(p.ignored, string(f))
	}
}

// apply brings everything to the settings as they are stored. Nothing changes
// before all of them were read.
func (a *app) apply(ctx context.Context) error {
	a.applying.Lock()
	defer a.applying.Unlock()
	p, err := a.plan(ctx)
	if err != nil {
		return err
	}
	if err := a.store.KeepSources(ctx, p.names...); err != nil {
		return err
	}
	if err := a.remap(ctx, p.sources); errors.Is(err, store.ErrBusy) {
		// A change of a file has not ended yet; its record moves when it has.
		time.AfterFunc(time.Minute, a.again)
	} else if err != nil {
		return err
	}
	a.media.Store(&p.media)
	a.lib.Set(p.sources, library.Rules{Languages: p.policy, Ignored: p.ignored})
	v := &p.searches
	a.engine.Set(search.Settings{
		Languages: p.policy, Sites: p.sites, Least: fits[v.Nearest], LookOnly: v.ByItself == choose, Inform: p.informs,
		Timing: timing.Config{Sync: v.Timing, AudioFallback: v.Sound},
		Clean:  timing.CleanOptions{StripHI: v.WithoutNotes, StripTags: true, CleanWhitespace: true, RemoveEmpty: true, NormalizeUTF8: true, NormalizeLineEndings: true},
	})
	a.mu.Lock()
	old := a.sites
	a.sites, a.sources, a.searches = p.sites, p.names, *v
	a.servers, a.informs = p.servers, p.informs
	a.mu.Unlock()
	hourly := job.Cadence{}
	if v.ByItself != doNothing {
		hourly = job.Every(time.Hour)
	}
	if err := a.runner.SetCadence(fillJob, hourly); err != nil {
		return err
	}
	a.problems.Keep(settingBad, p.bad...)
	for _, b := range p.bad {
		a.problems.Set(settingBad, b, nil)
	}
	a.problems.Keep(sourceAway, p.names...)
	a.problems.Keep(sourceEmpty, p.names...)
	a.problems.Keep(misplaced, p.names...)
	a.problems.Keep(serverAway, p.informs...)
	a.problems.Keep(serverFolder) // said again if it is still so
	a.watchSites()
	a.foldersAway()
	// What still runs with the old ones ends in a while.
	time.AfterFunc(10*time.Minute, func() { _ = old.Close(context.WithoutCancel(ctx)) })
	return nil
}

// remap takes our records along when somebody gives a source's folder another name
// here, as with another mount of the container.
func (a *app) remap(ctx context.Context, sources []library.Source) error {
	for i := range sources {
		s := &sources[i]
		for _, was := range a.paths[s.Name] {
			at := slices.IndexFunc(s.Paths, func(m library.Mapping) bool { return m.From == was.From })
			if at < 0 || s.Paths[at].To == was.To {
				continue
			}
			if err := a.store.Remap(ctx, s.Name, was.To, s.Paths[at].To); err != nil {
				return err
			}
		}
	}
	a.paths = map[string][]library.Mapping{}
	for i := range sources {
		a.paths[sources[i].Name] = sources[i].Paths
	}
	return nil
}

// again asks for the settings to be put to work. One request that waits is enough.
func (a *app) again() {
	select {
	case a.saved <- struct{}{}:
	default:
	}
}

// follow puts settings to work after they were saved, until ctx ends. A save says
// only that there was one: the work needs the store, which is still busy with it.
func (a *app) follow(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.saved:
			a.changed(ctx)
		}
	}
}

// changed is apply after somebody saved a setting. A new source is read, and a
// new folder looked at, right away.
func (a *app) changed(ctx context.Context) {
	if err := a.apply(ctx); err != nil {
		a.log.Error("the settings could not be put to work", "error", err)
		return
	}
	a.titles.Changed()
	a.siteKind.Changed()
	a.catchUp(ctx)
}

// catchUp reads the sources nobody read yet, also after an update or a restored
// copy that left out what can be read again, and looks at every folder.
func (a *app) catchUp(ctx context.Context) {
	_, names := a.now()
	for _, name := range names {
		if mark, err := a.store.SourceOf(ctx, name); err == nil && (mark.Whole.IsZero() || mark.Print != a.lib.Print(name)) {
			a.start(ctx, readJob, name)
		}
	}
	a.start(ctx, lookJob, "")
}

// byApp stands in a job that the app started for a reason of its own. A start by
// job.ByTime would only count when the timetable says so.
const byApp = "app"

// start starts a job for nobody in particular. One that runs already is as good.
func (a *app) start(ctx context.Context, kind, target string) {
	if _, _, err := a.runner.Start(ctx, kind, target, byApp, nil); err != nil && !errors.Is(err, job.ErrRunning) {
		a.log.Warn("a job did not start", "kind", kind, "error", err)
	}
}

// watchSites says which sites refuse their key.
func (a *app) watchSites() {
	a.mu.Lock()
	set := a.sites
	a.mu.Unlock()
	var stopped []string
	for i := range set.List {
		if s := &set.List[i]; s.State().Stopped {
			stopped = append(stopped, string(s.Entry.ID))
			a.problems.Set(siteStopped, string(s.Entry.ID), nil)
		}
	}
	a.problems.Keep(siteStopped, stopped...)
	a.mu.Lock()
	same := slices.Equal(stopped, a.stopped)
	a.stopped = stopped
	a.mu.Unlock()
	if !same {
		a.siteKind.Changed()
	}
}

func (a *app) now() (searches searchSettings, sources []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.searches, slices.Clone(a.sources)
}

// The kinds of things that change.
const (
	titlesKind = "titles"
	sitesKind  = "sites"
)

// The kinds of jobs.
const (
	readJob   = "read"
	lookJob   = "look"
	searchJob = "search"
	fillJob   = "fill"
	copyJob   = "copy"
)

// The codes a job of the app can end with.
const (
	codeEmptied   = "source_empty"
	codeAway      = "folder_away"
	codeSource    = "source_unreachable"
	codeNotReady  = "not_ready"
	codeSomeAway  = "some_folders_away"
	codeNoTitle   = "no_such_title"
	codeSomeTrack = "some_videos_unread"
	codeSites     = "sites_failed"
)

func (a *app) jobs() []job.Kind {
	const day = 24 * time.Hour // the first look into every video of a large library takes hours
	disks := func(string) string { return "disk" }
	return []job.Kind{
		{
			Name: readJob, Work: a.read, Cadence: job.Every(6 * time.Hour).Retry(10 * time.Minute), Lane: disks, Limit: day,
			Targets: func() []string { _, names := a.now(); return names },
		},
		{Name: lookJob, Work: a.look, Lane: disks, Limit: day, Cadence: job.Daily(4, 0, time.Local), Keep: 5},
		{Name: searchJob, Work: a.search, Limit: 3 * time.Hour, Keep: 200},
		{Name: fillJob, Work: a.fill, Limit: day, Keep: 5},
	}
}

// read reads a whole source, then looks where something changed.
func (a *app) read(ctx context.Context, r *job.Run) error {
	name := r.Job().Target
	emptied, _ := r.Input().(bool)
	r.Phase("titles")
	got, err := a.lib.ReadAll(ctx, name, emptied)
	if err != nil {
		return a.sourceFailed(ctx, name, err)
	}
	a.problems.Clear(sourceAway, name)
	a.problems.Clear(sourceEmpty, name)
	a.titles.Changed()
	a.log.Info("a source was read", "source", name, "changed", got.Written, "gone", got.Gone, "moved", got.Moved, "refused_paths", got.Refused)
	return a.lookAt(ctx, r, got.Folders)
}

func (a *app) sourceFailed(ctx context.Context, name string, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, store.ErrEmptied):
		a.problems.Set(sourceEmpty, name, nil)
		return job.Fail(codeEmptied, err)
	case errors.Is(err, library.ErrRestarted), errors.Is(err, library.ErrNoSource):
		return job.Fail(codeSource, err)
	}
	a.problems.Set(sourceAway, name, nil)
	return job.Fail(codeSource, err)
}

// look looks at every folder, after each start and when somebody asks.
func (a *app) look(ctx context.Context, r *job.Run) error {
	folders, err := a.lib.Folders(ctx)
	if err != nil {
		return err
	}
	return a.lookAt(ctx, r, folders)
}

// lookAt looks at folders and into the videos in them that nobody looked into.
func (a *app) lookAt(ctx context.Context, r *job.Run, folders []string) error {
	r.Phase("folders")
	away := 0
	for i, f := range folders {
		n, err := a.lib.Look(ctx, f)
		if err != nil {
			return err
		}
		away += n
		r.Progress(i+1, len(folders))
	}
	a.foldersAway()
	if err := a.foldersUnknown(ctx); err != nil {
		return err
	}
	a.titles.Changed()
	r.Phase("videos")
	videos, err := a.unread(ctx, folders)
	if err != nil {
		return err
	}
	failed := 0
	for i, v := range videos {
		if err := a.lib.ReadTracks(ctx, v); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed++
			a.log.Warn("a video could not be looked into", "error", err)
		}
		r.Progress(i+1, len(videos))
	}
	a.titles.Changed()
	switch {
	case away > 0:
		return job.Miss(codeSomeAway, errors.New("not all folders are there"))
	case failed > 0:
		return job.Miss(codeSomeTrack, errors.New("not all videos could be read"))
	}
	return nil
}

// foldersUnknown says which sources name folders that are not ours.
func (a *app) foldersUnknown(ctx context.Context) error {
	_, names := a.now()
	for _, name := range names {
		folders, err := a.lib.Misplaced(ctx, name)
		if err != nil {
			return err
		}
		if len(folders) == 0 {
			a.problems.Clear(misplaced, name)
			continue
		}
		a.problems.Set(misplaced, name, nil)
	}
	return nil
}

// foldersAway says which media folders are not there, and reports whether one is
// back.
func (a *app) foldersAway() (back bool) {
	gone := a.disk.Away()
	for i, f := range gone {
		gone[i] = filepath.Base(f) // short, since it stands in the log and on the numbers page
		a.problems.Set(folderAway, gone[i], nil)
	}
	a.problems.Keep(folderAway, gone...)
	a.mu.Lock()
	defer a.mu.Unlock()
	back = slices.ContainsFunc(a.away, func(f string) bool { return !slices.Contains(gone, f) })
	a.away = gone
	return back
}

// unread are the videos in folders nobody has looked into yet.
func (a *app) unread(ctx context.Context, folders []string) ([]string, error) {
	var out []string
	in := map[string]bool{}
	for _, f := range folders {
		in[f] = true
	}
	err := a.each(ctx, func(_ *store.Title, v *library.Video) {
		if v.State == library.NotRead && in[folderOf(v.Path)] {
			out = append(out, v.Path)
		}
	})
	return out, err
}

func folderOf(path string) string { return path[:max(strings.LastIndexByte(path, '/'), 0)] }

// each judges every video of every title.
func (a *app) each(ctx context.Context, do func(*store.Title, *library.Video)) error {
	return a.eachTitle(ctx, func(t *store.Title, videos []library.Video) {
		for i := range videos {
			do(t, &videos[i])
		}
	})
}

func (a *app) eachTitle(ctx context.Context, do func(*store.Title, []library.Video)) error {
	titles, err := a.store.Titles(ctx, "")
	if err != nil {
		return err
	}
	locks, err := a.lib.Locks(ctx)
	if err != nil {
		return err
	}
	for i := range titles {
		if err := ctx.Err(); err != nil {
			return err
		}
		videos, err := a.lib.Videos(ctx, &titles[i], locks)
		if err != nil {
			return err
		}
		do(&titles[i], videos)
	}
	return nil
}

// ofSeason begins the part of a target that is one season.
const ofSeason = "season-"

// inPart reports whether the video at path is in a part of t: "" is all of it,
// "season-1" one season, and anything else the video of that name.
func inPart(t *store.Title, path, part string) bool {
	number, one := strings.CutPrefix(part, ofSeason)
	if !one {
		return part == "" || nameOf(path) == part
	}
	season, err := strconv.Atoi(number)
	return err == nil && slices.ContainsFunc(t.At(path), func(o store.Of) bool { return o.Season == season })
}

// videosOf are the videos a search is for: those of a title, or of the part of it
// that stands after a stroke.
func (a *app) videosOf(ctx context.Context, target string) ([]gap, error) {
	id, part, _ := strings.Cut(target, "/")
	titles, err := a.store.TitlesByID(ctx, store.ID(id))
	if err != nil {
		return nil, err
	}
	if len(titles) == 0 {
		return nil, job.Fail(codeNoTitle, errors.New("no source has this title now"))
	}
	var out []gap
	for i := range titles {
		for _, f := range titles[i].Files {
			if inPart(&titles[i], f.Path, part) {
				out = append(out, gap{title: titles[i], path: f.Path})
			}
		}
	}
	return out, nil
}

// search looks for what is missing of one title, or of a part of it.
func (a *app) search(ctx context.Context, r *job.Run) error {
	who, _ := r.Input().(string)
	if s, _ := a.now(); who == "" && s.ByItself == doNothing {
		return nil // it was switched off meanwhile
	}
	all, err := a.videosOf(ctx, r.Job().Target)
	if err != nil {
		return err
	}
	var failed error
	silent := false // a site did not answer
	for i := range all {
		out, err := a.searchOne(ctx, &all[i].title, all[i].path, who)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			failed = err
		}
		silent = silent || slices.ContainsFunc(out, func(o search.Outcome) bool { return o.Why == search.Failed || o.Why == search.SiteFailed })
		r.Progress(i+1, len(all))
	}
	return ended(failed, silent)
}

// ended is how a search ends that met failed, if anything.
func ended(failed error, silent bool) error {
	switch {
	case failed == nil && silent:
		return job.Miss(codeSites, errors.New("not every site answered"))
	case errors.Is(failed, disk.ErrAway):
		return job.Fail(codeAway, failed)
	case errors.Is(failed, search.ErrNotReady), errors.Is(failed, disk.ErrVideoGone):
		return job.Fail(codeNotReady, failed)
	}
	return failed
}

// searchOne searches for one video and remembers what came of it.
func (a *app) searchOne(ctx context.Context, t *store.Title, path, who string) ([]search.Outcome, error) {
	out, err := a.engine.Search(ctx, t, path, who)
	if err == nil {
		a.mu.Lock()
		a.last[path] = searched{time.Now().UTC(), out}
		a.mu.Unlock()
	}
	a.titles.Changed(string(t.ID))
	a.watchSites()
	return out, err
}

// gap is a video that misses something.
type gap struct {
	asked time.Time // when a site was last asked about it
	last  time.Time // when it was searched for itself, since the start: two cuts of a film share asked
	shown string    // when it was first shown: a year, or a day
	path  string
	title store.Title
}

// shownOf is when the video at path was first shown, as far as its source says.
func shownOf(t *store.Title, path string) string {
	out := strconv.Itoa(t.Year)
	for i := range t.Episodes {
		if e := &t.Episodes[i]; e.File != "" && t.Files[e.File].Path == path {
			out = max(out, e.Aired)
		}
	}
	return out
}

// compare puts first what waits longest, and of that the newest, so that
// everything has its turn.
func (g gap) compare(o gap) int { //nolint:gocritic // as SortStableFunc has it
	return cmp.Or(g.asked.Compare(o.asked), g.last.Compare(o.last), strings.Compare(o.shown, g.shown))
}

// fill searches by itself for videos that were there before, so many in a day.
func (a *app) fill(ctx context.Context, r *job.Run) error {
	s, _ := a.now()
	if s.ByItself == doNothing {
		return nil
	}
	gaps, today, err := a.gaps(ctx)
	if err != nil {
		return err
	}
	for i := 0; i < len(gaps) && today < s.PerDay; i++ {
		out, err := a.searchOne(ctx, &gaps[i].title, gaps[i].path, "")
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			a.log.Warn("a video could not be searched for", "error", err)
		case asked(out):
			today++
		}
		r.Progress(i+1, len(gaps))
	}
	return nil
}

// gaps are the videos to search for that no site was asked about in the last day,
// those first that wait longest and of them the newest, and for how many some
// site was: also those a person
// searched for, and before the app was started anew.
func (a *app) gaps(ctx context.Context) (out []gap, today int, err error) {
	waits, err := a.store.Waits(ctx)
	if err != nil {
		return nil, 0, err
	}
	day := time.Now().Add(-24 * time.Hour)
	asked := map[store.Place]time.Time{}
	for i := range waits {
		if w := &waits[i]; w.Asked.After(asked[w.Place]) {
			asked[w.Place] = w.Asked
		}
	}
	a.mu.Lock()
	last := maps.Clone(a.last)
	a.mu.Unlock()
	err = a.each(ctx, func(t *store.Title, v *library.Video) {
		var at time.Time
		for _, o := range v.Of {
			if asked[o.Place].After(at) {
				at = asked[o.Place]
			}
		}
		if at.After(day) {
			today++
			return
		}
		missing := slices.ContainsFunc(v.Wants, func(w library.Want) bool { return w.Have == library.Missing && !w.Locked })
		if missing && v.State == library.Ready && t.ID != "" && !t.LeftOut && last[v.Path].at.Before(day) {
			out = append(out, gap{title: *t, path: v.Path, asked: at, last: last[v.Path].at, shown: shownOf(t, v.Path)})
		}
	})
	slices.SortStableFunc(out, gap.compare)
	return out, today, err
}

// asked reports whether a site was asked for any of out.
func asked(out []search.Outcome) bool {
	return slices.ContainsFunc(out, func(o search.Outcome) bool { return o.Why != search.Waiting && o.Why != search.NoSites })
}

const (
	// watchEvery is how often each source is asked what changed.
	watchEvery = 30 * time.Second
	// settleEvery is how often what waits for the disk is tried again.
	settleEvery = time.Minute
)

// watch asks the sources what changed and finishes what waits, until ctx ends.
func (a *app) watch(ctx context.Context) {
	a.settle(ctx)
	a.catchUp(ctx)
	changes, waiting := time.NewTicker(watchEvery), time.NewTicker(settleEvery)
	defer changes.Stop()
	defer waiting.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-changes.C:
			_, names := a.now()
			for _, name := range names {
				a.changes(ctx, name)
			}
			a.watchSites()
		case <-waiting.C:
			a.settle(ctx)
		}
	}
}

func (a *app) settle(ctx context.Context) {
	if _, err := a.disk.Settle(ctx); err != nil && ctx.Err() == nil {
		a.log.Error("what waits for the disk could not be read", "error", err)
	}
	if a.foldersAway() {
		a.start(ctx, lookJob, "")
	}
}

// changes reads what changed in one source, looks there, and searches for what
// is new if the app may.
func (a *app) changes(ctx context.Context, name string) {
	if mark, err := a.store.SourceOf(ctx, name); err != nil || mark.UpTo.IsZero() {
		return // it is read whole first, by its job
	}
	got, err := a.lib.ReadChanges(ctx, name)
	if err != nil {
		if ctx.Err() == nil {
			_ = a.sourceFailed(ctx, name, err)
		}
		return
	}
	a.problems.Clear(sourceAway, name)
	if len(got.Folders) == 0 {
		return
	}
	if err := a.lookAt(ctx, &job.Run{}, got.Folders); err != nil && ctx.Err() == nil {
		a.log.Warn("not everything new could be looked at", "error", err)
	}
	if s, _ := a.now(); s.ByItself == doNothing {
		return
	}
	in := map[string]bool{}
	for _, v := range got.Videos {
		in[v] = true
	}
	wanted := map[string]bool{}
	if err := a.each(ctx, func(t *store.Title, v *library.Video) {
		if in[v.Path] && t.ID != "" && !t.LeftOut {
			wanted[string(t.ID)+"/"+nameOf(v.Path)] = true
		}
	}); err != nil {
		return
	}
	for target := range wanted {
		a.start(ctx, searchJob, target)
	}
}
