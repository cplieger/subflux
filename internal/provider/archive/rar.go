package archive

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"io"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/nwaples/rardecode/v2"
)

const (
	// maxRARDictionary bounds the window a rar member may declare: rardecode
	// allocates it inside Next, and its default allows 4 GiB.
	maxRARDictionary = 64 << 20
	// maxRARContent and maxRARNames bound what one rar's members hold together,
	// which subflux keeps in memory while it looks at them.
	maxRARContent = 32 << 20
	maxRARNames   = 1 << 20
)

// rarMember is a member of a rar that passed gate, with its content or why it
// has none.
type rarMember struct {
	Name, Why string
	Data      []byte
}

// rarMembers are data's members. A rar is a stream, so all of them are read in
// one pass.
func rarMembers(ctx context.Context, data []byte) ([]member, error) {
	b, err := inChild(ctx, data)
	if err != nil {
		return nil, err
	}
	var rs []rarMember
	if err := gob.NewDecoder(bytes.NewReader(b)).Decode(&rs); err != nil {
		return nil, errtext.Errorf("%w: %w", ErrReader, err)
	}
	ms := make([]member, len(rs))
	for i, r := range rs {
		ms[i] = member{name: r.Name, read: func() ([]byte, error) {
			if r.Why != "" {
				return nil, refuse(nil, errtext.Say("%s", errtext.Own(r.Why)))
			}
			return r.Data, nil
		}}
	}
	return ms, nil
}

// readRAR reads data's members, at most maxEntries headers of them.
func readRAR(data []byte) ([]rarMember, error) {
	r, err := rardecode.NewReader(bytes.NewReader(data), rardecode.MaxDictionarySize(maxRARDictionary))
	switch {
	case errors.Is(err, rardecode.ErrNoSig):
		return nil, errNoContainer
	case err != nil:
		return nil, refuse(err, errtext.Say("could not read the rar"))
	}
	all := rarContent{members: []rarMember{}}
	for n := 1; ; n++ {
		var h *rardecode.FileHeader
		h, err = r.Next()
		if errors.Is(err, io.EOF) {
			return all.members, nil
		}
		if err != nil {
			return nil, refuse(err, errtext.Say("could not read rar header %d", n))
		}
		if n > maxEntries {
			return nil, refuse(nil, errtext.Say("rar holds more than %d headers", maxEntries))
		}
		if err := all.add(h, r); err != nil {
			return nil, err
		}
	}
}

// rarContent is what has been read of a rar.
type rarContent struct {
	members     []rarMember
	names, data int // bytes
}

// add reads the member of h from r when it may be a subtitle.
func (c *rarContent) add(h *rardecode.FileHeader, r io.Reader) error {
	if !gate(member{name: h.Name, packed: h.PackedSize, unpacked: h.UnPackedSize, sizeUnknown: h.UnKnownSize, isDir: h.IsDir}) {
		return nil
	}
	if c.names += len(h.Name); c.names > maxRARNames {
		return refuse(nil, errtext.Say("the names in the rar are longer than %d bytes together", maxRARNames))
	}
	m := rarMember{Name: h.Name}
	var err error
	if m.Data, err = readMember(r); err != nil {
		m.Why = errtext.Line(err)
	}
	if c.data += len(m.Data); c.data > maxRARContent {
		m.Data, m.Why = nil, "the rar holds too much to be read whole"
	}
	c.members = append(c.members, m)
	return nil
}
