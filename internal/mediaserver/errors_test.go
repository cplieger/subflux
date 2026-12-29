package mediaserver_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediaserver"
)

// libError stands for a library's error type: its text carries what a
// server or proxy wrote, and it says whether a retry may help.
type libError struct{ transient bool }

func (*libError) Error() string {
	return "GET http://media.local:32400/library/sections/1/all?file=%2Fm%2Fa.mkv&X-Plex-Token=SECRET-SENTINEL: 401 SECRET-SENTINEL"
}
func (e *libError) IsTransient() bool { return e.transient }

func TestServerErrorText(t *testing.T) {
	lib := &libError{}
	srv := func(e mediaserver.ServerError) *mediaserver.ServerError {
		e.Server, e.Op = "living-room", "refresh"
		return &e
	}
	classified := func(cause mediaserver.Cause, code int) *mediaserver.ServerError {
		var e *mediaserver.ServerError
		errors.As(mediaserver.Classified(cause, code, true, lib), &e)
		e.Server, e.Op = "living-room", "refresh"
		return e
	}
	const at = "media server living-room: refresh failed: "
	cases := []struct {
		err  *mediaserver.ServerError
		name string
		want string
	}{
		{name: "unreachable", err: classified(mediaserver.CauseUnreachable, 0), want: "the server could not be reached"},
		{name: "status", err: classified(mediaserver.CauseStatus, 503), want: "the server answered 503 Service Unavailable"},
		{name: "status with no text", err: classified(mediaserver.CauseStatus, 599), want: "the server answered 599"},
		{name: "unknown answer", err: classified(mediaserver.CauseUnknownAnswer, 0), want: "the server's answer could not be used"},
		{name: "no folder", err: srv(mediaserver.ServerError{Cause: mediaserver.CauseNoFolder}), want: "the server reports no library folder subflux can use"},
		{name: "changed", err: classified(mediaserver.CauseChanged, 0), want: "the server's answer changed while it was read"},
		{name: "setup", err: srv(mediaserver.ServerError{Cause: mediaserver.CauseSetup}), want: "its settings could not be used"},
		{name: "no match", err: srv(mediaserver.ServerError{Cause: mediaserver.CauseNoMatch}), want: "none of subflux's folders match a library on living-room; set path_mappings"},
		{
			name: "ambiguous folders",
			err:  srv(mediaserver.ServerError{Cause: mediaserver.CauseAmbiguous, Folders: []int{1, 3}, Local: []string{"/a/Movies"}}),
			want: "two of living-room's library folders, numbers 1 and 3 among its video library folders, match subflux's folder /a/Movies; set path_mappings for this server",
		},
		{
			name: "ambiguous three folders",
			err:  srv(mediaserver.ServerError{Cause: mediaserver.CauseAmbiguous, Folders: []int{2, 4, 5}, Local: []string{"/a/M"}}),
			want: "three of living-room's library folders, numbers 2, 4 and 5 among its video library folders, match subflux's folder /a/M; set path_mappings for this server",
		},
		{
			name: "ambiguous units",
			err:  srv(mediaserver.ServerError{Cause: mediaserver.CauseAmbiguous, Folders: []int{2}, Local: []string{"/a/Movies", "/b/Movies"}}),
			want: "subflux's folders /a/Movies and /b/Movies both match living-room's library folder number 2 among its video library folders; set path_mappings for this server",
		},
		{
			name: "ambiguous three units",
			err:  srv(mediaserver.ServerError{Cause: mediaserver.CauseAmbiguous, Folders: []int{7}, Local: []string{"/a/M", "/b/M", "/c/M"}}),
			want: "subflux's folders /a/M, /b/M and /c/M all match living-room's library folder number 7 among its video library folders; set path_mappings for this server",
		},
		{
			name: "uncertain",
			err:  srv(mediaserver.ServerError{Cause: mediaserver.CauseUncertain, Folders: []int{3, 4}}),
			want: "living-room has library folders subflux cannot match to its own (numbers 3 and 4 among its video library folders); set path_mappings for this server",
		},
		{
			name: "uncertain with an empty root",
			err:  srv(mediaserver.ServerError{Cause: mediaserver.CauseUncertain, Folders: []int{2}, Local: []string{"/b"}}),
			want: "living-room has library folders subflux cannot match to its own (number 2 among its video library folders); set path_mappings for this server; " +
				"subflux's folder /b holds no folders; if it is a mount that is offline, it clears once the mount is back",
		},
		{
			name: "uncertain with empty roots",
			err:  srv(mediaserver.ServerError{Cause: mediaserver.CauseUncertain, Folders: []int{2}, Local: []string{"/b", "/c"}}),
			want: "living-room has library folders subflux cannot match to its own (number 2 among its video library folders); set path_mappings for this server; " +
				"subflux's folders /b and /c hold no folders; if one is a mount that is offline, it clears once the mount is back",
		},
		{name: "roots unknown", err: srv(mediaserver.ServerError{Cause: mediaserver.CauseRootsUnknown}), want: "subflux does not know its own folders yet"},
		{name: "root unreadable", err: srv(mediaserver.ServerError{Cause: mediaserver.CauseRootsUnknown, Local: []string{"/b"}}), want: "subflux cannot read its folder /b"},
		{name: "config", err: classified(mediaserver.CauseConfig, 0), want: "subflux refused the request before sending it"},
		{name: "deadline", err: srv(mediaserver.ServerError{Cause: mediaserver.CauseDeadline}), want: "the server did not answer in time"},
		{name: "closed", err: srv(mediaserver.ServerError{Cause: mediaserver.CauseClosed}), want: "the server set was replaced; retrying"},
		{name: "not found", err: srv(mediaserver.ServerError{Cause: mediaserver.CauseNotFound, Name: "Probe Movie"}), want: "found no item named Probe Movie at this path"},
		{name: "not found, no name searched", err: srv(mediaserver.ServerError{Cause: mediaserver.CauseNotFound}), want: "found no item at this path"},
		{name: "other", err: classified(mediaserver.CauseOther, 0), want: "the request failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := at + c.want
			if got := c.err.Error(); got != want {
				t.Errorf("Error() = %q, want %q", got, want)
			}
			wrapped := fmt.Errorf("sink: %w", c.err)
			if got := errtext.Uncut(wrapped); got != want {
				t.Errorf("errtext.Uncut = %q, want %q", got, want)
			}
			// Line is the same sentence under errtext's 256-byte cap.
			if got := errtext.Line(wrapped); !strings.HasPrefix(want, strings.TrimSuffix(got, "…")) || len(got) < min(len(want), 200) {
				t.Errorf("errtext.Line = %q, want %q under its cap", got, want)
			}
		})
	}
	t.Run("unfilled is the reason alone", func(t *testing.T) {
		err := mediaserver.Classified(mediaserver.CauseStatus, 401, true, lib)
		if got, want := err.Error(), "the server answered 401 Unauthorized"; got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
	})
	t.Run("no library text", func(t *testing.T) {
		for _, c := range cases {
			for _, got := range []string{c.err.Error(), errtext.Line(c.err)} {
				for _, leak := range []string{"SECRET-SENTINEL", "/library/", "X-Plex-Token", "media.local"} {
					if strings.Contains(got, leak) {
						t.Errorf("%s: %q holds %q", c.name, got, leak)
					}
				}
			}
		}
	})
}

