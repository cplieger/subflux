package library

import (
	"context"
	"strconv"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/subflux/internal/store"
	"golang.org/x/sync/errgroup"
)

// atOnce is how many series are read at the same time: each is a question of its
// own, and a large library has more than a thousand.
const atOnce = 4

type sonarrReader struct {
	*sonarr.Client
	leaveOut []string
}

// Sonarr reads the series of c. One with a tag of leaveOut is left out: it is
// neither searched nor counted.
func Sonarr(c *sonarr.Client, leaveOut []string) Reader { return &sonarrReader{c, leaveOut} }

func (r *sonarrReader) tags(ctx context.Context) (map[int]struct{}, error) {
	if len(r.leaveOut) == 0 {
		return nil, nil
	}
	tags, err := r.Tags(ctx)
	if err != nil {
		return nil, err
	}
	return arrapi.TagIDs(tags, r.leaveOut...), nil
}

func (r *sonarrReader) All(ctx context.Context) ([]store.Title, error) {
	out, err := r.tags(ctx)
	if err != nil {
		return nil, err
	}
	list, err := r.Series(ctx)
	if err != nil {
		return nil, err
	}
	titles := make([]store.Title, len(list))
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(atOnce)
	for i := range list {
		g.Go(func() error {
			var err error
			titles[i], err = r.series(ctx, &list[i], out)
			return err
		})
	}
	return titles, g.Wait()
}

func (r *sonarrReader) One(ctx context.Context, inner string) (store.Title, bool, error) {
	id, err := strconv.Atoi(inner)
	if err != nil {
		return store.Title{}, false, err
	}
	out, err := r.tags(ctx)
	if err != nil {
		return store.Title{}, false, err
	}
	s, found, err := r.SeriesByID(ctx, id)
	if err != nil || !found {
		return store.Title{}, false, err
	}
	t, err := r.series(ctx, &s, out)
	return t, err == nil, err
}

func (r *sonarrReader) Since(ctx context.Context, then time.Time) ([]change, error) {
	list, err := r.HistorySince(ctx, then, sonarr.EventDownloadImported, sonarr.EventFolderImported, sonarr.EventFileRenamed, sonarr.EventFileDeleted)
	if err != nil {
		return nil, err
	}
	out := make([]change, len(list))
	for i := range list {
		out[i] = change{At: list[i].Date, Inner: strconv.Itoa(list[i].SeriesID), ID: list[i].ID}
	}
	return out, nil
}

// series is s with its episodes and files.
func (r *sonarrReader) series(ctx context.Context, s *sonarr.Series, leftOut map[int]struct{}) (store.Title, error) {
	episodes, err := r.EpisodesWithFiles(ctx, s.ID)
	if err != nil {
		return store.Title{}, err
	}
	t := store.Title{
		Inner:    strconv.Itoa(s.ID),
		Folder:   s.Folder,
		Name:     s.Title,
		Names:    otherNames(s.Title, append([]string{s.OriginalTitle}, s.AlternateTitles...)),
		Original: languageOf(s.OriginalLanguage),
		IMDb:     s.IDs.IMDb,
		TMDB:     uint64(max(s.IDs.TMDB, 0)),
		Year:     max(s.Year, 0),
		LeftOut:  arrapi.HasAnyTag(s.Tags, leftOut),
		Episodes: make([]store.Listed, len(episodes)),
		Files:    map[string]store.File{},
	}
	// Locks and searches go by the aired order. The numbers of another one would
	// name other episodes, so such a series rests.
	if s.Order.Official {
		t.ID = store.SeriesID(uint64(max(s.IDs.TVDB, 0)))
	}
	for i := range episodes {
		e := &episodes[i]
		t.Episodes[i] = store.Listed{
			Season: e.Season, Number: e.Number, Name: e.Title, Aired: e.AirDate, Absolute: e.Absolute, TVDB: uint64(max(e.TVDBID, 0)),
		}
		if f := e.File; f != nil {
			t.Episodes[i].File = strconv.Itoa(f.ID)
			t.Files[t.Episodes[i].File] = store.File{Path: f.Path, Release: f.SceneName, Size: f.Size}
		}
	}
	return t, nil
}
