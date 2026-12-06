// Package mediasource is what subflux learns from its media sources (Sonarr,
// Radarr): the facts a source reports about its series and movies, its change
// cursor, and the errors every source call answers with.
package mediasource

import (
	"maps"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
)

// NativeID is a source's own id for a root or item: 1 to 64 bytes of
// [A-Za-z0-9._:-], canonical decimal on Sonarr and Radarr. It is never
// identity; media.Key is.
type NativeID string

// NativeRef names a root in its source.
type NativeRef struct {
	ID   NativeID
	Kind media.Kind
}

// TagRef is a source's own id for one of its tags.
type TagRef NativeID

// Root is a series or a movie as its source reports it.
type Root struct {
	// Evidence is the root's SkyHook evidence from the aired join, nil when
	// none.
	Evidence  *RootEvidence
	AltTitles []string
	Title     string
	// Link is the root's page in the source's web UI, under public_url, else
	// url: an absolute http or https URL, or "".
	Link string
	// Language is the series' metadata language, zero when the source reports
	// none; the aired join asks SkyHook in it.
	Language language.Tag
	Order    Order
	Native   NativeRef
	External media.ExternalIDs
	// Year is the series' or movie's year, 0 when the source gives none.
	Year int
}

// Order is a series' episode order as its source names it; a movie's is
// zero. Name is "" while the source names none, and Aired means the order's
// numbers are TVDB's aired order.
type Order struct {
	Type, Name string
	Aired      bool
}

// Item is one episode or movie of a Root, whose kind it shares.
type Item struct {
	// AudioLangs are the file's audio tracks, in track order.
	AudioLangs []language.Tag
	Tags       []TagRef
	Native     NativeID
	Title      string
	// AirDate is YYYY-MM-DD as the source lists it; "" while unaired.
	AirDate              string
	VideoPath, SceneName string
	OriginalLang         language.Tag
	External             media.ExternalIDs
	// Numbering is the episode's place in TVDB's aired order, the one its key
	// is chosen by; the Set sets it from the aired join, overwriting any
	// adapter's value.
	Numbering media.Numbering
	// SeriesNumbering is the episode's place in Root.Order, as the source
	// lists and names it; it equals Numbering under the aired order.
	SeriesNumbering media.Numbering
	// Absolute is the aired absolute number, 0 when none: the source's own
	// under the aired order, the join's under any other.
	Absolute int
	// Excluded is set by the Set alone, from the source's exclude tags.
	Excluded bool
}

// Change names a root whose items may have changed, a deletion included.
type Change struct{ Root NativeRef }

// Capabilities split what a source instance can do from what it can do for
// one kind, since one app can rescan films and not series.
type Capabilities struct {
	// Kinds are the kinds the instance serves, each with its own abilities.
	Kinds map[media.Kind]KindCapabilities
	// Events is a push stream for the whole instance.
	Events bool
	// Tags applies to every kind the instance serves.
	Tags bool
	// Folders is the instance listing the folders its files live under.
	Folders bool
}

// KindCapabilities are what a source can do for one kind it serves.
type KindCapabilities struct {
	// Changes is a pollable change cursor covering this kind.
	Changes bool
	Rescan  bool
	Posters bool
	// Orders is episodes only: the source may list a series in an order
	// other than its scheme's key order.
	Orders  bool
	Listing Listing
}

// Listing is what one complete enumeration of a kind proves.
type Listing uint8

const (
	// ListBestEffort is a listing that may skip a root that existed
	// throughout it (offset paging), so an unseen root is confirmed with
	// Root before it retires. It is the zero value, the safe one.
	ListBestEffort Listing = iota
	// ListConsistent is a listing naming every root that existed throughout
	// it, so a root it leaves out is gone.
	ListConsistent
)

// Serves reports whether the instance serves k.
func (c *Capabilities) Serves(k media.Kind) bool {
	_, ok := c.Kinds[k]
	return ok
}

// Served are the kinds the instance serves, Episode before Movie.
func (c *Capabilities) Served() []media.Kind {
	return c.kinds(func(KindCapabilities) bool { return true })
}

// CursorKinds are the served kinds a change cursor covers, Episode before
// Movie; a cursor read from the source is a checkpoint of these alone.
func (c *Capabilities) CursorKinds() []media.Kind {
	return c.kinds(func(k KindCapabilities) bool { return k.Changes })
}

func (c *Capabilities) kinds(keep func(KindCapabilities) bool) []media.Kind {
	var out []media.Kind
	for _, k := range []media.Kind{media.Episode, media.Movie} {
		if kc, ok := c.Kinds[k]; ok && keep(kc) {
			out = append(out, k)
		}
	}
	return out
}

func (c *Capabilities) clone() Capabilities {
	out := *c
	out.Kinds = maps.Clone(c.Kinds)
	return out
}
