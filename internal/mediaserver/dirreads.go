package mediaserver

import (
	"context"
	"io/fs"
	"reflect"
	"sync"
)

// reads runs every Set's reads of subflux's own directories, each on its
// own goroutine, so a read a hung mount blocks holds no caller and no
// Shutdown. A read of a name already in flight on the same Dir is joined,
// never repeated, by any Set or connection test, so a mount that stays hung
// costs one goroutine per name for the whole process, which ends once the
// mount answers.
var reads = dirReads{inflight: map[dirOp]*dirRead{}}

type dirReads struct {
	inflight map[dirOp]*dirRead
	mu       sync.Mutex
}

// dirOp is one read of dir: a Stat when stat is set, else a ReadDir.
type dirOp struct {
	dir  Dir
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

// comparableDir reports whether dir can key the reads in flight.
func comparableDir(dir Dir) bool { return dir != nil && reflect.ValueOf(dir).Comparable() }

// start answers op's read in flight, starting it when none is.
func (d *dirReads) start(op dirOp) *dirRead {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r, ok := d.inflight[op]; ok {
		return r
	}
	r := &dirRead{done: make(chan struct{})}
	d.inflight[op] = r
	go func() {
		if op.stat {
			r.info, r.err = op.dir.Stat(op.name)
		} else {
			r.entries, r.err = op.dir.ReadDir(op.name)
		}
		d.mu.Lock()
		delete(d.inflight, op)
		d.mu.Unlock()
		close(r.done)
	}()
	return r
}

// boundedDir is dir for one call: each read answers ctx's error once ctx
// ends first.
type boundedDir struct {
	ctx context.Context
	dir Dir
}

func (b boundedDir) wait(op dirOp) (*dirRead, error) {
	r := reads.start(op)
	select {
	case <-r.done:
		return r, nil
	case <-b.ctx.Done():
		return nil, b.ctx.Err()
	}
}

func (b boundedDir) ReadDir(name string) ([]fs.DirEntry, error) {
	r, err := b.wait(dirOp{dir: b.dir, name: name})
	if err != nil {
		return nil, err
	}
	return r.entries, r.err
}

func (b boundedDir) Stat(name string) (fs.FileInfo, error) {
	r, err := b.wait(dirOp{dir: b.dir, name: name, stat: true})
	if err != nil {
		return nil, err
	}
	return r.info, r.err
}
