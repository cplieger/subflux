// Package archive unwraps a fetched subtitle payload: Decompress removes a
// gzip or xz layer and Open reads the members of a zip or rar.
//
// Every decoder allocation is bounded from the headers before the decoder
// runs (xz.go, zipwalk.go, rar.go), a rar's whole reading by the system
// (rarchild.go), since a few crafted header bytes can
// otherwise declare gigabytes. ErrNotArchive is the only refusal a caller
// branches on; every refusal of bytes that did open is one line and
// httpclient.Permanent, so no retry fetches the same bytes again. ErrReader is
// none.
package archive

import (
	"bytes"
	"context"
	"errors"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// ErrNotArchive reports bytes that are neither zip nor rar: they are the
// subtitle candidate as they are.
var ErrNotArchive = errtext.New("not a readable zip or rar archive")

const (
	// maxMember bounds one extracted member and Decompress's output.
	maxMember = 5 << 20
	// maxEntries bounds the zip central-directory records and rar headers
	// read; real subtitle packs hold a few dozen.
	maxEntries = 4096
)

// ErrReader says that the reader of rar files did not get to an answer, which
// says nothing about the file: another try may read it.
var ErrReader = errtext.New("the reader of rar files gave no answer")

// ErrTooMuch says that Load had no room for a member beside the others.
var ErrTooMuch = errtext.New("the members of the archive are too large to be read at once")

// Archive is an opened zip or rar: its members that may be a subtitle. It is
// for one goroutine.
type Archive struct {
	load    func(ctx context.Context, which []int) error // nil for a zip
	members []member
}

// Open reads the list of data's members. Bytes neither zip nor rar give
// ErrNotArchive, a reader that failed ErrReader, and the end of ctx its cause;
// any other error refuses an archive that did open.
func Open(ctx context.Context, data []byte) (*Archive, error) {
	a, err := open(ctx, data)
	if err != nil {
		return nil, err
	}
	if len(a.members) == 0 {
		return nil, refuse(nil, errtext.Say("the archive holds no subtitle"))
	}
	return a, nil
}

// Names are the members' full names, in the archive's order.
func (a *Archive) Names() []string {
	out := make([]string, len(a.members))
	for i := range a.members {
		out[i] = a.members[i].name
	}
	return out
}

// Load reads the members which, numbered as Names, for Read, and drops those it
// read before. Its errors are as Open's.
func (a *Archive) Load(ctx context.Context, which ...int) error {
	for _, i := range which {
		if i < 0 || i >= len(a.members) {
			return refuse(nil, errtext.Say("member %d chosen of %d", i, len(a.members)))
		}
	}
	if a.load == nil || len(which) == 0 {
		return nil
	}
	return a.load(ctx, which)
}

// Read is the content of member i, which Load has read.
func (a *Archive) Read(i int) ([]byte, error) { return a.members[i].read() }

// Extract opens data and returns the member choose picks by the names. An error
// of choose refuses the archive.
func Extract(ctx context.Context, data []byte, choose func(names []string) (int, error)) ([]byte, error) {
	a, err := Open(ctx, data)
	if err != nil {
		return nil, err
	}
	i, err := choose(a.Names())
	if err != nil {
		return nil, refuse(err, errtext.Say("no member chosen of %d", len(a.members)))
	}
	if err := a.Load(ctx, i); err != nil {
		return nil, err
	}
	return a.Read(i)
}

// open reads the list of data's members by its magic, trying both containers
// when it carries neither at offset zero (a self-extracting or prefixed archive).
func open(ctx context.Context, data []byte) (*Archive, error) {
	switch {
	case hasZIPMagic(data):
		a, err := openZIP(data)
		if errors.Is(err, errNoContainer) {
			return nil, refuse(nil, errtext.Say("zip has no end of central directory record"))
		}
		return a, err
	case bytes.HasPrefix(data, rarMagic):
		a, err := openRAR(ctx, data)
		if errors.Is(err, errNoContainer) {
			return nil, refuse(nil, errtext.Say("rar signature unreadable"))
		}
		return a, err
	}
	a, err := openZIP(data)
	if !errors.Is(err, errNoContainer) {
		return a, err
	}
	if !bytes.Contains(data, rarMagic) {
		return nil, ErrNotArchive
	}
	a, err = openRAR(ctx, data)
	if errors.Is(err, errNoContainer) {
		return nil, ErrNotArchive
	}
	return a, err
}

func openZIP(data []byte) (*Archive, error) {
	ms, err := zipMembers(data)
	if err != nil {
		return nil, err
	}
	return &Archive{members: ms}, nil
}

// errNoContainer is a reader finding no trace of its container, which open
// turns into ErrNotArchive or, under that container's magic, a refusal.
var errNoContainer = errtext.New("no container")

// refusal is every refusal of bytes that opened. Its text lands in a slog
// attribute, so it is one line rather than an errors.Join, and names its
// cause by its errtext line, never a decoder's own text.
type refusal struct {
	err error
	msg errtext.Said
}

func (r *refusal) Error() string { return r.Said().String() }

func (r *refusal) Said() errtext.Said {
	if r.err == nil {
		return r.msg
	}
	return errtext.Say("%s: %w", r.msg, r.err)
}

func (r *refusal) Unwrap() error { return r.err }

func refuse(cause error, msg errtext.Said) error {
	return httpclient.Permanent(&refusal{err: cause, msg: msg})
}

func hasZIPMagic(data []byte) bool {
	return len(data) >= 4 && string(data[:4]) == "PK\x03\x04"
}

var rarMagic = []byte("Rar!\x1a\x07")
