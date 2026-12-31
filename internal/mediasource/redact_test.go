package mediasource_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// withKey is a Set over s whose entry's credential is echoedKey.
func withKey(t *testing.T, s *script) *mediasource.Set {
	t.Helper()
	set, _ := oneSet(t, s, mediasource.Config{URL: "http://sonarr:8989", APIKey: masked.NewSecret(echoedKey)})
	return set
}

// echoing is a source error whose text echoes the credential as an id.
func echoing() error {
	return &mediasource.SourceError{Cause: mediasource.Protocol, Err: errtext.Errorf("root %s refused", errtext.Numeric(echoedKey))}
}

// wantNoKey fails when err's line names the credential, and, when redacted,
// when it does not show the redaction.
func wantNoKey(t *testing.T, what string, err error, redacted bool) {
	t.Helper()
	line := errtext.Line(err)
	if _, ok := errors.AsType[*mediasource.SourceError](err); !ok || strings.Contains(line, echoedKey) || redacted && !strings.Contains(line, "[redacted]") {
		t.Errorf("%s = %q, want a source error naming no credential", what, line)
	}
}

// A poll's refusal names no root id and its adapter error has the
// credential redacted, so neither reaches a log.
func TestChangesErrorsNameNoKey(t *testing.T) {
	var pos mediasource.Cursor
	_ = pos.UnmarshalBinary([]byte{1})
	caps := allCaps
	caps.Kinds = map[media.Kind]mediasource.KindCapabilities{media.Episode: allKind}
	refused := withKey(t, &script{caps: caps, changes: func(context.Context, mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error) {
		return []mediasource.Change{{Root: movie(echoedKey)}}, pos, nil
	}})
	_, _, err := refused.Changes(t.Context(), "src", mediasource.Cursor{})
	wantNoKey(t, "a refused change", err, false)
	failed := withKey(t, &script{caps: caps, changes: func(context.Context, mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error) {
		return nil, mediasource.Cursor{}, echoing()
	}})
	_, _, err = failed.Changes(t.Context(), "src", mediasource.Cursor{})
	wantNoKey(t, "a failed poll", err, true)
}

// A walk's refusal names no root id, and an unread root's error reaches
// the caller with the credential redacted.
func TestItemsErrorsNameNoKey(t *testing.T) {
	caps := allCaps
	caps.Kinds = map[media.Kind]mediasource.KindCapabilities{media.Episode: allEpisode}
	refused := withKey(t, &script{caps: caps, items: func(_ context.Context, yield func(mediasource.Root, []mediasource.Item) error, _ mediasource.Unread) error {
		return yield(mediasource.Root{Native: movie(echoedKey), Unidentified: mediasource.ReasonNoID}, nil)
	}})
	wantNoKey(t, "a refused walk", refused.Items(t.Context(), "src", episodes, (&walkLog{}).yield, mediasource.Unread{}), false)
	var unreadErr error
	failed := withKey(t, &script{caps: caps, items: func(_ context.Context, _ func(mediasource.Root, []mediasource.Item) error, unread mediasource.Unread) error {
		var se *mediasource.SourceError
		errors.As(echoing(), &se)
		return unread.Root(series("1"), se)
	}})
	err := failed.Items(t.Context(), "src", episodes, (&walkLog{}).yield, mediasource.Unread{Root: func(_ mediasource.NativeRef, se *mediasource.SourceError) error {
		unreadErr = se
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	wantNoKey(t, "an unread root's error", unreadErr, true)
}

// A root read's refusal names no root id and its adapter error has the
// credential redacted.
func TestRootErrorsNameNoKey(t *testing.T) {
	refused := withKey(t, &script{caps: allCaps, root: func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
		return mediasource.Root{Native: series("1"), Unidentified: mediasource.ReasonNoID}, nil, true, nil
	}})
	_, _, _, err := refused.Root(t.Context(), "src", series(echoedKey))
	wantNoKey(t, "a refused root read", err, false)
	failed := withKey(t, &script{caps: allCaps, root: func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
		return mediasource.Root{}, nil, false, echoing()
	}})
	_, _, _, err = failed.Root(t.Context(), "src", series("1"))
	wantNoKey(t, "a failed root read", err, true)
}

// A credential echoed with a control rune where it holds a space is
// redacted too: the line cleans the rune to a space, which would rebuild it.
func TestErrorRedactsCleanedEcho(t *testing.T) {
	const key = "ab cd"
	set, _ := oneSet(t, &script{caps: allCaps, root: func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
		return mediasource.Root{}, nil, false, &mediasource.SourceError{Cause: mediasource.Protocol, Err: errtext.New("echo ab\rcd end")}
	}}, mediasource.Config{URL: "http://sonarr:8989", APIKey: masked.NewSecret(key)})
	_, _, _, err := set.Root(t.Context(), "src", series("1"))
	if line := errtext.Line(err); strings.Contains(line, key) || !strings.Contains(line, "[redacted]") {
		t.Errorf("Root = %q, want the cleaned echo of the credential redacted", line)
	}
}

// An adapter's Detail echoing the credential is redacted before PublicText
// shows it.
func TestDetailRedactsEcho(t *testing.T) {
	set := withKey(t, &script{caps: allCaps, root: func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
		return mediasource.Root{}, nil, false, &mediasource.SourceError{Cause: mediasource.Protocol, Detail: "root " + echoedKey + " refused"}
	}})
	_, _, _, err := set.Root(t.Context(), "src", series("1"))
	if text := mediasource.PublicText(err).String(); strings.Contains(text, echoedKey) || !strings.Contains(text, "[redacted]") {
		t.Errorf("PublicText = %q, want the echoed credential redacted", text)
	}
}

// A native id logs as a fixed marker, never its value.
func TestNativeIDLogsMarker(t *testing.T) {
	var b bytes.Buffer
	slog.New(slog.NewTextHandler(&b, nil)).Info("x", "root", mediasource.NativeID(echoedKey))
	if strings.Contains(b.String(), echoedKey) {
		t.Errorf("log %q names the id", b.String())
	}
}
