package statedb

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"
)

// lookWait is how long one report waits for the disk in all, and lookers how many
// looks may hang at once, as on a network share that does not answer.
const lookWait = 10 * time.Second

var lookers = make(chan struct{}, 4)

// onDisk reports whether a file is at path. One that cannot be looked at, or not
// before ctx ends, may be.
func onDisk(ctx context.Context, path string) bool {
	return look(ctx, func() bool {
		_, err := os.Lstat(path)
		return !errors.Is(err, fs.ErrNotExist)
	})
}

// look is what there answers, true when that takes longer than ctx.
func look(ctx context.Context, there func() bool) bool {
	select {
	case <-ctx.Done():
		return true
	case lookers <- struct{}{}:
	}
	answer := make(chan bool, 1)
	go func() {
		defer func() { <-lookers }()
		answer <- there()
	}()
	select {
	case <-ctx.Done():
		return true
	case is := <-answer:
		return is
	}
}
