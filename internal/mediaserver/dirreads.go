package mediaserver

import (
	"context"
	"io/fs"
	"sync"
)

// dirReads runs a Set's reads of subflux's own directories, each on a
// goroutine counted in the Set's calls, so a read a hung mount blocks
// holds Shutdown but no caller. A read of a name already in flight is
// joined, never repeated, so a mount that stays hung costs one goroutine
// per name, not one per call.
type dirReads struct {
	dir      Dir
	calls    *sync.WaitGroup
	inflight map[dirOp]*dirRead
	mu       sync.Mutex
}

// dirOp is one read: a Stat when stat is set, else a ReadDir.
type dirOp struct {
	name string
	stat bool
}

// dirRead is one read's result, set before done is closed.
type dirRead struct {
	err     error
	info    fs.FileInfo
	done    chan struct{}
	entries []fs.DirEntry
}

func newDirReads(dir Dir, calls *sync.WaitGroup) *dirReads {
	return &dirReads{dir: dir, calls: calls, inflight: map[dirOp]*dirRead{}}
}

// start answers op's read in flight, starting it when none is. The caller
// is inside a counted call, so the count is above zero while it adds.
func (d *dirReads) start(op dirOp) *dirRead {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r, ok := d.inflight[op]; ok {
		return r
	}
	r := &dirRead{done: make(chan struct{})}
	d.inflight[op] = r
	d.calls.Go(func() {
		if op.stat {
			r.info, r.err = d.dir.Stat(op.name)
		} else {
			r.entries, r.err = d.dir.ReadDir(op.name)
		}
		d.mu.Lock()
		delete(d.inflight, op)
		d.mu.Unlock()
		close(r.done)
	})
	return r
}

// bounded is Dir over d for one call: each read answers ctx's error once
// ctx ends first.
func (d *dirReads) bounded(ctx context.Context) Dir { return boundedDir{ctx: ctx, d: d} }

type boundedDir struct {
	ctx context.Context
	d   *dirReads
}

func (b boundedDir) wait(op dirOp) (*dirRead, error) {
	r := b.d.start(op)
	select {
	case <-r.done:
		return r, nil
	case <-b.ctx.Done():
		return nil, b.ctx.Err()
	}
}

func (b boundedDir) ReadDir(name string) ([]fs.DirEntry, error) {
	r, err := b.wait(dirOp{name: name})
	if err != nil {
		return nil, err
	}
	return r.entries, r.err
}

func (b boundedDir) Stat(name string) (fs.FileInfo, error) {
	r, err := b.wait(dirOp{name: name, stat: true})
	if err != nil {
		return nil, err
	}
	return r.info, r.err
}
