package mediasource

import (
	"errors"
	"fmt"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

// Cause is why a source call failed.
type Cause uint8

// The causes; the zero Cause is unset.
const (
	Unreachable Cause = iota + 1
	Unauthorized
	NotFound
	Protocol
	Unsupported
	UnknownSource
	// Expired is a cursor the source no longer serves; a whole pass replaces it.
	Expired
	// Shrunk is a source that suddenly lists less than half of its titles.
	Shrunk
)

var causeNames = [...]string{
	Unreachable:   "unreachable",
	Unauthorized:  "unauthorized",
	NotFound:      "not_found",
	Protocol:      "protocol",
	Unsupported:   "unsupported",
	UnknownSource: "unknown_source",
	Expired:       "expired",
	Shrunk:        "shrunk",
}

// String is the snake_case value name; an undefined value is cause(<n>).
func (c Cause) String() string {
	if c == 0 || int(c) >= len(causeNames) {
		return fmt.Sprintf("cause(%d)", uint8(c))
	}
	return causeNames[c]
}

// SourceError is every failure of a source call. Op is the method name,
// for callers that read the error with errors.As; no line shows it. Err is
// for the log; Detail is the short neutral sentence the adapter writes when
// it classifies, the only part of the failure PublicText shows, so it names
// no application, route or credential type.
type SourceError struct {
	Err    error
	Source media.SourceID
	Op     string
	Detail string
	// RetryAt is, for Unauthorized, when the key is sent again; zero when somebody has to
	// save or test it.
	RetryAt time.Time
	Cause   Cause
	// Denied says, for Unauthorized, that this call was denied (403), which tells nothing
	// about the key.
	Denied bool
}

// KeyRefused reports whether the source refused subflux's key.
func (e *SourceError) KeyRefused() bool { return e.Cause == Unauthorized && !e.Denied }

func (e *SourceError) Error() string { return e.Said().String() }

// Said is "source <id> <cause's words>: <Err's line>", such as "source sonarr
// is unreachable: HTTP 503", leaving out an unset Err and leading "a media
// source" when Source is unset; Source is a configured id.
func (e *SourceError) Said() errtext.Said {
	lead := "a media source"
	if e.Source != "" {
		lead = "source " + string(e.Source)
	}
	if e.Err == nil {
		return errtext.Say("%s %s", errtext.Own(lead), errtext.Own(causeWords(e.Cause)))
	}
	return errtext.Say("%s %s: %w", errtext.Own(lead), errtext.Own(causeWords(e.Cause)), e.Err)
}

// Unwrap returns Err, so errors.Is and httpclient.IsTransient see the cause.
func (e *SourceError) Unwrap() error { return e.Err }

// PublicText is err as job causes and settings field errors show
// it. A *SourceError is "<source> <cause in words>: <Detail>", or the line
// of the core's own refusal it carries (an aliased path, an unserved
// setting, an unplaceable order), and never its Err's text, which can be an
// application's; any other error is errtext.Line.
func PublicText(err error) errtext.Said {
	se, ok := errors.AsType[*SourceError](err)
	if !ok {
		return errtext.Say("%w", err)
	}
	subject := errtext.Own("the source")
	if se.Source != "" {
		subject = errtext.Own(string(se.Source))
	}
	if ae, ok := errors.AsType[*AliasedPathError](se); ok {
		return errtext.Say("%s reports a file under path_mappings[%d]'s to, which no from matches, so it would alias a mapped path: map that folder too or remove the overlap", subject, ae.Mapping)
	}
	if ue, ok := errors.AsType[*UnservedSettingError](se); ok {
		return ue.Text
	}
	if oe, ok := errors.AsType[*OrderUnavailableError](se); ok {
		return errtext.Say("%s lists a root in another episode order, and the episode list that places it cannot be read now: %w", subject, oe.Err)
	}
	line := subject.String() + " " + causeWords(se.Cause)
	if se.Detail != "" {
		line += ": " + se.Detail
	}
	return errtext.Say("%s", errtext.Own(line))
}

// causeWords is c as the predicate of a sentence about the source.
func causeWords(c Cause) string {
	switch c {
	case Unauthorized:
		return "refused subflux's credentials"
	case NotFound:
		return "does not answer at this address (a 404, or a web page): check the address in its settings"
	case Protocol:
		return "answered something subflux cannot read"
	case Unsupported:
		return "does not serve this request"
	case UnknownSource:
		return "is not a configured source"
	case Expired:
		return "no longer serves the change position subflux holds"
	case Shrunk:
		return "suddenly lists less than half of its titles"
	case Unreachable:
	}
	return "cannot be reached"
}

// AliasedPathError is a reported path that lies under a mapping's To while
// matching no From, so serving it would alias a mapped path; Mapping is that
// mapping's position in its entry's path_mappings. Its text names neither
// path.
type AliasedPathError struct {
	Path, To string
	Mapping  int
}

func (e *AliasedPathError) Error() string { return e.Said().String() }

// Said names the mapping by its position.
func (e *AliasedPathError) Said() errtext.Said {
	return errtext.Say("lies under path_mappings[%d]'s to, which no from matches, so it would alias a mapped path", e.Mapping)
}

// OrderUnavailableError is a series root whose catalogue cannot place its
// order now; Err is the join's error, which wraps ErrOrderUnavailable and
// whose Line is the reason. A join sets Scheme and Title to the root's, the
// title as Root bounds it, for the source condition only; a root read back
// from the store leaves both zero, since StoredConditions.Preserved carries
// them.
type OrderUnavailableError struct {
	Err    error
	Title  string
	Scheme media.Scheme
}

func (e *OrderUnavailableError) Error() string { return e.Said().String() }

// Said names no root: its id and title are the server's text.
func (e *OrderUnavailableError) Said() errtext.Said {
	return errtext.Say("the episode order of a root cannot be read now: %w", e.Err)
}

// Unwrap returns Err, so errors.Is sees ErrOrderUnavailable.
func (e *OrderUnavailableError) Unwrap() error { return e.Err }

// ErrRescanOutcomeUnknown wraps a Rescan the source may have run; the caller
// never sends it again.
var ErrRescanOutcomeUnknown = errtext.New("rescan outcome unknown")

// UnservedSettingError is a saved setting the source's capabilities no
// longer serve, so the Set does not read the source rather than read it
// against the user's setting. Text is the refusal's line, as job causes show it.
type UnservedSettingError struct{ Text errtext.Said }

func (e *UnservedSettingError) Error() string { return e.Text.String() }

// Said is Text.
func (e *UnservedSettingError) Said() errtext.Said { return e.Text }
