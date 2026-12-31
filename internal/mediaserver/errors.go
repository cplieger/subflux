package mediaserver

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// Cause is why a media-server call failed, as the core words it.
type Cause int

// The causes. An adapter sets the ones its library's errors give, and
// CauseChanged and CauseNotFound from its own reads; the Set sets its own
// (setup, no folder, no match, ambiguous, uncertain, roots unknown,
// deadline, closed).
const (
	CauseOther Cause = iota
	CauseUnreachable
	CauseStatus
	CauseUnknownAnswer
	CauseChanged
	CauseSetup
	CauseNoFolder
	CauseNoMatch
	CauseAmbiguous
	CauseUncertain
	CauseRootsUnknown
	CauseConfig
	CauseDeadline
	CauseClosed
	CauseNotFound
	causeNotSent // the server has refused the key before
)

// ServerError is a media-server call's failure as the core shows it. Its
// text is built from its own fields only, never from the wrapped error, so
// no byte a server or a library wrote reaches a log, a condition or an answer.
type ServerError struct {
	err error // the adapter's error, for errors.As and IsTransient only
	// Server is the entry id and Op the call ("refresh", "folder read",
	// "labels", "setup", "connection test"); the Set fills both.
	Server string
	Op     string
	// Name is the name a CauseNotFound search last asked for, taken from
	// subflux's own path; "" when no name could be searched.
	Name string
	// Folders are the numbers, counted from 1 in the order the server listed
	// its video library folders, of the ones an ambiguous or uncertain
	// mapping names: a reported path is the server's text, so no error
	// carries one.
	Folders []int
	// Local are subflux's own folders the text names: an ambiguous unit, or
	// the units tied for one folder; the roots an uncertain mapping found
	// empty; the root a CauseRootsUnknown could not read.
	Local []string
	Cause Cause
	// Code is the HTTP status for CauseStatus, 0 otherwise.
	Code int
	// Answered is true when the server sent an answer (any status or body),
	// false for a transport failure, a deadline or no request sent.
	Answered bool
	// denied says that the server took the key for another call a moment ago.
	denied bool
}

var _ errtext.Sentence = (*ServerError)(nil)

// Classified is err as an adapter classified it from its library's error
// type, with Server and Op left for the Set to fill.
func Classified(cause Cause, code int, answered bool, err error) error {
	return &ServerError{Cause: cause, Code: code, Answered: answered, err: err}
}

// IsAmbiguous reports whether err is a mapping that matched a video, or the
// whole server, to more than one place, which only path_mappings settles.
func IsAmbiguous(err error) bool {
	e, ok := errors.AsType[*ServerError](err)
	return ok && (e.Cause == CauseAmbiguous || e.Cause == CauseUncertain)
}

func (e *ServerError) Error() string { return e.Said().String() }

func (e *ServerError) Unwrap() error { return e.err }

// KeyRefused reports whether the server refused subflux's key. A 403 denies one call.
func (e *ServerError) KeyRefused() bool {
	return e.Cause == CauseStatus && e.Code == http.StatusUnauthorized && !e.denied
}

// denied is err of a call after one that the server took the key for.
func denied(err error) error {
	se, ok := errors.AsType[*ServerError](err)
	if !ok {
		return err
	}
	out := *se
	out.denied = true
	return &out
}

// Said is "media server <id>: <op> failed: <reason>", or the reason alone
// before the Set filled Server.
func (e *ServerError) Said() errtext.Said {
	if e.Server == "" {
		return e.reason()
	}
	return errtext.Say("media server %s: %s failed: %s", errtext.Own(e.Server), errtext.Own(e.Op), e.reason())
}

// IsTransient is true for a deadline, roots not known yet and a replaced
// Set, and for a status httpclient retries (408, 429 and most 5xx), else
// the wrapped error's verdict, so a library that leaves 429 to a rate-limit
// option still has it retried and a 404 its library calls transient on a
// read stays so. httpclient.IsTransient reaches it only through a chain
// holding no context error, so a cause the Set decides itself wraps none.
func (e *ServerError) IsTransient() bool {
	switch e.Cause {
	case CauseDeadline, CauseRootsUnknown, CauseClosed:
		return true
	case CauseStatus:
		return httpclient.IsRetryableStatus(e.Code) || httpclient.IsTransient(e.err)
	default:
		return httpclient.IsTransient(e.err)
	}
}

