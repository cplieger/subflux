package store

import (
	"context"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/bolttable/v2/ordkey"
	"github.com/cplieger/go/outbound/site"
)

// Tracks is what one version of a video holds inside.
type Tracks struct {
	Version Version `json:"version"`
	List    []Track `json:"list"`
	FPS     float64 `json:"fps,omitempty"` // pictures a second, 0 if the video does not say
}

// Track is one track of sound or text in a video.
type Track struct {
	Speech
	Codec  string `json:"codec,omitempty"`
	Title  string `json:"title,omitempty"`
	Index  int    `json:"index"`
	Sound  bool   `json:"sound,omitempty"`  // else text
	Silent bool   `json:"silent,omitempty"` // a sound track in which nobody speaks or sings
}

// Try is a subtitle of a site that was asked for, for one video, so that it is
// not paid for twice. It is stored before the site is asked and ends after three
// months.
type Try struct {
	At    time.Time `json:"at"`
	Video string    `json:"video"`
	Site  string    `json:"site"`
	Key   string    `json:"key"` // names the subtitle at its site and says nothing about it
	// Why is what became of it, a word of a fixed list, empty while that is open.
	Why     string  `json:"why,omitempty"`
	Version Version `json:"version"`
	// Text is what the site sent, for as long as it is open.
	Text []byte `json:"text,omitempty"`
}

func (t *Try) key() []byte {
	return ordkey.AppendString(ordkey.AppendString(ordkey.AppendString(nil, t.Video), t.Site), t.Key)
}

// News is a video whose subtitles changed and somebody who was not told yet,
// such as a Plex server.
type News struct {
	Since time.Time `json:"since"`
	Next  time.Time `json:"next,omitzero"` // not before
	Who   string    `json:"who"`           // a name in the settings
	Video string    `json:"video"`
	Tries int       `json:"tries,omitempty"`
}

func (n *News) key() []byte { return ordkey.AppendString(ordkey.AppendString(nil, n.Who), n.Video) }

var (
	tracks = bolttable.Must(bolttable.DefineTable(seen, "tracks", bolttable.StringKey{}, bolttable.JSON[Tracks](),
		bolttable.TableOptions{ID: "subflux.tracks", Form: 2}))
	tries = bolttable.Must(bolttable.DefineTable(kept, "tries", bolttable.BytesKey{}, bolttable.JSON[Try](),
		bolttable.TableOptions{ID: "subflux.tries"}))
	_ = bolttable.Must(0, bolttable.DefineEnd(tries, bolttable.EndOptions[[]byte, Try]{
		At: func(_ []byte, t *Try) time.Time { return t.At.AddDate(0, 3, 0) },
	}))
	news = bolttable.Must(bolttable.DefineTable(kept, "news", bolttable.BytesKey{}, bolttable.JSON[News](),
		bolttable.TableOptions{ID: "subflux.news"}))
	paces = bolttable.Must(bolttable.DefineTable(kept, "paces", bolttable.StringKey{}, bolttable.JSON[site.State](),
		bolttable.TableOptions{ID: "subflux.paces"}))
)

// TracksOf reads what the video at path holds. It answers false where nobody
// looked into this version yet, which is not the same as no tracks.
func (s *Store) TracksOf(ctx context.Context, path string, v Version) (Tracks, bool, error) {
	t, found, err := one(ctx, s.db, tracks, path)
	if err != nil || !found || !t.Version.Same(v) {
		return Tracks{}, false, err
	}
	return t, true, nil
}

// SetTracks stores what a look into the video at path found. A look that failed
// is not stored.
func (s *Store) SetTracks(ctx context.Context, path string, t *Tracks) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error { return tracks.Put(tx, path, t) })
}

// SetTry stores t.
func (s *Store) SetTry(ctx context.Context, t *Try) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error { return tries.Put(tx, t.key(), t) })
}

// DropTry forgets t, after a site that was never reached.
func (s *Store) DropTry(ctx context.Context, t *Try) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		_, err := tries.Delete(tx, t.key())
		return err
	})
}

// TriesOf reads what was tried for the version v of a video, by site and key.
func (s *Store) TriesOf(ctx context.Context, video string, v Version) ([]Try, error) {
	var out []Try
	err := s.db.View(ctx, func(r *bolttable.ReadTx) error {
		return tries.Scan(r, bolttable.Range{Prefix: ordkey.AppendString(nil, video)}, func(_ []byte, t *Try) (bool, error) {
			if t.Version.Same(v) {
				out = append(out, *t)
			}
			return true, nil
		})
	})
	return out, err
}

// News reads who has still to be told what.
func (s *Store) News(ctx context.Context) ([]News, error) { return all(ctx, s.db, news) }

// SetNews stores n again, after a try that failed, unless the video changed again
// since it was read.
func (s *Store) SetNews(ctx context.Context, n *News) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		now, found, err := news.Get(tx.Read(), n.key())
		if err != nil || !found || !now.Since.Equal(n.Since) {
			return err
		}
		return news.Put(tx, n.key(), n)
	})
}

// moveNews gives the videos below from their name below to.
func moveNews(tx *bolttable.Tx, from, to string) error {
	var list []News
	err := news.Scan(tx.Read(), bolttable.Range{}, func(_ []byte, n *News) (bool, error) {
		if _, moves := below(n.Video, from, to); moves {
			list = append(list, *n)
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	for i := range list {
		if _, err := news.Delete(tx, list[i].key()); err != nil {
			return err
		}
		list[i].Video, _ = below(list[i].Video, from, to)
		if err := news.Put(tx, list[i].key(), &list[i]); err != nil {
			return err
		}
	}
	return nil
}

// Told ends n, unless the video changed again since it was read.
func (s *Store) Told(ctx context.Context, n *News) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		now, found, err := news.Get(tx.Read(), n.key())
		if err != nil || !found || !now.Since.Equal(n.Since) {
			return err
		}
		_, err = news.Delete(tx, n.key())
		return err
	})
}

// Pace reads what is known about a site: whether it refused the key, and how
// many requests of today are used.
func (s *Store) Pace(ctx context.Context, name string) (site.State, error) {
	p, _, err := one(ctx, s.db, paces, name)
	return p, err
}

// SetPace stores it, so that a restart forgets nothing.
func (s *Store) SetPace(ctx context.Context, name string, p *site.State) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error { return paces.Put(tx, name, p) })
}

func one[K, V any](ctx context.Context, db *bolttable.DB, t *bolttable.Table[K, V], k K) (v V, found bool, err error) {
	err = db.View(ctx, func(r *bolttable.ReadTx) error {
		var failed error
		v, found, failed = t.Get(r, k)
		return failed
	})
	return v, found, err
}
