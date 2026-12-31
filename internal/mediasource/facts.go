// Package mediasource is what subflux learns from its media sources: the
// facts a source reports about its series and movies, its change cursor, and
// the errors every source call answers with. Each app is one adapter under
// this package; nothing here names one.
package mediasource

import (
	"log/slog"
	"maps"

	"github.com/cplieger/subflux/internal/enumtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
)

// NativeID is a source's own id for a root or item: 1 to 64 bytes of
// [A-Za-z0-9._:-], each adapter choosing one encoding for all its ids. It
// is never identity; media.Key is.
type NativeID string

// LogValue is a fixed marker, never id: a source chooses its ids and can
// echo anything in one, its credential included, so no log line prints
// one. errtext refuses a NativeID operand as a string for the same reason.
func (NativeID) LogValue() slog.Value { return slog.StringValue("[native id]") }

// NativeRef names a root in its source.
type NativeRef struct {
	ID   NativeID
	Kind media.Kind
}

// TagRef is a source's own id for one of its tags.
type TagRef NativeID

// Root is a series or a movie as its source reports it.
type Root struct {
	// Evidence is the root's evidence from its scheme's catalogue, nil when
	// none.
	Evidence *RootEvidence
	// Outcome is the Set's own: how it read the root.
	Outcome   Outcome
	AltTitles []string
	// Labels is the Set's own: the labels of the tags its items carry, as
	// language.Label writes them, sorted.
	Labels []string
	Title  string
	// Link is the root's page in the source's web UI, under public_url, else
	// url: an absolute http or https URL, or "".
	Link string
	// Language is the series' metadata language, zero when the source reports
	// none; the catalogue's join asks in it.
	Language language.Tag
	Order    Order
	Native   NativeRef
	External media.ExternalIDs
	// FirstShown is the day the series was first shown, or the movie first came out
	// anywhere, "2002-12-20", and "" when the source does not know it.
	FirstShown string
	// Year is the series' or movie's year, 0 when the source gives none.
	Year int
	// Scheme is the external id scheme the source identifies this root by,
	// the metadata it manages the root under; External holds a valid id for
	// it. An app that still names the scheme but lost the id declares None.
	Scheme media.Scheme
	// Unidentified says why Scheme is None, in the adapter's own knowledge:
	// ReasonNoID or ReasonSchemeUnknown. The Set refuses Scheme None with
	// Unidentified empty, and Unidentified set under another Scheme.
	Unidentified Reason
}

// Outcome is how the Set read a root; the zero Outcome is a reading. A
// preserved root's catalogue cannot place its order now, so its items
// carry no Numbering and no reason and are no reading: the store keeps
// what it holds under the root, unchanged, until a join answers.
type Outcome struct {
	// Cause is the source error a preserved root the Set yields reports,
	// Unauthorized for a refused catalogue token, else Unreachable, wrapping
	// an OrderUnavailableError; on a root read back from the store, the
	// stored class over ErrOrderUnavailable, with no source, operation or
	// reason line.
	Cause     *SourceError
	Preserved bool
	// Excluded is a root whose join could not answer and whose every item
	// is excluded: the store keeps what it holds under it as for a
	// preserved root but marks nothing, since nothing automatic waits on
	// its order. A root read back from the store never carries it.
	Excluded bool
}

// Order is the order a source lists a series' episodes in; a movie's is
// the zero Order and is never read.
type Order struct {
	// ID is the adapter's opaque code for the order, "" when the source
	// names none; Label is the source's display label, "" when none.
	ID, Label string
	// Catalogue names the order in Root.Scheme's catalogue, in the
	// catalogue's own vocabulary (a TVDB season type); "" when KeyOrder is
	// true or the adapter cannot name it.
	Catalogue string
	// KeyOrder means the numbers are in Root.Scheme's key order.
	KeyOrder bool
}

// Reason says why an item has zero Numbering.
type Reason uint8

