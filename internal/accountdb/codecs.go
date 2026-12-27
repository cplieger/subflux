package accountdb

// keyCodec is a bolttable.KeyCodec over the component appenders and
// keyReader of keys.go.
type keyCodec[K any] struct {
	put     func(dst []byte, k K) []byte
	parse   func(r *keyReader) K
	version uint32
}

func (c keyCodec[K]) Version() uint32 { return c.version }

func (c keyCodec[K]) AppendKey(dst []byte, k K) []byte { return c.put(dst, k) }

func (c keyCodec[K]) ParseKey(b []byte) (K, error) {
	r := keyReader{b: b}
	k := c.parse(&r)
	if err := r.end(); err != nil {
		var zero K
		return zero, err
	}
	return k, nil
}

// constKey is the one key of a single-row table; bbolt refuses an empty key.
type constKey struct{}

var constKeys = keyCodec[constKey]{
	version: 1,
	put:     func(dst []byte, _ constKey) []byte { return append(dst, 0) },
	parse: func(r *keyReader) constKey {
		if b := r.fixed(1, "constant"); len(b) == 1 && b[0] != 0 {
			r.fail("constant")
		}
		return constKey{}
	},
}

// textKeys keys a table by one opaque string: a provider or a job id.
var textKeys = keyCodec[string]{
	version: 1,
	put:     appendText,
	parse:   func(r *keyReader) string { return r.text("text") },
}
