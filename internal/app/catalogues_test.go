package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/seriesorder"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
)

// tokenReader is TMDB as its token decides: goodToken lists two episodes of
// season 1 for any series, in its own order and in the DVD group, both
// placing each episode at its own place; any other token is refused.
type tokenReader struct{ token string }

const goodToken = "good-token"

func (tokenReader) Scheme() media.Scheme { return media.TMDB }
func (tokenReader) Name() string         { return "TMDB" }
func (tokenReader) Credentialed() bool   { return true }

func (r tokenReader) Read(ctx context.Context, id uint64, _ string) (seriesorder.Reading, error) {
	eps, _, err := r.Titles(ctx, id, "eng")
	if err != nil {
		return seriesorder.Reading{}, err
	}
	key := make([]mediasource.CatalogueEpisode, len(eps))
	placed := make([]seriesorder.OrderEpisode, len(eps))
	for i, e := range eps {
		key[i] = e.CatalogueEpisode
		placed[i] = seriesorder.OrderEpisode{ID: e.ID, Season: e.Season, Episode: e.Episode}
	}
	return seriesorder.Reading{Episodes: eps, Orders: []mediasource.CatalogueOrder{seriesorder.PlaceOrder(dvdGroup, "DVD", key, placed)}}, nil
}

func (r tokenReader) Titles(_ context.Context, id uint64, _ string) ([]seriesorder.Titled, bool, error) {
	if r.token != goodToken {
		return nil, false, fmt.Errorf("TMDB: %w", mediasource.ErrCatalogueRefused)
	}
	var eps []seriesorder.Titled
	for e := 1; e <= 2; e++ {
		eps = append(eps, seriesorder.Titled{Title: fmt.Sprint("Episode ", e), ID: id*10 + uint64(e), Season: 1, Episode: e})
	}
	return eps, true, nil
}

const dvdGroup = "5acf93ef"

var (
	dvdRoot   = mediasource.NativeRef{ID: "dvd", Kind: media.Episode}
	airedRoot = mediasource.NativeRef{ID: "aired", Kind: media.Episode}
)

// tmdbSeries is a series of TMDB id id in order o with episodes 1 to n of
// season 1.
func tmdbSeries(ref mediasource.NativeRef, id uint64, o mediasource.Order, n int) sourcetest.LibRoot {
	ids := media.ExternalIDs{TMDB: id}
	r := sourcetest.LibRoot{Root: mediasource.Root{Native: ref, Title: string(ref.ID), External: ids, Scheme: media.TMDB, Order: o}}
	for e := 1; e <= n; e++ {
		r.Items = append(r.Items, mediasource.Item{
			Native: mediasource.NativeID(fmt.Sprint(e)), External: ids, Title: fmt.Sprint("Episode ", e),
			VideoPath:       fmt.Sprintf("/tv/%s/%d.mkv", ref.ID, e),
			SeriesNumbering: media.Numbering{Scheme: media.TMDB, Season: 1, Episode: e},
		})
	}
	return r
}

// tokenRig is one source listing a TMDB series in a DVD episode group and
// one in TMDB's own order, scanned over catalogues built from the metadata
// section in force; tokens records each section's token a build read.
type tokenRig struct {
	db     *statedb.Store
	jobs   *status.Store
	reg    *measure.Registry
	m      *mediaSources
	stop   func()
	kinds  []mediasource.AdapterKind
	tokens []string
	a      settings.Active
	mu     sync.Mutex
}

func newTokenRig(t *testing.T) *tokenRig {
	t.Helper()
	lib := &sourcetest.Library{}
	lib.Put(tmdbSeries(dvdRoot, 1399, mediasource.Order{ID: "dvd", Label: "DVD", Catalogue: dvdGroup}, 2))
	lib.Put(tmdbSeries(airedRoot, 2000, mediasource.Order{ID: "aired", Label: "Aired", KeyOrder: true}, 1))
	f := sourcetest.NewFake(lib, mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Changes: true, Orders: true}}})
	r := &tokenRig{kinds: []mediasource.AdapterKind{sourcetest.FakeKind("fake", f)}}
	db := statedbtest.Open(t)
	p, errs := language.ParsePolicy(parseNode(t, "default: [{tag: en}]"))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if err := db.Activate(t.Context(), statedb.Activation{Sources: []media.SourceID{"tv"}, Languages: p}); err != nil {
		t.Fatal(err)
	}
	var err error
	if r.jobs, err = status.New(t.Context(), statustest.NewMemPersister()); err != nil {
		t.Fatal(err)
	}
	r.db = db
	r.a = settings.Active{Sources: sourcesOf(t, r.kinds, "[{id: tv, type: fake, url: 'http://tv', token: t1}]"), Scan: rigSchedule}
	return r
}

func (r *tokenRig) catalogues(md tmdbcatalogue.Config) []mediasource.OrderCatalogue {
	r.mu.Lock()
	r.tokens = append(r.tokens, md.Token())
	r.mu.Unlock()
	if md.Token() == "" {
		return sourcetest.TVDBPlaces()
	}
	return append(sourcetest.TVDBPlaces(), seriesorder.New(tokenReader{md.Token()}, r.db, slog.New(slog.DiscardHandler)))
}

func (r *tokenRig) built() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.tokens)
}