// fixedReasons are the texts of the causes that name nothing.
var fixedReasons = map[Cause]errtext.Said{
	CauseUnreachable:   errtext.Say("the server could not be reached"),
	CauseUnknownAnswer: errtext.Say("the server's answer could not be used"),
	CauseChanged:       errtext.Say("the server's answer changed while it was read"),
	CauseSetup:         errtext.Say("its settings could not be used"),
	CauseNoFolder:      errtext.Say("the server reports no library folder subflux can use"),
	CauseConfig:        errtext.Say("subflux refused the request before sending it"),
	CauseDeadline:      errtext.Say("the server did not answer in time"),
	CauseClosed:        errtext.Say("the server set was replaced; retrying"),
}

// reason is the cause's own text.
func (e *ServerError) reason() errtext.Said {
	if said, ok := fixedReasons[e.Cause]; ok {
		return said
	}
	switch e.Cause {
	case causeNotSent:
		return errtext.Say("%w", e.err)
	case CauseStatus:
		if text := http.StatusText(e.Code); text != "" {
			return errtext.Say("the server answered %d %s", e.Code, errtext.Own(text))
		}
		return errtext.Say("the server answered %d", e.Code)
	case CauseNoMatch:
		return errtext.Say("none of subflux's folders match a library on %s; set path_mappings", errtext.Own(e.Server))
	case CauseAmbiguous:
		return e.ambiguous()
	case CauseUncertain:
		return e.uncertain()
	case CauseRootsUnknown:
		if len(e.Local) > 0 {
			return errtext.Say("subflux cannot read its folder %s", errtext.Own(e.Local[0]))
		}
		return errtext.Say("subflux does not know its own folders yet")
	case CauseNotFound:
		if e.Name == "" {
			return errtext.Say("found no item at this path")
		}
		return errtext.Say("found no item named %s at this path", errtext.Own(e.Name))
	default:
		return errtext.Say("the request failed")
	}
}

// ambiguous words a tie: one unit matching several folders equally, or
// several units matching one folder equally.
func (e *ServerError) ambiguous() errtext.Said {
	if len(e.Folders) > 1 {
		return errtext.Say("%s of %s's library folders, %s, match subflux's folder %s; set path_mappings for this server",
			errtext.Own(count(len(e.Folders))), errtext.Own(e.Server), errtext.Own(listed(e.Folders)), errtext.Own(first(e.Local)))
	}
	every := "both"
	if len(e.Local) > 2 {
		every = "all"
	}
	return errtext.Say("subflux's folders %s %s match %s's library folder %s; set path_mappings for this server",
		errtext.Own(and(e.Local)), errtext.Own(every), errtext.Own(e.Server), errtext.Own(listed(e.Folders)))
}

// uncertain words server folders no pair accounts for, adding the roots
// that held no folder, since an offline mount reads as an empty folder.
func (e *ServerError) uncertain() errtext.Said {
	said := errtext.Say("%s has library folders subflux cannot match to its own (%s); set path_mappings for this server",
		errtext.Own(e.Server), errtext.Own(listed(e.Folders)))
	switch {
	case len(e.Local) == 1:
		return errtext.Say("%s; subflux's folder %s holds no folders; if it is a mount that is offline, it clears once the mount is back", said, errtext.Own(e.Local[0]))
	case len(e.Local) > 1:
		return errtext.Say("%s; subflux's folders %s hold no folders; if one is a mount that is offline, it clears once the mount is back", said, errtext.Own(and(e.Local)))
	}
	return said
}

// listed names folder numbers as "number 2 among its video library
// folders" or "numbers 1 and 3 among its video library folders".
func listed(nums []int) string {
	names := make([]string, len(nums))
	for i, n := range nums {
		names[i] = strconv.Itoa(n)
	}
	if len(names) == 1 {
		return "number " + names[0] + " among its video library folders"
	}
	return "numbers " + and(names) + " among its video library folders"
}

// and joins names as "a", "a and b", or "a, b and c".
func and(names []string) string {
	if len(names) < 2 {
		return first(names)
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func first(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// count is n as the ambiguity text's leading word.
func count(n int) string {
	switch n {
	case 2:
		return "two"
	case 3:
		return "three"
	}
	return "several"
}
