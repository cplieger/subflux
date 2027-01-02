// Package provider is the boundary between subflux and the subtitle sites it
// searches. An adapter sees only its Client, whose one HTTP path pins every
// request to the entry's Hosts, retries a GET or HEAD on a transient failure
// only, and classifies every non-2xx answer into a *Failure; Build wraps the
// adapter so every error leaving it is a redacted *Failure and every answer is
// bounded before the engine ranks it or makes a handle.
package provider

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/cplieger/go/core/textsafe"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/rank"
)

// ProviderID names one provider in settings, state and the wire.
type ProviderID string //nolint:revive // provider.ID would read as a provider's own id field

// Entry is one row of the provider table.
type Entry struct {
	Languages language.ProviderMap
	// Quirk, nil for none, sees each non-2xx answer with at most 4 KiB of its
	// body and returns a *Failure, or nil for the default classification.
	Quirk func(*http.Response, []byte) error
	New   func(Client, Account) Adapter
	// Data, nil for none, takes the engine's report for data the entry
	// downloads: the entry calls report with whether that data is failing and
	// its last good refresh, zero when none, at once and when each refresh of
	// it ends, and a later Data call replaces the earlier report.
	Data func(report func(failing bool, refreshed time.Time))
	ID   ProviderID
	// Summary is one English line of 1 to 120 bytes on what the provider
	// covers and whether it needs an account.
	Summary string
	// UserAgent, "" for subflux's own, replaces it on every request of an
	// Exception; Build refuses it on any other entry.
	UserAgent string
	// Hosts is every host name the adapter may reach, exact names only.
	Hosts []string
	// Credit is the credit line and link the provider's terms ask for
	// wherever its results show, the zero Credit for none.
	Credit Credit
	// Schemes, nil for any and never empty, are the numbering schemes every
	// episode query of the provider sends numbers in; search asks it for no
	// episode numbered in another. A provider with a query sending no number,
	// or whose queries take different schemes, leaves it nil and gates each
	// query in its adapter: a query sending numbers runs only in its schemes.
	Schemes []media.Scheme
	// Kinds, nil for every kind and never empty, are the media kinds the
	// provider searches; search asks it for no other.
	Kinds []media.Kind
	// Exception marks a scraping adapter the user named, which the Client
	// holds to robots.txt, 4 requests a call on the wire and an hour's
	// back-off of every op on a 403, 429 or 503, and the engine to 10 s
	// between Automatic calls.
	Exception bool
	// Login is what a person needs at the provider.
	Login Login
	// Options marks a provider that reads Account.Options.
	Options bool
}

// Credit is a provider's credit: Text one line of 1 to 120 bytes, URL an
// absolute https URL; search.New refuses any other non-zero Credit.
type Credit struct{ Text, URL string }

// Adapter is what Build returns. Search returns every candidate it read; when
// a later page failed it returns them with that page's *Failure, so the funnel
// observes the failure and no no-result evidence is booked from a partial
// answer.
type Adapter interface {
	Search(ctx context.Context, q Query) ([]Candidate, error)
	Fetch(ctx context.Context, ref Ref) ([]byte, error)
}

// Tester is implemented by a credentialed adapter: the cheapest call that
// proves its credential.
type Tester interface {
	Test(ctx context.Context) error
}

// Closer is implemented by an adapter whose calls start goroutines that
// outlive them, such as a cache's shared fetch, and by every adapter Build
// returns. Its owner calls Close once it makes no more calls; Close ends
// those goroutines and waits for them, or for ctx's end, whose error it
// returns.
type Closer interface {
	Close(ctx context.Context) error
}

// Allowance is how many of Of downloads a site still gives until Until, the
// zero value while it has not said.
type Allowance struct {
	Until    time.Time
	Left, Of int
}

// Rationed is implemented by an adapter whose site says what it still gives,
// and by every adapter Build returns.
type Rationed interface {
	Allowance() Allowance
}

// Query is built once per run. For an episode External holds the series'
// ids; Year is the root's (0 unknown); Titles are the root's title then its
// alternative titles; Langs are this provider's tags from the query union;
// OSHash is the video's OpenSubtitles hash, zero when unknown; Video is the
// video's release name, else its file's base name less its extension, "" when
// neither is known. EpisodeTitle is the first item's episode title as its
// source lists it, "" when unknown or for a film.
type Query struct {
	Video        string
	EpisodeTitle string
	Titles       []string
	Langs        []language.Tag
	External     media.ExternalIDs
	OSHash       uint64
	Numbering    media.Numbering
	Year         int
	Absolute     int
	Kind         media.Kind
	// Foreign says that Numbering is of another order than its scheme's own, which lacks the
	// episode: there it can be another one's number.
	Foreign bool
	// Identifying is the scheme whose id in External identifies the root; a
	// site taking several ids tries that one first (IDOrder).
	Identifying media.Scheme
	// More, when set, becomes true when the site has more than the answer holds.
	More *bool
}

