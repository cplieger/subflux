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

// heardWithin is how long a call for a piece takes at most, its wait for a turn included.
var heardWithin = 45 * time.Second

// Heard is when somebody speaks in inst's video for length from from on, by its first audio
// track; false when the store holds no inst. A piece outside 0 to 24 h, or longer than
// MaxHeard, or past the end, is ErrPreviewRange. Two pieces are listened to at a time; one
// that waits too long for its turn is ErrPreviewCapacity.
func (a *Aligner) Heard(ctx context.Context, inst statedb.InstanceID, from, length time.Duration) (spans []subsync.Span, found bool, err error) {
	if from < 0 || from > maxPreviewFrom || length < frameMs*time.Millisecond || length > MaxHeard {
		return nil, false, errtext.Errorf("%w: %dms from %dms", ErrPreviewRange, length.Milliseconds(), from.Milliseconds())
	}
	asked := ctx
	ctx, cancel := context.WithTimeout(ctx, heardWithin)
	defer cancel()
	select {
	case a.hearing <- struct{}{}:
		defer func() { <-a.hearing }()
	case <-ctx.Done():
		if asked.Err() != nil {
			return nil, false, asked.Err()
		}
		return nil, false, errtext.Errorf("%w: too many listen to a video", ErrPreviewCapacity)
	}
	video, err := a.writer.OpenVideo(ctx, inst)
	switch {
	case err == nil:
		defer video.Close()
	case ctx.Err() != nil:
		return nil, false, late(asked)
	case errors.Is(err, mediawrite.ErrInvalidRef):
		return nil, false, nil
	default:
		return nil, false, err
	}
	llr, err := a.speech(ctx, video, from, int(length.Milliseconds()/frameMs))
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, late(asked)
		}
		return nil, false, errtext.Errorf("%w: %w", ErrNotHeard, err)
	}
	if len(llr) == 0 {
		return nil, false, errtext.Errorf("%w: the sound ends before %dms", ErrPreviewRange, from.Milliseconds())
	}
	spans = slices.DeleteFunc(subsync.Speech{LLR: llr}.Spans(), func(s subsync.Span) bool { return s.EndMs-s.StartMs < minSpokenMs })
	for i := range spans {
		spans[i].StartMs += from.Milliseconds()
		spans[i].EndMs += from.Milliseconds()
	}
	return spans, true, nil
}

// late is a piece that took too long, or the end of ctx, whoever asked having left.
func late(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errtext.Errorf("%w within %ds", ErrNotHeard, int(heardWithin.Seconds()))
}
