package scan

import (
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// A root another instance than the confirmed one pushed is dropped, both
// when its stream bound the queue before the confirm and when the queue
// was rebound since.
func TestHintsOfAnotherInstanceDropped(t *testing.T) {
	root := mediasource.Hint{Root: &mediasource.NativeRef{ID: "1", Kind: media.Movie}}
	t.Run("pushed by the old instance after the confirm", func(t *testing.T) {
		l := newLoop(nil, "src", 0)
		l.confirmedInstance = "b"
		l.hints.bind("a")
		l.hints.push(root)
		l.takeHints(time.Now())
		if len(l.hinted) != 0 {
			t.Errorf("hinted %v, want the old instance's root dropped", l.hinted)
		}
	})
	t.Run("queued before the new stream bound", func(t *testing.T) {
		l := newLoop(nil, "src", 0)
		l.hints.bind("a")
		l.hints.push(root)
		l.hints.bind("b")
		l.confirmedInstance = "b"
		l.takeHints(time.Now())
		if len(l.hinted) != 0 {
			t.Errorf("hinted %v, want the old instance's root dropped at the bind", l.hinted)
		}
	})
}