func TestServerErrorTransient(t *testing.T) {
	cases := []struct {
		err  error
		name string
		want bool
	}{
		{name: "transient library error", err: mediaserver.Classified(mediaserver.CauseStatus, 503, true, &libError{transient: true}), want: true},
		{name: "permanent library error", err: mediaserver.Classified(mediaserver.CauseStatus, 401, true, &libError{}), want: false},
		{name: "429 its library leaves to an option", err: mediaserver.Classified(mediaserver.CauseStatus, 429, true, &libError{}), want: true},
		{name: "404 its library calls transient", err: mediaserver.Classified(mediaserver.CauseStatus, 404, true, &libError{transient: true}), want: true},
		{name: "404 its library calls permanent", err: mediaserver.Classified(mediaserver.CauseStatus, 404, true, &libError{}), want: false},
		{name: "transport", err: mediaserver.Classified(mediaserver.CauseUnreachable, 0, false, httpclient.MarkTransient(errors.New("dial"))), want: true},
		{name: "no wrapped error", err: mediaserver.Classified(mediaserver.CauseOther, 0, false, nil), want: false},
		{name: "deadline", err: &mediaserver.ServerError{Cause: mediaserver.CauseDeadline}, want: true},
		{name: "roots unknown", err: &mediaserver.ServerError{Cause: mediaserver.CauseRootsUnknown}, want: true},
		{name: "closed", err: &mediaserver.ServerError{Cause: mediaserver.CauseClosed}, want: true},
		{name: "ambiguous", err: &mediaserver.ServerError{Cause: mediaserver.CauseAmbiguous}, want: false},
		{name: "wrapped again", err: fmt.Errorf("sink: %w", mediaserver.Classified(mediaserver.CauseStatus, 429, true, &libError{transient: true})), want: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := httpclient.IsTransient(c.err); got != c.want {
				t.Errorf("httpclient.IsTransient = %v, want %v", got, c.want)
			}
		})
	}
	t.Run("errors.As reaches the library error", func(t *testing.T) {
		lib := &libError{}
		var got *libError
		if !errors.As(fmt.Errorf("sink: %w", mediaserver.Classified(mediaserver.CauseStatus, 401, true, lib)), &got) || got != lib {
			t.Errorf("errors.As = %v, want the wrapped library error", got)
		}
	})
	t.Run("classified fields", func(t *testing.T) {
		var got *mediaserver.ServerError
		if !errors.As(mediaserver.Classified(mediaserver.CauseStatus, 404, true, nil), &got) ||
			got.Cause != mediaserver.CauseStatus || got.Code != 404 || !got.Answered || got.Server != "" || got.Op != "" {
			t.Errorf("Classified = %+v, want cause, code and answered kept, server and op empty", got)
		}
	})
}

func TestIsAmbiguous(t *testing.T) {
	for _, c := range []struct {
		err  error
		name string
		want bool
	}{
		{name: "ambiguous", err: &mediaserver.ServerError{Cause: mediaserver.CauseAmbiguous}, want: true},
		{name: "uncertain", err: fmt.Errorf("x: %w", &mediaserver.ServerError{Cause: mediaserver.CauseUncertain}), want: true},
		{name: "status", err: &mediaserver.ServerError{Cause: mediaserver.CauseStatus, Code: 409}, want: false},
		{name: "plain", err: errors.New("ambiguous"), want: false},
		{name: "nil", err: nil, want: false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := mediaserver.IsAmbiguous(c.err); got != c.want {
				t.Errorf("IsAmbiguous = %v, want %v", got, c.want)
			}
		})
	}
}
