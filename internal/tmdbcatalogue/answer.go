package tmdbcatalogue

import (
	"encoding/json"
	"strconv"

	"github.com/cplieger/go/core/jsonx"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/seriesorder"
)

const (
	// maxBody bounds one answer; a larger one is refused, never cut.
	maxBody = 16 << 20
	// maxSeasons and maxGroups bound what one reading asks: every 20
	// seasons and every episode group cost a request.
	maxSeasons = 256
	maxGroups  = 100
	// maxGroupID bounds an episode group's id, 24 hex digits on TMDB.
	maxGroupID = 32
)

// jsonLimits bound one answer. The longest series have some 15,000 episodes of
// about 20 members each.
var jsonLimits = jsonx.Limits{MaxBytes: maxBody, MaxElements: 2_000_000}

// outline is a series answer's season numbers, in TMDB's order, and its
// episode groups, each id once.
type outline struct {
	seasons []int
	groups  []groupRef
}

type groupRef struct{ id, name string }

type wireSeries struct {
	Groups *struct {
		Results []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"results"`
	} `json:"episode_groups"`
	Seasons []struct {
		Number *int `json:"season_number"`
	} `json:"seasons"`
	ID uint64 `json:"id"`
}

type wireSeason struct {
	Number   *int          `json:"season_number"`
	Episodes []wireEpisode `json:"episodes"`
}

// wireEpisode is an episode of a season or of an episode group; Order is
// its 0-based place in a group, absent in a season.
type wireEpisode struct {
	AirDate *string `json:"air_date"`
	Name    *string `json:"name"`
	Season  *int    `json:"season_number"`
	Number  *int    `json:"episode_number"`
	Order   *int    `json:"order"`
	ID      uint64  `json:"id"`
}

type wireGroup struct {
	ID     string `json:"id"`
	Groups []struct {
		Order    *int          `json:"order"`
		Episodes []wireEpisode `json:"episodes"`
	} `json:"groups"`
}

// decodeOutline reads series id's answer; groups says whether it was asked
// with its episode groups, which it must then list.
func decodeOutline(body []byte, id uint64, groups bool) (outline, error) {
	var w wireSeries
	if err := jsonx.Unmarshal(body, &w, jsonLimits); err != nil {
		return outline{}, decodeError(err)
	}
	switch {
	case w.ID != id:
		return outline{}, errtext.New("the answer is not for the series asked")
	case len(w.Seasons) > maxSeasons:
		return outline{}, errtext.Errorf("the answer lists %d seasons, over %d", len(w.Seasons), maxSeasons)
	case groups && w.Groups == nil:
		return outline{}, errtext.New("the answer lists no episode groups")
	}
	var o outline
	for _, s := range w.Seasons {
		if s.Number == nil || !media.ValidEpisodeNumber(*s.Number) {
			return outline{}, errtext.New("a season's number is absent or out of range")
		}
		o.seasons = append(o.seasons, *s.Number)
	}
	if !groups {
		return o, nil
	}
	if n := len(w.Groups.Results); n > maxGroups {
		return outline{}, errtext.Errorf("the answer lists %d episode groups, over %d", n, maxGroups)
	}
	seen := make(map[string]bool, len(w.Groups.Results))
	for _, g := range w.Groups.Results {
		if !validGroupID(g.ID) {
			return outline{}, errtext.Errorf("an episode group's id is not 1 to %d bytes of [a-z0-9]", maxGroupID)
		}
		if !seen[g.ID] {
			seen[g.ID] = true
			o.groups = append(o.groups, groupRef{id: g.ID, name: g.Name})
		}
	}
	return o, nil
}

// decodeSeasons reads the key-order episodes of seasons from series id's
// answer, which appended each as season/<number>.
func decodeSeasons(body []byte, id uint64, seasons []int) ([]seriesorder.Titled, error) {
	var appended map[string]json.RawMessage
	if err := jsonx.Unmarshal(body, &appended, jsonLimits); err != nil {
		return nil, decodeError(err)
	}
	if err := isFor(appended["id"], id); err != nil {
		return nil, err
	}
	var out []seriesorder.Titled
	for _, n := range seasons {
		raw, ok := appended[seasonAppend(n)]
		if !ok {
			return nil, errtext.Errorf("the answer lacks season %d", n)
		}
		var s wireSeason
		if err := jsonx.Unmarshal(raw, &s, jsonLimits); err != nil {
			return nil, errtext.Errorf("season %d: %w", n, decodeError(err))
		}
		if s.Number == nil || *s.Number != n {
			return nil, errtext.Errorf("the answer for season %d is another season's", n)
		}
		for i := range s.Episodes {
			e, err := s.Episodes[i].keyEpisode(n)
			if err != nil {
				return nil, errtext.Errorf("season %d, episode %d: %w", n, i, err)
			}
			out = append(out, e)
		}
	}
	return out, nil
}

// decodeGroup reads episode group gid's places: a group's order is the
// season and an episode's order, counted from 0, plus one its number
// (https://developer.themoviedb.org/reference/tv-episode-group-details).
func decodeGroup(body []byte, gid string) ([]seriesorder.OrderEpisode, error) {
	var w wireGroup
	if err := jsonx.Unmarshal(body, &w, jsonLimits); err != nil {
		return nil, decodeError(err)
	}
	if w.ID != gid {
		return nil, errtext.New("the answer is not for the episode group asked")
	}
	var out []seriesorder.OrderEpisode
	for _, g := range w.Groups {
		if g.Order == nil || !media.ValidEpisodeNumber(*g.Order) {
			return nil, errtext.New("a group's order is absent or out of range")
		}
		for i, e := range g.Episodes {
			switch {
			case !media.ValidExternalID(e.ID):
				return nil, errtext.Errorf("group %d, episode %d: id %d is out of range", *g.Order, i, e.ID)
			case e.Order == nil || !media.ValidEpisodeNumber(*e.Order) || !media.ValidEpisodeNumber(*e.Order+1):
				return nil, errtext.Errorf("group %d, episode %d: its order is absent or out of range", *g.Order, i)
			}
			out = append(out, seriesorder.OrderEpisode{AirDate: deref(e.AirDate), ID: e.ID, Season: *g.Order, Episode: *e.Order + 1})
		}
	}
	return out, nil
}

// isFor refuses an answer whose id, raw, is not id.
func isFor(raw json.RawMessage, id uint64) error {
	var got uint64
	if raw != nil {
		if err := jsonx.Unmarshal(raw, &got, jsonLimits); err != nil {
			return errtext.Errorf("the answer's id: %w", decodeError(err))
		}
	}
	if got != id {
		return errtext.New("the answer is not for the series asked")
	}
	return nil
}

// keyEpisode is a season's episode; season is the season it was asked in.
func (e *wireEpisode) keyEpisode(season int) (seriesorder.Titled, error) {
	switch {
	case !media.ValidExternalID(e.ID):
		return seriesorder.Titled{}, errtext.Errorf("id %d is out of range", e.ID)
	case e.Season == nil || *e.Season != season:
		return seriesorder.Titled{}, errtext.New("its season number is absent or another season's")
	case e.Number == nil || !media.ValidEpisodeNumber(*e.Number):
		return seriesorder.Titled{}, errtext.New("its episode number is absent or out of range")
	}
	return seriesorder.Titled{Title: deref(e.Name), AirDate: deref(e.AirDate), ID: e.ID, Season: season, Episode: *e.Number}, nil
}

func seasonAppend(n int) string { return "season/" + strconv.Itoa(n) }

func validGroupID(id string) bool {
	if id == "" || len(id) > maxGroupID {
		return false
	}
	for i := range len(id) {
		if b := id[i]; (b < 'a' || b > 'z') && (b < '0' || b > '9') {
			return false
		}
	}
	return true
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// decodeError names where the answer broke, never what it held, so no TMDB text
// reaches a log line.
func decodeError(err error) error {
	if said, ok := errtext.Decode(err); ok {
		return errtext.Errorf("the answer does not decode: %s", said)
	}
	return errtext.New("the answer is not a TMDB series")
}
