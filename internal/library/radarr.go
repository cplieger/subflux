package library

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/radarr"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/store"
)

type radarrReader struct {
	*radarr.Client
	leaveOut []string
}

// Radarr reads the films of c. One with a tag of leaveOut is left out: it is
// neither searched nor counted.
func Radarr(c *radarr.Client, leaveOut []string) Reader { return &radarrReader{c, leaveOut} }

func (r *radarrReader) tags(ctx context.Context) (map[int]struct{}, error) {
	if len(r.leaveOut) == 0 {
		return nil, nil
	}
	tags, err := r.Tags(ctx)
	if err != nil {
		return nil, err
	}
	return arrapi.TagIDs(tags, r.leaveOut...), nil
}

func (r *radarrReader) All(ctx context.Context) ([]store.Title, error) {
	out, err := r.tags(ctx)
	if err != nil {
		return nil, err
	}
	movies, err := r.Movies(ctx)
	if err != nil {
		return nil, err
	}
	titles := make([]store.Title, len(movies))
	for i := range movies {
		titles[i] = film(&movies[i], out)
	}
	return titles, nil
}

func (r *radarrReader) One(ctx context.Context, inner string) (store.Title, bool, error) {
	id, err := strconv.Atoi(inner)
	if err != nil {
		return store.Title{}, false, err
	}
	out, err := r.tags(ctx)
	if err != nil {
		return store.Title{}, false, err
	}
	m, found, err := r.MovieByID(ctx, id)
	if err != nil || !found {
		return store.Title{}, false, err
	}
	return film(&m, out), true, nil
}

func (r *radarrReader) Since(ctx context.Context, then time.Time) ([]Change, error) {
	list, err := r.HistorySince(ctx, then, radarr.EventDownloadImported, radarr.EventFolderImported, radarr.EventFileRenamed, radarr.EventFileDeleted)
	if err != nil {
		return nil, err
	}
	out := make([]Change, len(list))
	for i := range list {
		out[i] = Change{At: list[i].Date, Inner: strconv.Itoa(list[i].MovieID), ID: list[i].ID}
	}
	return out, nil
}

func film(m *radarr.Movie, leftOut map[int]struct{}) store.Title {
	t := store.Title{
		Inner:    strconv.Itoa(m.ID),
		ID:       store.MovieID(uint64(max(m.IDs.TMDB, 0))),
		Folder:   m.Folder,
		Name:     m.Title,
		Names:    otherNames(m.Title, m.AlternateTitles),
		Original: languageOf(m.OriginalLanguage),
		IMDb:     m.IDs.IMDb,
		Year:     max(m.Year, 0),
		LeftOut:  arrapi.HasAnyTag(m.Tags, leftOut),
		Episodes: []store.Listed{{}},
	}
	if m.File != nil {
		file := strconv.Itoa(m.File.ID)
		t.Files = map[string]store.File{file: {Path: m.File.Path, Release: m.File.SceneName, Size: m.File.Size}}
		t.Episodes[0].File = file
	}
	return t
}

// otherNames is names without repeats and without name itself.
func otherNames(name string, names []string) []string {
	seen := map[string]bool{"": true, strings.ToLower(name): true}
	var out []string
	for _, n := range names {
		if k := strings.ToLower(n); !seen[k] {
			seen[k] = true
			out = append(out, n)
		}
	}
	return out
}

// arrNames are languages that Sonarr and Radarr name as nobody else does, and
// words among them that are no language ("" here).
var arrNames = map[string]string{
	"unknown": "", "any": "", "original": "",
	"spanish (latino)": "es-419", "flemish": "nl-BE", "bengali": "bn",
}

// languageOf is the tag for a language as Sonarr or Radarr names it, "" if it
// names none.
func languageOf(name string) string {
	if tag, ours := arrNames[strings.ToLower(strings.TrimSpace(name))]; ours {
		return tag
	}
	tag, _ := language.FromName(name)
	return tag.String()
}
