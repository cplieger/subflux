package statedb

import (
	"errors"
	"testing"
)

// TestEnqueueAll: every video is due again, and one that waits keeps its turn.
func TestEnqueueAll(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b))
	work, err := l.NextWork(ctx, 10)
	if l.must(errors.Join(err, l.AckWork(ctx, work))); len(work) != 2 {
		t.Fatalf("%d videos wait after the report, want both", len(work))
	}
	l.must(l.EnqueueWork(ctx, []InstanceID{l.video(b)}, Item))
	l.must(l.EnqueueAll(ctx))
	work, err = l.NextWork(ctx, 10)
	if l.must(err); len(work) != 2 || work[0].Inst != l.video(b) || work[0].Cause != Item || work[1].Cause != Scan {
		t.Errorf("waiting are %+v, want the one a person wished for first, and the other", work)
	}
}
