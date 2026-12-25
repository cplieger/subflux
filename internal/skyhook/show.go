package skyhook

import (
	"encoding/json"
	"reflect"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

const (
	// maxBody bounds one answer; a larger one is refused, never cut.
	maxBody = 16 << 20
	// maxOrders bounds an answer's seasonTypes: TVDB has seven order types
	// (thetvdb/v4-api docs/swagger.yml), and each one listed costs a fetch.
	maxOrders = 16
)

// Show is the decoded subset of one answer: an answer for the series asked,
// listing its orders, with no episode when the order holds none.
type Show struct {
	Orders   []string // the types of its orders, such as "dvd", at least one
	Episodes []Episode
}

// Episode is one episode where the requested order places it. ID passes
// media.ValidExternalID and each number between 0 and 65,535.
type Episode struct {
	ID                       uint64 // the TVDB episode id
	Season, Number, Absolute int    // Absolute 0 when SkyHook sends none
}

// wireEpisode reads the fields Sonarr's own SkyHook resource reads
// (NzbDrone.Core/MetadataSource/SkyHook/Resource/EpisodeResource.cs).
type wireEpisode struct {
	Season   *int   `json:"seasonNumber"`
	Number   *int   `json:"episodeNumber"`
	Absolute *int   `json:"absoluteEpisodeNumber"`
	ID       uint64 `json:"tvdbId"`
}

// wireShow is an answer; SkyHook omits episodes for an order holding none.
type wireShow struct {
	SeasonTypes []struct {
		Type string `json:"type"`
	} `json:"seasonTypes"`
	Episodes []wireEpisode `json:"episodes"`
	ID       uint64        `json:"tvdbId"`
}

// decode reads an answer for series tvdbID; one for another series, or
// with no seasonTypes, as an error object or an empty body has, is refused.
func decode(body []byte, tvdbID int) (Show, error) {
	var w wireShow
	if err := json.Unmarshal(body, &w); err != nil {
		return Show{}, decodeError(err)
	}
	switch {
	case w.ID != uint64(tvdbID): // #nosec G115 -- checkSegments holds tvdbID to 1 to 2^31-1
		return Show{}, errtext.New("the answer is not for the series asked")
	case len(w.SeasonTypes) == 0:
		return Show{}, errtext.New("the answer lists no order")
	case len(w.SeasonTypes) > maxOrders:
		return Show{}, errtext.Errorf("the answer lists %d orders, over %d", len(w.SeasonTypes), maxOrders)
	}
	s := Show{Orders: make([]string, len(w.SeasonTypes)), Episodes: make([]Episode, len(w.Episodes))}
	for i, t := range w.SeasonTypes {
		s.Orders[i] = t.Type
	}
	for i, e := range w.Episodes {
		ep, err := e.episode()
		if err != nil {
			return Show{}, errtext.Errorf("episode %d: %w", i, err)
		}
		s.Episodes[i] = ep
	}
	return s, nil
}

func (e *wireEpisode) episode() (Episode, error) {
	switch {
	case !media.ValidExternalID(e.ID):
		return Episode{}, errtext.Errorf("tvdbId %d is out of range", e.ID)
	case e.Season == nil || e.Number == nil:
		return Episode{}, errtext.New("no season or episode number")
	case !validNumber(*e.Season) || !validNumber(*e.Number):
		return Episode{}, errtext.Errorf("season %d, episode %d is out of range", *e.Season, *e.Number)
	case e.Absolute != nil && !validNumber(*e.Absolute):
		return Episode{}, errtext.Errorf("absolute number %d is out of range", *e.Absolute)
	}
	out := Episode{ID: e.ID, Season: *e.Season, Number: *e.Number}
	if e.Absolute != nil {
		out.Absolute = *e.Absolute
	}
	return out, nil
}

// validNumber reports whether n can be a season or an episode.
func validNumber(n int) bool { return n >= 0 && n < 1<<16 }

// decodeError names where the answer broke, never what it held, so no
// SkyHook text reaches a log line.
func decodeError(err error) error {
	if said, ok := errtext.Decode(err, reflect.TypeFor[wireShow]()); ok {
		return errtext.Errorf("the answer does not decode: %s", said)
	}
	return errtext.New("the answer is not a SkyHook show")
}