// start builds the sources over r.a as boot does and runs their Scanner
// past its boot walk.
func (r *tokenRig) start(t *testing.T) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	live := newLiveSources(mediarefresh.New(mediarefresh.Deps{Store: r.db, Logger: log}), mediawrite.Deps{Store: r.db, Alerts: r.jobs, Policy: r.db.Policy, Logger: log})
	var err error
	if r.m, err = newMediaSources(t.Context(), &r.a, r.kinds, mediasource.Deps{Logger: log}, r.catalogues, r.db, testFingerprints, scan.Deps{Store: scan.Library{Store: r.db}, Status: r.jobs, Logger: log}, live); err != nil {
		t.Fatal(err)
	}
	r.reg = measure.NewRegistry("subflux")
	r.reg.MustRegister(r.m.scan.Collectors()...)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.m.scan.Run(ctx) }()
	var once sync.Once
	r.stop = func() {
		once.Do(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Run = %v", err)
			}
			r.m.live.load().Close()
		})
	}
	t.Cleanup(r.stop)
	time.Sleep(time.Minute)
	synctest.Wait()
}

// save applies a settings save of token, "" removing it, and waits one
// change interval.
func (r *tokenRig) save(t *testing.T, token string) {
	t.Helper()
	next := r.a
	next.Metadata = tmdbcatalogue.Config{}
	if token != "" {
		next.Metadata = metadataWith(t, token)
	}
	if !r.m.reloadSources(t.Context(), &r.a, &next, nil) {
		t.Fatal("the save did not apply")
	}
	r.a = next
	time.Sleep(rigSchedule.Change)
	synctest.Wait()
}

func (r *tokenRig) lastComplete(t *testing.T) float64 {
	t.Helper()
	fams, err := r.reg.Gather(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fams {
		if f.Name == lastComplete && len(f.Samples) == 1 {
			return f.Samples[0].Value
		}
	}
	t.Fatalf("no %s sample", lastComplete)
	return 0
}

func episodeKey(t *testing.T, id uint64, e int) media.Key {
	t.Helper()
	k, ok := media.Choose(media.Episode, media.ExternalIDs{TMDB: id}, media.Numbering{Scheme: media.TMDB, Season: 1, Episode: e})
	if !ok {
		t.Fatalf("no key for TMDB %d episode %d", id, e)
	}
	return k
}

// want fails unless the DVD series' episodes are keyed as keyed says, the
// stored preserved roots are preserved, and the series in TMDB's own order
// is keyed whatever the token.
func (r *tokenRig) want(t *testing.T, step string, keyed bool, preserved []statedb.PreservedRoot) {
	t.Helper()
	for e := 1; e <= 2; e++ {
		if _, found, err := statedbtest.ItemRow(t.Context(), r.db, episodeKey(t, 1399, e)); err != nil || found != keyed {
			t.Errorf("%s: DVD episode %d keyed %v, %v; want %v", step, e, found, err, keyed)
		}
	}
	if _, found, err := statedbtest.ItemRow(t.Context(), r.db, episodeKey(t, 2000, 1)); err != nil || !found {
		t.Errorf("%s: the series in TMDB's own order keyed %v, %v; want keyed without a catalogue", step, found, err)
	}
	conds, err := r.db.SourceConditions(t.Context(), "tv")
	if err != nil || !slices.Equal(conds.Preserved, preserved) {
		t.Errorf("%s: preserved roots %+v, %v; want %+v", step, conds.Preserved, err, preserved)
	}
	rowsPage, err := r.db.Unidentified(t.Context(), statedb.From{}, 10)
	rows := rowsPage.Rows
	if err != nil {
		t.Fatal(err)
	}
	unknown := 0
	for i := range rows {
		if rows[i].Item.Unidentified == mediasource.ReasonOrderUnknown {
			unknown++
		}
	}
	if want := map[bool]int{true: 0, false: 2}[keyed || len(preserved) > 0]; unknown != want {
		t.Errorf("%s: %d episodes listed order_unknown; want %d", step, unknown, want)
	}
}

// A token edit rebuilds the catalogues and the Set and rereads, at the next
// change batch and with no full scan, every root the edit reads otherwise;
// a restart builds the catalogues from the saved token.
func TestTokenEditRereadsTMDBRoots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTokenRig(t)
		r.start(t)
		r.want(t, "no token", false, nil)
		walked := r.lastComplete(t)
		refused := []statedb.PreservedRoot{{Root: dvdRoot, Title: string(dvdRoot.ID), Cause: mediasource.Unauthorized, Scheme: media.TMDB}}

		set := r.m.live.load()
		r.save(t, goodToken)
		if r.m.live.load() == set {
			t.Error("a token edit kept the Set")
		}
		r.want(t, "a token added", true, nil)

		r.save(t, "refused-token")
		r.want(t, "a token refused", true, refused)
		if got := r.lastComplete(t); got != walked {
			t.Errorf("last full scan %v after the token edits; want none since %v", got, walked)
		}

		r.stop()
		r.start(t)
		r.want(t, "a restart with the refused token", true, refused)
		if got := r.built(); !slices.Equal(got, []string{"", goodToken, "refused-token", "refused-token"}) {
			t.Errorf("catalogues built for tokens %q; want one build per save and the restart's from the saved token", got)
		}
		walked = r.lastComplete(t)

		r.save(t, "")
		r.want(t, "the token removed", false, nil)
		if got := r.lastComplete(t); got != walked {
			t.Errorf("last full scan %v after the token's removal; want none since %v", got, walked)
		}
	})
}
