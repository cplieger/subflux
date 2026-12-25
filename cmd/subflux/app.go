package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/api"
	"github.com/cplieger/go/process/job"
	"github.com/cplieger/go/process/problem"
	"github.com/cplieger/subflux/internal/align"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/sites"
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
	sites    *sites.Set
	searches SearchSettings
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
	sourceAway  = "source_unreachable"
	folderAway  = "folder_away"
	siteStopped = "site_refuses"
	settingBad  = "setting_unusable"
	sourceEmpty = "source_empty"
)

var problemKinds = []problem.ProblemKind{
	{Code: sourceAway, About: "A source does not answer, so new videos are not noticed. Check its address and key.", Grave: true, Where: "sources"},
	{Code: sourceEmpty, About: "A source lists no title any more, although it did. Nothing was forgotten. If that is right, read it again and confirm it.", Grave: true, Where: "sources.read"},
	{Code: folderAway, About: "A media folder is not there, or empty like a disk that is not mounted. Nothing is concluded from it, and what is to be saved waits.", Grave: true, Where: "folders"},
	{Code: siteStopped, About: "A site refuses the key. It is asked nothing more until the key changes or somebody lets it go on.", Where: "sites.restart"},
	{Code: settingBad, About: "A part of the settings cannot be used. What it is about is switched off.", Grave: true},
}

func newApp(st *store.Store, log *slog.Logger, proxy func(*http.Request) (*url.URL, error)) *app {
	a := &app{log: log, store: st, proxy: proxy, last: map[string]searched{}, saved: make(chan struct{}, 1), sites: &sites.Set{}, paces: sites.NewPaces(st, log)}
	a.media.Store(&[]string{})
	a.disk = disk.New(st, func() []string { return *a.media.Load() }, log)
	a.lib = library.New(st, a.disk, ffmpeg.Runner{}.Probe, log)
	a.engine = search.New(st, a.lib, a.disk, align.New(st, a.disk, log), log)
	return a
}

