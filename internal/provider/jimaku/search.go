package jimaku

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/subtitleext"
)

// maxEntries bounds the entries one Search reads the files of. A TMDB id
// names one entry (none of Jimaku's 12,503 shared one on 2026-11-12), so it
// bounds only a malformed answer.
const maxEntries = 2

// codeUnauthorized is the ApiError code of a missing or refused key.
const codeUnauthorized = 7

type entry struct {
	Name         string `json:"name"`
	EnglishName  string `json:"english_name"`
	JapaneseName string `json:"japanese_name"`
	ID           int64  `json:"id"`
}

// title is the name of e search judges it by: the first of its romaji,
// English and Japanese names one of titles spells, case folded, so a root
// titled in any of them is not refused for the entry's other name; else
// its English name, else its romaji one.
func (e *entry) title(titles []string) string {
	for _, n := range []string{e.Name, e.EnglishName, e.JapaneseName} {
		if n != "" && slices.ContainsFunc(titles, func(t string) bool { return strings.EqualFold(strings.TrimSpace(t), strings.TrimSpace(n)) }) {
			return n
		}
	}
	return cmp.Or(e.EnglishName, e.Name)
}

type file struct {
	URL  string `json:"url"`
	Name string `json:"name"`
}

// apiError is Jimaku's error body, {"error": "unauthorized", "code": 7}, of
// which subflux reads the code: the error text is Jimaku's own wording.
type apiError struct {
	Code int `json:"code"`
}

// says is what a whole answer says of the key.
func says(body []byte) error {
	var e apiError
	if json.Unmarshal(body, &e) != nil || e.Code != codeUnauthorized {
		return nil
	}
	return provider.Fail(provider.Auth, errtext.Say("Jimaku refused the key"))
}

func (a *adapter) Search(ctx context.Context, q provider.Query) ([]provider.Candidate, error) { //nolint:gocritic // hugeParam: provider.Adapter takes the Query by value, so concurrent adapters never share one
	var kind string
	switch q.Kind {
	case media.Episode:
		kind = "tv"
	case media.Movie:
		kind = "movie"
	default:
		return nil, &provider.Skipped{Cause: errtext.Say("not an episode or a movie")}
	}
	if q.External.TMDB == 0 {
		return nil, &provider.Skipped{Cause: errtext.Say("no TMDB id")}
	}
	id := kind + ":" + strconv.FormatUint(q.External.TMDB, 10)
	es, err := a.entries(ctx, id, false)
	if err == nil && len(es) == 0 {
		es, err = a.entries(ctx, id, true)
	}
	if err != nil {
		return nil, err
	}
	var out []provider.Candidate
	for _, e := range es[:min(len(es), maxEntries)] {
		var fs []file
		if err := a.get(ctx, apiURL+"/entries/"+strconv.FormatInt(e.ID, 10)+"/files", &fs); err != nil {
			return out, err
		}
		out = append(out, candidates(fs, e.title(q.Titles), q.Titles)...)
	}
	return out, nil
}

// entries are the entries Jimaku keys by TMDB id among its anime, or among
// its other entries: the search's anime filter, true by default, splits the
// two, and TMDB keys mostly the others (testdata/README.md).
func (a *adapter) entries(ctx context.Context, id string, anime bool) ([]entry, error) {
	v := url.Values{"anime": {strconv.FormatBool(anime)}, "tmdb_id": {id}}
	var es []entry
	err := a.get(ctx, apiURL+"/entries/search?"+v.Encode(), &es)
	return es, err
}

// get decodes the list Jimaku answers to u into v. A 200 carrying an
// ApiError object is a refusal: Auth for code 7, else Permanent.
func (a *adapter) get(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", a.key)
	resp, err := a.c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := provider.ReadAll(resp, provider.MaxBody)
	if err != nil {
		return err
	}
	if bytes.HasPrefix(bytes.TrimSpace(b), []byte("{")) {
		var e apiError
		if err := json.Unmarshal(b, &e); err != nil {
			return provider.Fail(provider.Permanent, errtext.Say("could not decode the Jimaku error: %w", err))
		}
		if e.Code == codeUnauthorized {
			return provider.Fail(provider.Auth, errtext.Say("Jimaku refused the key"))
		}
		return provider.Fail(provider.Permanent, errtext.Say("Jimaku error %d", e.Code))
	}
	if err := json.Unmarshal(b, v); err != nil {
		return provider.Fail(provider.Permanent, errtext.Say("could not decode the Jimaku answer: %w", err))
	}
	return nil
}

// candidates are the subtitle files and zip or rar packs of an entry's
// files whose URL Fetch accepts, each Japanese, titled title and matched by
// id; the engine chooses a pack's member.
func candidates(fs []file, title string, titles []string) []provider.Candidate {
	var out []provider.Candidate
	for _, f := range fs {
		if _, ok := fileURL(f.URL); !ok || !offered(f.Name) {
			continue
		}
		out = append(out, provider.Candidate{
			Ref:       provider.NewRef(f.URL),
			Lang:      japanese,
			Release:   f.Name,
			Title:     title,
			Flags:     provider.Flags(language.Flags{}, titles, f.Name),
			MatchedBy: rank.ID,
			MatchedID: media.TMDB,
		})
	}
	return out
}

// offered reports a file name the engine can read: a subtitle, or a zip or
// rar pack. Jimaku also lists 7z packs and image subtitles, which it cannot.
func offered(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".zip", ".rar":
		return true
	}
	return subtitleext.ArchiveInput(name)
}