const (
	// ReasonNone means the item is keyed, or the store decides.
	ReasonNone Reason = iota
	// ReasonNoID means the app gives no id subflux keys by.
	ReasonNoID
	// ReasonSchemeUnknown means the app gives ids but not whose numbers it uses.
	ReasonSchemeUnknown
	// ReasonNoNumber means the episode is listed with no season or episode.
	ReasonNoNumber
	// ReasonOrderUnknown means no catalogue can place the series' order.
	ReasonOrderUnknown
	// ReasonNotInCatalogue means the catalogue knows the order but cannot place
	// this episode.
	ReasonNotInCatalogue
	// ReasonConflict means another root of the source claims the same
	// identifying id; the store alone sets it, before every other reason.
	ReasonConflict
	// ReasonDuplicate means the source gives another episode of the series the
	// same number; the store alone sets it.
	ReasonDuplicate
	// ReasonSourcesDisagree means another source calls the item's file another
	// episode or movie; the store alone sets it.
	ReasonSourcesDisagree
)

var reasonNames = []string{
	ReasonNone: "none", ReasonNoID: "no_id", ReasonSchemeUnknown: "scheme_unknown", ReasonNoNumber: "no_number", ReasonOrderUnknown: "order_unknown",
	ReasonNotInCatalogue: "not_in_catalogue", ReasonConflict: "conflict", ReasonDuplicate: "duplicate",
	ReasonSourcesDisagree: "sources_disagree",
}

// MarshalText is the reason's snake_case word.
func (r Reason) MarshalText() ([]byte, error) { return enumtext.Marshal(reasonNames, "reason", r) }

// UnmarshalText reads MarshalText's words and refuses every other text.
func (r *Reason) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(reasonNames, "reason", b, r)
}

// Values lists the words MarshalText writes.
func (Reason) Values() []string { return enumtext.Values(reasonNames) }

// Item is one episode or movie of a Root, whose kind it shares.
type Item struct {
	// AudioLangs are the file's audio tracks, in track order.
	AudioLangs []language.Tag
	Tags       []TagRef
	Native     NativeID
	// Variant is the app's own stable id for this file of the native item,
	// "" when the app has none; Native and Variant are unique within a root.
	Variant NativeID
	// Title is the app's text, kept for display even when TitleUnknown.
	Title string
	// AirDate is YYYY-MM-DD as the source lists it; "" while unaired.
	AirDate   string
	VideoPath string
	// ReleaseName is the release name the file was imported under, "" when
	// the source has none.
	ReleaseName  string
	OriginalLang language.Tag
	External     media.ExternalIDs
	// Numbering is the key's, in Root.Scheme's key order; the Set sets it,
	// overwriting any adapter's value.
	Numbering media.Numbering
	// SeriesNumbering is the episode's place in Root.Order as the source
	// lists it; its Scheme is Root.Scheme.
	SeriesNumbering media.Numbering
	// SchemeEpisodeID is the episode's own id in Root.Scheme when the source
	// gives it, else 0.
	SchemeEpisodeID uint64
	// Absolute is the key order's absolute number, 0 when none: the
	// source's own under the key order, the catalogue's under any other.
	Absolute int
	// Unidentified is why the item has no key: the Set's reason for zero
	// Numbering, or on an item read back the store's (ReasonConflict,
	// ReasonDuplicate, ReasonSourcesDisagree).
	Unidentified Reason
	// TitleUnknown marks a title the source uses as a placeholder for none,
	// which the join reads as missing.
	TitleUnknown bool
	// Unplaced marks an episode listed with no season or episode number at
	// all, as zero is a legal season and number.
	Unplaced bool
	// Excluded is set by the Set alone, from the source's exclude tags.
	Excluded bool
	// Waits is set by the store alone, on an item read back: the source shows it
	// otherwise than when it was placed, and nobody can read its root's order now.
	Waits bool
}

// Change names a root whose items may have changed, a deletion included.
type Change struct{ Root NativeRef }

// Hint is one Watch report: Root names a root whose items may have
// changed, a deletion included, or Gap says the stream lost events and
// names no root. Exactly one of them is set.
type Hint struct {
	Root *NativeRef
	Gap  bool
}

// Capabilities split what a source instance can do from what it can do for
// one kind, since one app can rescan films and not series.
type Capabilities struct {
	// Kinds are the kinds the instance serves, each with its own abilities.
	Kinds map[media.Kind]KindCapabilities
	// Events is the instance pushing its changes through Watch.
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
