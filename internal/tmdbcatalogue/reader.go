package tmdbcatalogue

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/seriesorder"
)

const (
	// english is the language of a Reading's titles.
	english = "en"
	// maxAppend is TMDB's bound on append_to_response
	// (https://developer.themoviedb.org/docs/errors, code 27).
	maxAppend = 20
)

// Reader is TMDB's seriesorder.Reader: a series' seasons are its key order
// and each of its episode groups another order, whose Order.Catalogue is the
// group's id. It is safe for concurrent use.
type Reader struct{ c *client }

var _ seriesorder.Reader = (*Reader)(nil)

// New is the reader with token, a TMDB API read access token, as its
// bearer; the caller holds it non-empty. base, nil meaning a zero
// client, is copied onto ssrf's transport, which dials only public addresses
// on port 443 or sends through proxy, nil meaning direct, with an
// exact-origin redirect policy; a nil log is slog.Default.
func New(base *http.Client, proxy func(*http.Request) (*url.URL, error), token string, log *slog.Logger) *Reader {
	if log == nil {
		log = slog.Default()
	}
	return &Reader{c: newClient(base, proxy, token, log)}
}

// Scheme is TMDB, whose ids the reader's readings carry.
func (*Reader) Scheme() media.Scheme { return media.TMDB }

// Name is "TMDB".
func (*Reader) Name() string { return "TMDB" }

// Credentialed is true: TMDB can refuse the token.
func (*Reader) Credentialed() bool { return true }

// Read asks the series with its episode groups, its seasons, then each
// group; a group answering 404 is left out, so the join answers its order
// unknown.
func (r *Reader) Read(ctx context.Context, id uint64, order string) (seriesorder.Reading, error) {
	o, eps, err := r.series(ctx, id, english, true)
	switch {
	case absent(err):
		return seriesorder.Reading{}, errtext.Errorf("series %d: %w", id, seriesorder.ErrNoSeries)
	case err != nil:
		return seriesorder.Reading{}, err
	}
	out := seriesorder.Reading{Episodes: eps}
	key := make([]mediasource.CatalogueEpisode, len(eps))
	for i := range eps {
		key[i] = eps[i].CatalogueEpisode
	}
	slices.SortStableFunc(o.groups, func(a, b groupRef) int { return seriesorder.Wanted(a.id, b.id, order) })
	others, cancel := context.WithTimeout(ctx, seriesorder.OtherOrders)
	defer cancel()
	for _, g := range o.groups {
		within := others
		if g.id == order {
			within = ctx
		}
		body, err := r.c.get(within, "/3/tv/episode_group/"+g.id, nil)
		if absent(err) {
			continue
		}
		var placed []seriesorder.OrderEpisode
		if err == nil {
			placed, err = decodeGroup(body, g.id)
		}
		switch {
		case err != nil && g.id == order:
			return seriesorder.Reading{}, errtext.Errorf("TMDB could not read an episode group of series %d: %w", id, err)
		case err != nil:
			out.Partial = true
			continue
		}
		out.Orders = append(out.Orders, seriesorder.PlaceOrder(g.id, g.name, key, placed))
	}
	return out, nil
}

// Titles is false for a language with no ISO 639-1 code, which TMDB's
// language parameter names (https://developer.themoviedb.org/docs/languages),
// and for a series TMDB no longer lists.
func (r *Reader) Titles(ctx context.Context, id uint64, lang string) ([]seriesorder.Titled, bool, error) {
	tag, ok := language.Parse(lang)
	code, ok1 := language.ISO1(tag)
	if !ok || !ok1 {
		return nil, false, nil
	}
	_, eps, err := r.series(ctx, id, code, false)
	switch {
	case absent(err):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	}
	return eps, true, nil
}

// series is id's outline and key-order episodes in lang, an ISO 639-1
// code, with its episode groups when groups: one request for the outline,
// then one per maxAppend seasons.
func (r *Reader) series(ctx context.Context, id uint64, lang string, groups bool) (outline, []seriesorder.Titled, error) {
	if !media.ValidExternalID(id) {
		return outline{}, nil, errtext.Errorf("the TMDB series id %d is outside 1 to 2^53-1", id)
	}
	q := url.Values{"language": {lang}}
	if groups {
		q.Set("append_to_response", "episode_groups")
	}
	body, err := r.c.get(ctx, seriesPath(id), q)
	if absent(err) {
		return outline{}, nil, err
	}
	var o outline
	if err == nil {
		o, err = decodeOutline(body, id, groups)
	}
	if err != nil {
		return outline{}, nil, seriesError(id, err)
	}
	var eps []seriesorder.Titled
	for chunk := range slices.Chunk(o.seasons, maxAppend) {
		appends := make([]string, len(chunk))
		for i, n := range chunk {
			appends[i] = seasonAppend(n)
		}
		q := url.Values{"language": {lang}, "append_to_response": {strings.Join(appends, ",")}}
		body, err := r.c.get(ctx, seriesPath(id), q)
		var got []seriesorder.Titled
		if err == nil {
			got, err = decodeSeasons(body, id, chunk)
		}
		if err != nil {
			return outline{}, nil, seriesError(id, err)
		}
		eps = append(eps, got...)
	}
	return o, eps, nil
}
