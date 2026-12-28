package archive

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"io"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/nwaples/rardecode/v2"
)

const (
	// maxRARDictionary bounds the window a rar member may declare: rardecode
	// allocates it inside Next, and its default allows 4 GiB.
	maxRARDictionary = 64 << 20
	// maxRARContent and maxRARNames bound what one answer of the process holds;
	// one member always fits.
	maxRARContent = 16 << 20
	maxRARNames   = 1 << 20
	// maxRARAnswer leaves room for how the answer is written.
	maxRARAnswer = maxRARContent + 1<<20
)

// rarContent is the content of a member of a rar, why it has none, or TooMuch
// when the answer had no room for it.
type rarContent struct {
	Why     string
	Data    []byte
	TooMuch bool
}

// rarPack is a rar with the contents its process has given, by member.
type rarPack struct {
	loaded map[int]rarContent
	data   []byte
}

// openRAR lists data's members. What the reader does until it has a list, or a
// content, can be much more than a member's size says, so each is a process of
// its own that reads no further than it has to.
func openRAR(ctx context.Context, data []byte) (*Archive, error) {
	var names []string
	if err := askRAR(ctx, data, nil, &names); err != nil {
		return nil, err
	}
	p := &rarPack{data: data}
	a := &Archive{load: p.load, members: make([]member, len(names))}
	for i, name := range names {
		a.members[i] = member{name: name, read: func() ([]byte, error) { return p.read(i) }}
	}
	return a, nil
}

// load has a process read the members which.
func (p *rarPack) load(ctx context.Context, which []int) error {
	which = slices.Sorted(slices.Values(which))
	var all []rarContent
	if err := askRAR(ctx, p.data, which, &all); err != nil {
		return err
	}
	if len(all) != len(which) {
		return ErrReader
	}
	p.loaded = make(map[int]rarContent, len(all))
	for k, i := range which {
		p.loaded[i] = all[k]
	}
	return nil
}

func (p *rarPack) read(i int) ([]byte, error) {
	switch c, ok := p.loaded[i]; {
	case !ok:
		return nil, errtext.Errorf("member %d of the rar was not loaded", i)
	case c.TooMuch:
		return nil, ErrTooMuch
	case c.Why != "":
		return nil, refuse(nil, errtext.Say("%s", errtext.Own(c.Why)))
	default:
		return c.Data, nil
	}
}

// askRAR has a process read the members which of data, or list them all for
// none, into answer.
func askRAR(ctx context.Context, data []byte, which []int, answer any) error {
	b, err := inChild(ctx, data, which)
	if err != nil {
		return err
	}
	if err := gob.NewDecoder(bytes.NewReader(b)).Decode(answer); err != nil {
		return errtext.Errorf("%w: %w", ErrReader, err)
	}
	return nil
}

// rarNames lists data's members.
func rarNames(data []byte) ([]string, error) {
	names, size := []string{}, 0
	err := walkRAR(data, func(_ int, name string, _ io.Reader) (bool, error) {
		names = append(names, name)
		if size += len(name); size > maxRARNames {
			return false, refuse(nil, errtext.Say("the names in the rar are longer than %d bytes together", maxRARNames))
		}
		return true, nil
	})
	return names, err
}

// rarContents reads the members which, ascending, of data, and nothing behind
// the last of them.
func rarContents(data []byte, which []int) ([]rarContent, error) {
	var all []rarContent
	size := 0
	err := walkRAR(data, func(i int, _ string, r io.Reader) (bool, error) {
		if i != which[len(all)] {
			return true, nil
		}
		var c rarContent
		b, err := readMember(r)
		switch {
		case err != nil:
			c.Why = errtext.Line(err)
		case size+len(b) > maxRARContent:
			c.TooMuch = true
		default:
			c.Data = b
			size += len(b)
		}
		all = append(all, c)
		return len(all) < len(which), nil
	})
	return all, err
}

// walkRAR calls visit with each member that passes gate, until it says no or
// the rar has more than maxEntries headers.
func walkRAR(data []byte, visit func(i int, name string, r io.Reader) (more bool, err error)) error {
	r, err := rardecode.NewReader(bytes.NewReader(data), rardecode.MaxDictionarySize(maxRARDictionary))
	switch {
	case errors.Is(err, rardecode.ErrNoSig):
		return errNoContainer
	case err != nil:
		return refuse(err, errtext.Say("could not read the rar"))
	}
	i := 0
	for n := 1; ; n++ {
		h, err := r.Next()
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return refuse(err, errtext.Say("could not read rar header %d", n))
		case n > maxEntries:
			return refuse(nil, errtext.Say("rar holds more than %d headers", maxEntries))
		case !gate(member{name: h.Name, packed: h.PackedSize, unpacked: h.UnPackedSize, sizeUnknown: h.UnKnownSize, isDir: h.IsDir}):
			continue
		}
		if more, err := visit(i, h.Name, r); err != nil || !more {
			return err
		}
		i++
	}
}
