package mediasource_test

import (
	"testing"

	"github.com/cplieger/subflux/internal/mediasource"
)

func TestEntryFingerprints(t *testing.T) {
	k := &arrKind{}
	kinds := []mediasource.AdapterKind{k.kind("sonarr"), k.kind("radarr")}
	key := []byte("fingerprint key one")
	const base = "[{id: a, type: sonarr, url: 'http://s:1', api_key: k1, public_url: 'https://tv'}]"
	fp := func(t *testing.T, text string, key []byte) mediasource.Fingerprints {
		t.Helper()
		cfg := entries(t, kinds, text)[0]
		return mediasource.EntryFingerprints(kinds, &cfg, key)
	}
	was := fp(t, base, key)
	cases := []struct {
		name, cur              string
		connection, entryMoves bool
	}{
		{"the same entry", base, false, false},
		{"the url", "[{id: a, type: sonarr, url: 'http://s:2', api_key: k1, public_url: 'https://tv'}]", true, false},
		{"the api key", "[{id: a, type: sonarr, url: 'http://s:1', api_key: k2, public_url: 'https://tv'}]", true, false},
		{"the display-only public_url", "[{id: a, type: sonarr, url: 'http://s:1', api_key: k1, public_url: 'https://other'}]", false, false},
		{"the type", "[{id: a, type: radarr, url: 'http://s:1', api_key: k1, public_url: 'https://tv'}]", false, true},
		{"a path mapping", "[{id: a, type: sonarr, url: 'http://s:1', api_key: k1, public_url: 'https://tv', path_mappings: [{from: /tv, to: /media}]}]", false, true},
		{"the exclude tags", "[{id: a, type: sonarr, url: 'http://s:1', api_key: k1, public_url: 'https://tv', exclude_tags: [kids]}]", false, true},
		{"explicitly no exclude tags", "[{id: a, type: sonarr, url: 'http://s:1', api_key: k1, public_url: 'https://tv', exclude_tags: []}]", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := fp(t, c.cur, key)
			if (got.Connection != was.Connection) != c.connection {
				t.Errorf("connection fingerprint moved = %t, want %t", got.Connection != was.Connection, c.connection)
			}
			if (got.Entry != was.Entry) != c.entryMoves {
				t.Errorf("entry fingerprint moved = %t, want %t", got.Entry != was.Entry, c.entryMoves)
			}
		})
	}
	t.Run("another key", func(t *testing.T) {
		got := fp(t, base, []byte("fingerprint key two"))
		if got.Connection == was.Connection || got.Entry == was.Entry {
			t.Errorf("fingerprints under another key = %x, want both to differ from %x", got, was)
		}
	})
	t.Run("a value never moves across fields", func(t *testing.T) {
		a := fp(t, "[{id: a, type: sonarr, url: 'http://s', api_key: 'k1'}]", key)
		b := fp(t, "[{id: a, type: sonarr, url: 'http://sk', api_key: '1'}]", key)
		if a.Connection == b.Connection {
			t.Error("url 'http://s' with key 'k1' fingerprints as url 'http://sk' with key '1'")
		}
	})
}
