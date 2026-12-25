package mediasource

import (
	"cmp"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

// Catalogue is one catalogue reading of a series' episode orders. Places
// and air dates are the same in every language, so it holds no title.
type Catalogue struct {
	// Fetched is when the catalogue answered this reading's order requests.
	Fetched time.Time
	// Orders lists every order but the key order.
	Orders []CatalogueOrder
	// Episodes are the scheme's key order.
	Episodes []CatalogueEpisode
	// ID and Scheme name the series in the catalogue.
	ID     uint64
	Scheme media.Scheme
	// Partial is the catalogue having failed to answer an order other than
	// the asked one, which Orders therefore lacks.
	Partial bool
}

// CatalogueOrder is one order's places for the catalogue's episodes.
type CatalogueOrder struct {
	// ID is the catalogue's name for the order, which Order.Catalogue
	// selects; Label is its display label.
	ID, Label string
	// Places is parallel to Catalogue.Episodes.
	Places []Place
	// Extra are the order's places Places cannot hold, an episode the aired
	// list lacks or an aired episode's second place, ascending by season and
	// episode.
	Extra []ExtraPlace
}

// Place is an episode's season and episode in one order; Listed is false
// when the order leaves the episode out.
type Place struct {
	Season, Episode int
	Listed          bool
}

// ExtraPlace is an order's place for an episode the key order lacks; such an
// episode can agree with a source's list but has no aired key.
type ExtraPlace struct {
	// AirDate is YYYY-MM-DD, or "" when the catalogue lists none.
	AirDate         string
	Season, Episode int
}

// CatalogueEpisode is one episode of the key order.
type CatalogueEpisode struct {
	// AirDate is YYYY-MM-DD, or "" when the catalogue lists none.
	AirDate string
	// ID is the episode's id in the catalogue's scheme, distinct in a
	// catalogue.
	ID uint64
	// Season, Episode and Absolute are the key order's; Absolute is 0 when
	// none.
	Season, Episode, Absolute int
}

// TitleSet is one language's episode titles of a reading; an episode with no
// title in Language is absent.
type TitleSet struct {
	// Language is an ISO 639-2/T code.
	Language string
	// Titles ascend by ID.
	Titles []EpisodeTitle
	// Found is false when the catalogue answered 404 for Language.
	Found bool
}

// EpisodeTitle is one episode's title in a TitleSet's language.
type EpisodeTitle struct {
	Title string
	ID    uint64
}

// SeriesEvidence is one reading, never a mix: its catalogue and its title
// sets, ascending by Language, each holding the catalogue's key-order
// episodes.
type SeriesEvidence struct {
	Titles    []TitleSet
	Catalogue Catalogue
}

// RootEvidence is one root's evidence: Bound, the chosen reading (under any
// order but the key order, the reading its stored keys came from), and Held,
// a later reading its source's list has not agreed with, nil when none.
type RootEvidence struct {
	Held  *SeriesEvidence
	Bound SeriesEvidence
}

// moved counts the regular episodes (season above 0 in both orders) that
// Orders[order] lists at another place than the key order.
func (c *Catalogue) moved(order int) int {
	n := 0
	for i, p := range c.Orders[order].Places {
		e := c.Episodes[i]
		if p.Listed && p.Season > 0 && e.Season > 0 && (p.Season != e.Season || p.Episode != e.Episode) {
			n++
		}
	}
	return n
}

// Reordered is the order index of a catalogue Validate accepts: some order
// moves a regular episode. Whether an order is listed says nothing; most DVD
// orders move none.
func (c Catalogue) Reordered() bool { //nolint:gocritic // hugeParam: Catalogue is a value type, read where it is stored
	for i := range c.Orders {
		if c.moved(i) > 0 {
			return true
		}
	}
	return false
}

// Validate refuses an invalid reading, title sets repeated or out of order by
// Language, a title for an id its catalogue lacks, and a Held for another
// series or fetched no later than Bound.
func (r RootEvidence) Validate() error { //nolint:gocritic // hugeParam: RootEvidence is a value type, checked where it is decoded
	if err := r.Bound.validate(); err != nil {
		return refusal(errtext.Errorf("the bound reading is invalid: %w", err))
	}
	if r.Held == nil {
		return nil
	}
	if err := r.Held.validate(); err != nil {
		return refusal(errtext.Errorf("the held reading is invalid: %w", err))
	}
	switch bound, held := r.Bound.Catalogue, r.Held.Catalogue; {
	case held.Scheme != bound.Scheme || held.ID != bound.ID:
		return refusal(errtext.Errorf("the held reading is of series %d in scheme %d, bound of %d in scheme %d", held.ID, held.Scheme, bound.ID, bound.Scheme))
	case !held.Fetched.After(bound.Fetched):
		return refusal(errtext.New("the held reading was fetched no later than the bound one"))
	}
	return nil
}

func refusal(err error) error {
	if err == nil {
		return nil
	}
	return errtext.Errorf("the root's evidence is invalid: %w", err)
}

func (c *Catalogue) validate() error {
	if c.Scheme == media.None {
		return errtext.New("series names no scheme")
	}
	if !media.ValidExternalID(c.ID) {
		return errtext.Errorf("series id %d is outside 1 to 2^53-1", c.ID)
	}
	ids := make(map[uint64]bool, len(c.Episodes))
	for i, e := range c.Episodes {
		switch {
		case !media.ValidExternalID(e.ID):
			return errtext.Errorf("episode %d: id %d is outside 1 to 2^53-1", i, e.ID)
		case ids[e.ID]:
			return errtext.Errorf("episode %d is listed twice", e.ID)
		case !validPlace(e.Season, e.Episode):
			return errtext.Errorf("episode %d: %w", e.ID, placeError(e.Season, e.Episode))
		case !validAirDate(e.AirDate):
			return errtext.Errorf("episode %d: its air date is not YYYY-MM-DD", e.ID)
		}
		ids[e.ID] = true
	}
	orders := make(map[string]bool, len(c.Orders))
	for i := range c.Orders {
		o := &c.Orders[i]
		switch {
		case o.ID == "":
			return errtext.Errorf("order %d has no id", i)
		case orders[o.ID]:
			return errtext.Errorf("order %d's id is listed twice", i)
		}
		orders[o.ID] = true
		if err := o.validate(len(c.Episodes)); err != nil {
			return errtext.Errorf("order %d: %w", i, err)
		}
	}
	return nil
}

func (o *CatalogueOrder) validate(episodes int) error {
	if len(o.Places) != episodes {
		return errtext.Errorf("%d places for %d episodes", len(o.Places), episodes)
	}
	for _, p := range o.Places {
		if !validPlace(p.Season, p.Episode) {
			return placeError(p.Season, p.Episode)
		}
	}
	for i, x := range o.Extra {
		switch {
		case !validPlace(x.Season, x.Episode):
			return errtext.Errorf("an extra place is invalid: %w", placeError(x.Season, x.Episode))
		case !validAirDate(x.AirDate):
			return errtext.Errorf("extra place S%02dE%02d: its air date is not YYYY-MM-DD", x.Season, x.Episode)
		case i > 0 && cmpExtra(o.Extra[i-1], x) > 0:
			return errtext.Errorf("extra place S%02dE%02d is listed after S%02dE%02d", x.Season, x.Episode, o.Extra[i-1].Season, o.Extra[i-1].Episode)
		}
	}
	return nil
}

func (t TitleSet) validate() error {
	if !iso3Code(t.Language) {
		return errtext.New("its language is not three lowercase letters")
	}
	if !t.Found && len(t.Titles) > 0 {
		return errtext.New("it holds titles the catalogue did not find")
	}
	for i, e := range t.Titles {
		switch {
		case !media.ValidExternalID(e.ID):
			return errtext.Errorf("id %d is outside 1 to 2^53-1", e.ID)
		case i > 0 && t.Titles[i-1].ID >= e.ID:
			return errtext.Errorf("id %d follows %d", e.ID, t.Titles[i-1].ID)
		case e.Title == "":
			return errtext.Errorf("episode %d has an empty title", e.ID)
		}
	}
	return nil
}

func (s *SeriesEvidence) validate() error {
	if err := s.Catalogue.validate(); err != nil {
		return err
	}
	ids := make(map[uint64]bool, len(s.Catalogue.Episodes))
	for _, e := range s.Catalogue.Episodes {
		ids[e.ID] = true
	}
	for i, t := range s.Titles {
		if err := t.validate(); err != nil {
			return errtext.Errorf("title set %d: %w", i, err)
		}
		if i > 0 && s.Titles[i-1].Language >= t.Language {
			return errtext.Errorf("title set %d's language sorts before set %d's", i, i-1)
		}
		for _, e := range t.Titles {
			if !ids[e.ID] {
				return errtext.Errorf("title set %d titles episode %d, which the catalogue lacks", i, e.ID)
			}
		}
	}
	return nil
}

func validPlace(season, episode int) bool {
	return media.ValidEpisodeNumber(season) && media.ValidEpisodeNumber(episode)
}

func placeError(season, episode int) error {
	return errtext.Errorf("season %d episode %d is outside 0 to 65,535", season, episode)
}

func validAirDate(s string) bool {
	if s == "" {
		return true
	}
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func cmpExtra(a, b ExtraPlace) int {
	return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Episode, b.Episode))
}

func iso3Code(s string) bool {
	return len(s) == 3 && !slices.ContainsFunc([]byte(s), func(c byte) bool { return c < 'a' || c > 'z' })
}