// HadMore says whether the site has more than the answer holds. One yes of a search stands.
func (q *Query) HadMore(more bool) {
	if more && q.More != nil {
		*q.More = true
	}
}

// IDOrder is each of schemes whose id q.External holds, q.Identifying first
// when it is among them, then the others in the order given: the order a site
// taking several ids is asked in.
func IDOrder(q *Query, schemes ...media.Scheme) []media.Scheme {
	var out []media.Scheme
	if _, ok := q.External.Of(q.Identifying); ok && slices.Contains(schemes, q.Identifying) {
		out = append(out, q.Identifying)
	}
	for _, s := range schemes {
		if _, ok := q.External.Of(s); ok && s != q.Identifying {
			out = append(out, s)
		}
	}
	return out
}

// Candidate is one result. Title is the site's name for the media it filed
// the file under and Year its year, whatever matched ("" and 0 when the site
// gives none); Covers is the numbering the provider claims, each place in the
// scheme it names, nil for none; search counts a place only in the item's
// own scheme. An adapter sets Covers with MatchedBy ID only when a published
// mapping placed the file on those episodes, or with Placed only when the
// site's own episode list, matched by the queried episode's title, placed
// it, since search then reads them instead of the name.
type Candidate struct {
	Ref     Ref
	Lang    language.Tag
	Release string
	// File is the site's own name of the file, "" when it gives none beside
	// Release; search reads from it which disc of a film the file is for.
	File   string
	Title  string
	Covers []media.Numbering
	Year   int
	FPS    float64
	Flags  language.Flags
	// MatchedBy is how the provider matched the query.
	MatchedBy rank.MatchedBy
	// MatchedID is the scheme of the query's id that matched when MatchedBy
	// is ID. A match on another than Query.Identifying is accepted
	// automatically only when Title matches the media.
	MatchedID media.Scheme
	Placed    bool
	// Unconfirmed marks a file found for the query's media that the adapter
	// cannot place on its episode; search offers it for manual search only.
	Unconfirmed bool
	// Part marks one of several files the site keeps as one subtitle.
	Part bool
	// MachineTranslated: the provider says a machine or an AI made it.
	MachineTranslated bool
}

// Ref is the adapter's own token for one download. It is held server-side
// and resolves only on the adapter's Hosts. The history and its backups keep it,
// so it has nothing of the login in it, which Fetch adds.
type Ref struct{ token string }

// NewRef wraps an adapter's token.
func NewRef(token string) Ref { return Ref{token: token} }

// Token is the adapter's token.
func (r Ref) Token() string { return r.token }

// MaxBody is the ceiling on every body the Client reads.
const MaxBody = 10 << 20

// The wrapper's answer bounds: candidates past MaxAnswer are dropped, a
// candidate whose Ref token is empty or over MaxRefToken bytes or with more
// than MaxCovers entries is dropped whole, and Release and Title are
// sanitized to one line of at most MaxText bytes.
const (
	MaxAnswer   = 500
	MaxRefToken = 1 << 10
	MaxText     = 512
	MaxCovers   = 64
)

// BoundText is s as the answer bounds keep a Release or Title: one line of
// at most MaxText bytes; cut reports that s changed.
func BoundText(s string) (text string, cut bool) {
	return textsafe.SanitizeSingleLineCapped(s, MaxText, "")
}

// maxSkipCause bounds a Skipped's Cause.
const maxSkipCause = 120

// Skipped is Search's error when the adapter sends no request because the
// query lacks what it searches by. Cause is one English line naming what it
// lacks. The wrapper passes it through when no request was sent and makes it
// Permanent otherwise.
type Skipped struct{ Cause errtext.Said } //nolint:errname // a search not sent, not a fault

func (s *Skipped) Error() string { return s.Said().String() }

// Said is Cause after "the search was skipped: ".
func (s *Skipped) Said() errtext.Said { return errtext.Say("the search was skipped: %s", s.Cause) }