// apply brings everything to the settings as they are stored.
func (a *app) apply(ctx context.Context) error {
	a.applying.Lock()
	defer a.applying.Unlock()
	db := a.store.DB()
	folders, err1 := a.settings.folders.Read(ctx, db)
	sources, err2 := a.settings.sources.Read(ctx, db)
	languages, err3 := a.settings.languages.Read(ctx, db)
	searches, err4 := a.settings.search.Read(ctx, db)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return err
	}
	var bad []string // sections that cannot be used
	a.media.Store(&folders.Value.Media)
	policy, faults := policyOf(&languages.Value)
	if len(faults) > 0 {
		bad = append(bad, "languages")
	}
	var read []library.Source
	var names []string
	for i := range sources.Value.Sources {
		s, err := sources.Value.Sources[i].reader()
		if err != nil {
			a.log.Error("a source cannot be used", "source", sources.Value.Sources[i].ID, "error", err)
			bad = append(bad, "sources")
			continue
		}
		read, names = append(read, s), append(names, s.Name)
	}
	ignored := make([]string, len(languages.Value.Ignored))
	for i, f := range languages.Value.Ignored {
		ignored[i] = string(f)
	}
	a.lib.Set(read, library.Rules{Languages: policy, Ignored: ignored})
	set, unusable, err := a.openSites(ctx)
	if err != nil {
		return err
	}
	bad = append(bad, unusable...)
	v := &searches.Value
	a.engine.Set(search.Settings{
		Languages: policy, Sites: set, Least: nearness[v.Nearest], LookOnly: v.ByItself == Choose,
		Timing: timing.Config{Sync: v.Timing, AudioFallback: v.Sound},
		Clean:  timing.CleanOptions{StripHI: v.WithoutNotes, StripTags: true, CleanWhitespace: true, RemoveEmpty: true, NormalizeUTF8: true, NormalizeLineEndings: true},
	})
	a.mu.Lock()
	old := a.sites
	a.sites, a.sources, a.searches = set, names, *v
	a.mu.Unlock()
	a.problems.Keep(settingBad, bad...)
	for _, b := range bad {
		a.problems.Set(settingBad, b, nil)
	}
	a.problems.Keep(sourceAway, names...)
	a.problems.Keep(sourceEmpty, names...)
	a.watchSites()
	a.foldersAway()
	// What still runs with the old ones ends in a while.
	time.AfterFunc(10*time.Minute, func() { _ = old.Close(context.WithoutCancel(ctx)) })
	return nil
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
		if mark, err := a.store.SourceOf(ctx, name); err == nil && mark.Whole.IsZero() {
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

func (a *app) openSites(ctx context.Context) (set *sites.Set, unusable []string, err error) {
	var on []sites.Setting
	var entries []provider.Entry
	for i := range a.settings.sites {
		s := &a.settings.sites[i]
		one, rerr := s.read(ctx, a.store.DB())
		if rerr != nil {
			a.log.Error("a site cannot be used", "site", s.entry.ID, "error", rerr)
			unusable = append(unusable, "site_"+string(s.entry.ID))
			continue
		}
		on, entries = append(on, one), append(entries, s.entry)
	}
	set, err = sites.Open(ctx, entries, on, a.paces, &a.robots, a.proxy)
	return set, unusable, err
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
}

func (a *app) now() (searches SearchSettings, sources []string) {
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
)

func (a *app) jobs() []job.Kind {
	disks := func(string) string { return "disk" }
	return []job.Kind{
		{
			Name: readJob, Work: a.read, Cadence: job.Every(6 * time.Hour).Retry(10 * time.Minute), Lane: disks,
			Targets: func() []string { _, names := a.now(); return names },
		},
		{Name: lookJob, Work: a.look, Lane: disks, Cadence: job.Daily(4, 0, time.Local), Keep: 5},
		{Name: searchJob, Work: a.search, Keep: 200},
		{Name: fillJob, Work: a.fill, Cadence: job.Every(time.Hour), Keep: 5},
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
	a.log.Info("a source was read", "source", name, "changed", got.Written, "gone", got.Gone, "refused_paths", got.Refused)
	return a.lookAt(ctx, r, got.Folders)
}

func (a *app) sourceFailed(ctx context.Context, name string, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, store.ErrEmptied):
		a.problems.Set(sourceEmpty, name, nil)
		return job.Fail(codeEmptied, err)
	case errors.Is(err, library.ErrRestarted):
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

// foldersAway says which media folders are not there.
func (a *app) foldersAway() {
	gone := a.disk.Away()
	for _, f := range gone {
		a.problems.Set(folderAway, f, nil)
	}
	a.problems.Keep(folderAway, gone...)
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

// search looks for what is missing of one title.
func (a *app) search(ctx context.Context, r *job.Run) error {
	id := store.ID(r.Job().Target)
	who, _ := r.Input().(string)
	titles, err := a.store.TitlesByID(ctx, id)
	if err != nil {
		return err
	}
	if len(titles) == 0 {
		return job.Fail(codeNoTitle, errors.New("no source has this title now"))
	}
	done, total := 0, 0
	for i := range titles {
		total += len(titles[i].Files)
	}
	var failed error
	for i := range titles {
		for _, f := range titles[i].Files {
			if _, err := a.searchOne(ctx, &titles[i], f.Path, who); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				failed = err
			}
			done++
			r.Progress(done, total)
		}
	}
	switch {
	case failed == nil:
		return nil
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
		a.last[path] = searched{time.Now(), out}
		a.mu.Unlock()
	}
	a.titles.Changed(string(t.ID))
	a.watchSites()
	a.siteKind.Changed()
	return out, err
}

// gap is a video that misses something.
type gap struct {
	title store.Title
	path  string
}

// fill searches by itself for videos that were there before, so many in a day.
func (a *app) fill(ctx context.Context, r *job.Run) error {
	s, _ := a.now()
	if s.ByItself == DoNothing {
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

// gaps are the videos to search for that nobody searched for in the last day, the
// newest films first, and how many were searched for in it.
func (a *app) gaps(ctx context.Context) (out []gap, today int, err error) {
	a.mu.Lock()
	last := maps.Clone(a.last)
	a.mu.Unlock()
	day := time.Now().Add(-24 * time.Hour)
	for _, l := range last {
		if l.at.After(day) && asked(l.outcomes) {
			today++
		}
	}
	err = a.each(ctx, func(t *store.Title, v *library.Video) {
		missing := slices.ContainsFunc(v.Wants, func(w library.Want) bool { return w.Have == library.Missing && !w.Locked })
		if missing && v.State == library.Ready && t.ID != "" && !t.LeftOut && last[v.Path].at.Before(day) {
			out = append(out, gap{*t, v.Path})
		}
	})
	slices.SortStableFunc(out, func(a, b gap) int { return cmp.Compare(b.title.Year, a.title.Year) })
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
	a.foldersAway()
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
	if s, _ := a.now(); s.ByItself == DoNothing {
		return
	}
	in := map[string]bool{}
	for _, f := range got.Folders {
		in[f] = true
	}
	ids := map[store.ID]bool{}
	if err := a.each(ctx, func(t *store.Title, v *library.Video) {
		if in[folderOf(v.Path)] && t.ID != "" && !t.LeftOut {
			ids[t.ID] = true
		}
	}); err != nil {
		return
	}
	for id := range ids {
		a.start(ctx, searchJob, string(id))
	}
}
