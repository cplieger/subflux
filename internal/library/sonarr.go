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
	orders   Orders
	leaveOut []string
}

// Orders says where in the order in which a series was first shown its episodes
// are.
type Orders interface {
	Of(ctx context.Context, tvdb uint64, episodes []uint64) (store.Orders, bool, error)
}

// Sonarr reads the series of c. One with a tag of leaveOut is left out: it is
// neither searched nor counted. One that Sonarr keeps in another order gets the
// numbers of the first by o.
func Sonarr(c *sonarr.Client, o Orders, leaveOut []string) Reader {
	return &sonarrReader{c, o, leaveOut}
}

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
	// Locks and searches go by the order in which a series was first shown. The
	// numbers of another one would name other episodes, so without the first the
	// series rests.
	tvdb := uint64(max(s.IDs.TVDB, 0))
	if s.Order.Official || r.renumber(ctx, &t, tvdb) {
		t.ID = store.SeriesID(tvdb)
	}
	return t, ctx.Err()
}

// renumber gives the episodes of t their places in the order in which it was first
// shown, and reports whether those are known. One that has none there is left
// out, with all others in its file.
func (r *sonarrReader) renumber(ctx context.Context, t *store.Title, tvdb uint64) bool {
	if tvdb == 0 || r.orders == nil {
		return false
	}
	own := make([]uint64, len(t.Episodes))
	for i := range t.Episodes {
		own[i] = t.Episodes[i].TVDB
	}
	got, known, err := r.orders.Of(ctx, tvdb, own)
	if err != nil || !known {
		return false
	}
	at := map[uint64]*store.Numbered{}
	for i := range got.Aired {
		at[got.Aired[i].TVDB] = &got.Aired[i]
	}
	unknown := map[string]bool{} // files with an episode that has no place
	for i := range t.Episodes {
		if e := &t.Episodes[i]; e.File != "" && at[e.TVDB] == nil {
			unknown[e.File] = true
		}
	}
	kept := t.Episodes[:0]
	for _, e := range t.Episodes {
		if n := at[e.TVDB]; n != nil && !unknown[e.File] {
			e.Episode, e.Absolute = n.Episode, n.Absolute
			kept = append(kept, e)
		}
	}
	t.Episodes = kept
	return len(kept) > 0
}
