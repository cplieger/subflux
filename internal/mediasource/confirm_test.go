package mediasource_test

import (
	"context"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

func film(id string) mediasource.NativeRef {
	return mediasource.NativeRef{ID: mediasource.NativeID(id), Kind: media.Movie}
}

// confirmScript serves TV consistently and films best effort; Root answers
// a film listed in live, fails one in failing and finds no other.
func confirmScript(live, failing map[string]bool) *script {
	caps := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{
		media.Episode: {Listing: mediasource.ListConsistent}, media.Movie: {Listing: mediasource.ListBestEffort},
	}, Folders: true}
	return &script{caps: caps, root: func(_ context.Context, ref mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
		switch {
		case failing[string(ref.ID)]:
			return mediasource.Root{}, nil, false, &mediasource.SourceError{Cause: mediasource.Unreachable}
		case live[string(ref.ID)]:
			return mediasource.Root{Native: ref, Title: "T " + string(ref.ID), Unidentified: mediasource.ReasonNoID}, nil, true, nil
		}
		return mediasource.Root{}, nil, false, nil
	}}
}

func TestConfirm(t *testing.T) {
	t.Run("found yielded, absent passes, failed unread", func(t *testing.T) {
		set, _ := oneSet(t, confirmScript(map[string]bool{"1": true}, map[string]bool{"3": true}), mediasource.Config{})
		var w walkLog
		if err := set.Confirm(t.Context(), "src", []mediasource.NativeRef{film("1"), film("2"), film("3")}, 0, w.yield, w.report); err != nil {
			t.Fatalf("Confirm = %v", err)
		}
		if got := joined(w.yielded); got != "1" {
			t.Errorf("yielded %s, want 1", got)
		}
		if got := joined(w.unread); got != "3" || w.causes[0] != mediasource.Unreachable {
			t.Errorf("unread %s %v, want 3 unreachable", got, w.causes)
		}
	})
	t.Run("the third consecutive failure ends the call", func(t *testing.T) {
		set, _ := oneSet(t, confirmScript(map[string]bool{"4": true}, map[string]bool{"1": true, "2": true, "3": true}), mediasource.Config{})
		var w walkLog
		err := set.Confirm(t.Context(), "src", []mediasource.NativeRef{film("1"), film("2"), film("3"), film("4")}, 0, w.yield, w.report)
		if causeOf(t, err) != mediasource.Unreachable || joined(w.unread) != "1,2" || len(w.yielded) != 0 {
			t.Errorf("Confirm = %v, unread %s yielded %s, want unreachable after 1,2", err, joined(w.unread), joined(w.yielded))
		}
	})
	t.Run("a found root breaks the run", func(t *testing.T) {
		set, _ := oneSet(t, confirmScript(map[string]bool{"3": true}, map[string]bool{"1": true, "2": true, "4": true}), mediasource.Config{})
		var w walkLog
		err := set.Confirm(t.Context(), "src", []mediasource.NativeRef{film("1"), film("2"), film("3"), film("4")}, 0, w.yield, w.report)
		if err != nil || joined(w.unread) != "1,2,4" || joined(w.yielded) != "3" {
			t.Errorf("Confirm = %v, unread %s yielded %s, want nil, 1,2,4 and 3", err, joined(w.unread), joined(w.yielded))
		}
	})
	t.Run("the walk's unread roots count toward the bound", func(t *testing.T) {
		set, _ := oneSet(t, confirmScript(nil, map[string]bool{"1": true}), mediasource.Config{})
		var w walkLog
		err := set.Confirm(t.Context(), "src", []mediasource.NativeRef{film("1")}, 32, w.yield, w.report)
		if causeOf(t, err) != mediasource.Unreachable || len(w.unread) != 0 {
			t.Errorf("Confirm = %v, unread %s, want the 33rd unread root to end the call", err, joined(w.unread))
		}
	})
	t.Run("a root of a consistent kind is refused", func(t *testing.T) {
		s := confirmScript(nil, nil)
		set, _ := oneSet(t, s, mediasource.Config{})
		var w walkLog
		err := set.Confirm(t.Context(), "src", []mediasource.NativeRef{series("1")}, 0, w.yield, w.report)
		if causeOf(t, err) != mediasource.Unsupported || s.calls.Load() != 0 {
			t.Errorf("Confirm = %v after %d calls, want unsupported before any read", err, s.calls.Load())
		}
	})
}
