package mediasource

import (
	"fmt"
	"slices"
	"strings"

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
)

var causeNames = [...]string{
	Unreachable:   "unreachable",
	Unauthorized:  "unauthorized",
	NotFound:      "not_found",
	Protocol:      "protocol",
	Unsupported:   "unsupported",
	UnknownSource: "unknown_source",
	Expired:       "expired",
}

// String is the snake_case value name, the spelling api's error codes and the
// source alert's text use; an undefined value is cause(<n>).
func (c Cause) String() string {
	if c == 0 || int(c) >= len(causeNames) {
		return fmt.Sprintf("cause(%d)", uint8(c))
	}
	return causeNames[c]
}

// SourceError is every failure of a source call. Op is the method name.
type SourceError struct {
	Err    error
	Source media.SourceID
	Op     string
	Cause  Cause
}

func (e *SourceError) Error() string { return e.Said().String() }

// Said is "source <id> <op>: <cause>: <Err's line>", leaving out an unset
// Source, Op or Err; Source is a configured id and Op a method name.
func (e *SourceError) Said() errtext.Said {
	lead := strings.Join(slices.DeleteFunc([]string{"source", string(e.Source), e.Op}, func(s string) bool { return s == "" }), " ")
	if e.Err == nil {
		return errtext.Say("%s: %s", errtext.Own(lead), errtext.Own(e.Cause.String()))
	}
	return errtext.Say("%s: %s: %w", errtext.Own(lead), errtext.Own(e.Cause.String()), e.Err)
}

// Unwrap returns Err, so errors.Is and httpclient.IsTransient see the cause.
func (e *SourceError) Unwrap() error { return e.Err }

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

// OrderUnavailableError is series root Root whose catalogue cannot place
// its order now; Err is the join's error, which wraps ErrOrderUnavailable
// and whose Line is the reason.
type OrderUnavailableError struct {
	Err  error
	Root NativeID
}

func (e *OrderUnavailableError) Error() string { return e.Said().String() }

// Said names the root by its id, never its title, the server's text.
func (e *OrderUnavailableError) Said() errtext.Said {
	return errtext.Say("the episode order of root %s cannot be read now: %w", e.Root.Shown(), e.Err)
}

// Unwrap returns Err, so errors.Is sees ErrOrderUnavailable.
func (e *OrderUnavailableError) Unwrap() error { return e.Err }

// ErrRescanOutcomeUnknown wraps a Rescan the source may have run; the caller
// never sends it again.
var ErrRescanOutcomeUnknown = errtext.New("rescan outcome unknown")

// UnservedSettingError is a saved setting the source's capabilities no
// longer serve, so the Set does not read the source rather than read it
// against the user's setting. Text is the source:<id> alert's line.
type UnservedSettingError struct{ Text errtext.Said }

func (e *UnservedSettingError) Error() string { return e.Text.String() }

// Said is Text.
func (e *UnservedSettingError) Said() errtext.Said { return e.Text }
