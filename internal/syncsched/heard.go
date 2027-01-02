package syncsched

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/subsync"
)

// MaxHeard is the longest piece Heard listens to: on a small home server it still takes
// less than 5 seconds.
const MaxHeard = 2 * time.Minute

// minSpokenMs is the shortest stretch that counts: a knock, and the first moment of each
// piece, which the detector takes for speech, are shorter.
const minSpokenMs = 200

// Heard is when somebody speaks in inst's video for length from from on, by its first audio
// track; false when the store holds no inst. A piece outside 0 to 24 h, or longer than
// MaxHeard, is ErrPreviewRange. Two pieces are listened to at a time, and others wait.
func (a *Aligner) Heard(ctx context.Context, inst statedb.InstanceID, from, length time.Duration) (spans []subsync.Span, found bool, err error) {
	if from < 0 || from > maxPreviewFrom || length < time.Second || length > MaxHeard {
		return nil, false, errtext.Errorf("%w: %dms from %dms", ErrPreviewRange, length.Milliseconds(), from.Milliseconds())
	}
	select {
	case a.hearing <- struct{}{}:
		defer func() { <-a.hearing }()
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	video, err := a.writer.OpenVideo(ctx, inst)
	if err != nil {
		if errors.Is(err, mediawrite.ErrInvalidRef) {
			return nil, false, nil
		}
		return nil, false, err
	}
	defer video.Close()
	llr, err := a.speech(ctx, video, from, int(length.Milliseconds()/frameMs))
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, false, errtext.Errorf("%w: %w", ErrNotHeard, err)
	}
	spans = slices.DeleteFunc(subsync.Speech{LLR: llr}.Spans(), func(s subsync.Span) bool { return s.EndMs-s.StartMs < minSpokenMs })
	for i := range spans {
		spans[i].StartMs += from.Milliseconds()
		spans[i].EndMs += from.Milliseconds()
	}
	return spans, true, nil
}
