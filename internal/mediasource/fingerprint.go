package mediasource

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"slices"

	"github.com/cplieger/subflux/internal/formschema"
)

// Fingerprints are an entry's two HMAC-SHA-256 digests, compared across a
// restart to see an edit made while subflux was stopped (design 3.2
// decision 8). Connection covers the connection fields, Secrets included;
// Entry covers the type, every field that selects what is read, the path
// mappings and the exclude tags. Display-only fields are in neither. The
// key is the store's, so a stored digest reveals no secret.
type Fingerprints struct{ Connection, Entry [32]byte }

// EntryFingerprints answers cfg's Fingerprints under key, by the marks of
// its kind's schema in kinds; a type kinds lacks has no fields to cover.
func EntryFingerprints(kinds []AdapterKind, cfg *Config, key []byte) Fingerprints {
	var schema formschema.Schema
	if k := slices.IndexFunc(kinds, func(k AdapterKind) bool { return k.Type == cfg.Type }); k >= 0 {
		schema = kinds[k].Schema
	}
	conn, entry := hmac.New(sha256.New, key), hmac.New(sha256.New, key)
	writeText(entry, cfg.Type)
	for i := range schema.Fields {
		f := &schema.Fields[i]
		var h hash.Hash
		switch identity(f) {
		case formschema.IdentityConnection:
			h = conn
		case formschema.IdentityScope:
			h = entry
		case formschema.IdentityDisplay:
			continue
		}
		writeText(h, f.Key)
		v, err := cfg.Values[f.Key].AppendBinary(nil)
		if err != nil {
			panic(err) // AppendBinary never fails
		}
		h.Write(v)
	}
	writeUint(entry, uint64(len(cfg.PathMappings)))
	for _, m := range cfg.PathMappings {
		writeText(entry, m.From)
		writeText(entry, m.To)
	}
	// nil, absent, and an explicit empty list are two values (decision 10).
	if cfg.ExcludeTags == nil {
		writeUint(entry, 0)
	} else {
		writeUint(entry, uint64(len(cfg.ExcludeTags))+1)
		for _, t := range cfg.ExcludeTags {
			writeText(entry, t)
		}
	}
	var out Fingerprints
	conn.Sum(out.Connection[:0])
	entry.Sum(out.Entry[:0])
	return out
}

func writeUint(h hash.Hash, n uint64) { h.Write(binary.AppendUvarint(nil, n)) }

func writeText(h hash.Hash, s string) {
	writeUint(h, uint64(len(s)))
	h.Write([]byte(s))
}
