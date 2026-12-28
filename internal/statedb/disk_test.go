package statedb

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestOnDisk(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.mkv")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{file: true, filepath.Join(dir, "gone.mkv"): false, filepath.Join(file, "below a file"): true} {
		if got := onDisk(t.Context(), path); got != want {
			t.Errorf("onDisk(%s) = %v, want %v", filepath.Base(path), got, want)
		}
	}
}

// TestLookEnds: a share that does not answer holds up no report for longer than its
// time, and its file counts as there, since nobody knows.
func TestLookEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), lookWait)
		defer cancel()
		answers := make(chan bool)
		start := time.Now()
		for range 6 { // more than may hang at once
			if !look(ctx, func() bool { return <-answers }) {
				t.Error("a file nobody could look at counts as gone")
			}
		}
		if took := time.Since(start); took != lookWait {
			t.Errorf("six looks took %v, want %v in all", took, lookWait)
		}
		close(answers)
		synctest.Wait()
		if look(t.Context(), func() bool { return false }) {
			t.Error("once the share answers, a file that is gone counts as there")
		}
	})
}
