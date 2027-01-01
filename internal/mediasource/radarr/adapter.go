package radarr

import (
	"context"
	"io"
	"time"

	arrradarr "github.com/cplieger/arrapi/v4/radarr"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
)

// capabilities are Movie roots with Changes, Rescan and Posters, listed in
// one read, and Tags and Folders.
var capabilities = mediasource.Capabilities{
	Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {
		Changes: true, Rescan: true, Posters: true, Listing: mediasource.ListConsistent,
	}},
	Tags: true, Folders: true,
}

// Probe is arrapi's Info: a fresh detection, which fails for another
// application or an unreadable API. Radarr reports no stable instance id,
// so Instance is "".
func (a *Adapter) Probe(ctx context.Context) (mediasource.Probe, error) {
	info, err := a.c.Info(ctx)
	if err != nil {
		return mediasource.Probe{}, arr.Classify(err)
	}
	a.version.Note(a.log, info.Version, info.API)
	return mediasource.Probe{Version: info.Version, Capabilities: capabilities}, nil
}

// Items reads the movie list once and yields one root per movie. One read
// covers every movie, so the adapter itself never calls unread; the Set
// does, for a movie breaking a per-root rule. A completed walk logs how many
// movies have no id subflux knows when that count changes.
func (a *Adapter) Items(ctx context.Context, _ []media.Kind, yield func(mediasource.Root, []mediasource.Item) error, _ mediasource.Unread) error {
	movies, err := a.c.Movies(ctx)
	if err != nil {
		return arr.Classify(err)
	}
	var noID int64
	for i := range movies {
		r, it := a.movie(&movies[i])
		if r.Scheme == media.None {
			noID++
		}
		if err := yield(r, []mediasource.Item{it}); err != nil {
			return err
		}
	}
	switch prev := a.noID.Swap(noID); {
	case prev == noID:
	case noID > 0:
		a.log.Warn("source.movies.unidentified", "detail", "movies with no TMDB or IMDb id are left unidentified", "count", noID)
	default:
		a.log.Info("source.movies.unidentified", "detail", "movies with no TMDB or IMDb id are left unidentified", "count", noID)
	}
	return nil
}

// Root reads one movie fresh; a movie the server answers absent is false.
func (a *Adapter) Root(ctx context.Context, ref mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
	id, err := arr.ID(ref, media.Movie)
	if err != nil {
		return mediasource.Root{}, nil, false, err
	}
	m, found, err := a.c.MovieByID(ctx, id)
	switch {
	case err != nil:
		return mediasource.Root{}, nil, false, arr.Classify(err)
	case !found:
		return mediasource.Root{}, nil, false, nil
	}
	r, it := a.movie(&m)
	return r, []mediasource.Item{it}, true, nil
}

// Changes answers the movies whose files changed since c (arr.Changes).
func (a *Adapter) Changes(ctx context.Context, c mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error) {
	return arr.Changes(ctx, a.history, c, a.log)
}

// changeKinds are the history events that change a movie's files.
var changeKinds = []arrradarr.EventType{
	arrradarr.EventDownloadImported, arrradarr.EventFolderImported,
	arrradarr.EventFileRenamed, arrradarr.EventFileDeleted,
}

func (a *Adapter) history(ctx context.Context, since time.Time) ([]arr.Record, error) {
	recs, err := a.c.HistorySince(ctx, since, changeKinds...)
	if err != nil {
		return nil, err
	}
	out := make([]arr.Record, 0, len(recs))
	for i := range recs {
		r := &recs[i]
		if r.MovieID <= 0 {
			continue
		}
		out = append(out, arr.Record{Date: r.Date, ID: r.ID, Root: mediasource.NativeRef{ID: arr.Native(r.MovieID), Kind: media.Movie}})
	}
	return out, nil
}

// Tags are Radarr's tags by id.
func (a *Adapter) Tags(ctx context.Context) (map[mediasource.TagRef]string, error) {
	tags, err := a.c.Tags(ctx)
	if err != nil {
		return nil, arr.Classify(err)
	}
	return arr.Tags(tags), nil
}

// Folders are Radarr's root folders (arr.RootFolders).
func (a *Adapter) Folders(ctx context.Context) ([]string, error) {
	folders, err := a.c.RootFolders(ctx)
	if err != nil {
		return nil, arr.Classify(err)
	}
	return arr.RootFolders(folders), nil
}

// Rescan queues RescanMovie, which arrapi sends at most once.
func (a *Adapter) Rescan(ctx context.Context, ref mediasource.NativeRef) error {
	id, err := arr.ID(ref, media.Movie)
	if err != nil {
		return err
	}
	if err := a.c.RescanMovie(ctx, id); err != nil {
		return arr.Classify(err)
	}
	return nil
}

// Watch is never called: Radarr pushes no changes, so the probe declares no
// Events.
func (*Adapter) Watch(context.Context, func(), func(mediasource.Hint)) error {
	return &mediasource.SourceError{Cause: mediasource.Unsupported}
}

// Poster reads arr.PosterFile through arrapi's MediaCover, up to
// arr.MaxPosterBytes.
func (a *Adapter) Poster(ctx context.Context, ref mediasource.NativeRef, wide bool) (body io.ReadCloser, contentType string, found bool, err error) {
	id, err := arr.ID(ref, media.Movie)
	if err != nil {
		return nil, "", false, err
	}
	return arr.Poster(a.c.MediaCover(ctx, id, arr.PosterFile(wide), arr.MaxPosterBytes))
}

// movie maps a movie to its root and its one item. Radarr identifies a movie by
// its TMDB id; one it has none for is keyed by its IMDb id until it gets one.
func (a *Adapter) movie(m *arrradarr.Movie) (mediasource.Root, mediasource.Item) {
	native := arr.Native(m.ID)
	ids := media.ExternalIDs{TMDB: arr.External(m.IDs.TMDB), IMDb: arr.IMDb(m.IDs.IMDb)}
	r := mediasource.Root{
		Native:    mediasource.NativeRef{ID: native, Kind: media.Movie},
		Title:     m.Title,
		AltTitles: arr.AltTitles(m.Title, m.AlternateTitles),
		Link:      m.WebURL(a.link),
		External:  ids,
		Year:      max(m.Year, 0),

		FirstShown: arr.FirstDay(m.InCinemas, m.DigitalRelease, m.PhysicalRelease),
	}
	switch {
	case ids.TMDB != 0:
		r.Scheme = media.TMDB
	case ids.IMDb != 0:
		r.Scheme = media.IMDb
	default:
		r.Unidentified = mediasource.ReasonNoID
	}
	it := mediasource.Item{Native: native, Title: m.Title, External: ids, OriginalLang: arr.OriginalLang(m.OriginalLanguage)}
	for _, t := range m.Tags {
		it.Tags = append(it.Tags, mediasource.TagRef(arr.Native(t)))
	}
	if m.File != nil {
		it.VideoPath, it.ReleaseName = m.File.Path, m.File.SceneName
		if m.File.ID > 0 {
			it.Variant = arr.Native(m.File.ID)
		}
		it.AudioLangs = arr.AudioLangs(m.File.MediaInfo)
	}
	return r, it
}
