package store

import (
	"context"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/bolttable/v2/ordkey"
)

// Choice is a subtitle that would have been saved while the settings say to save
// nothing: fetched, timed and ready, so that somebody can look at it.
type Choice struct {
	At      time.Time `json:"at"`
	Video   string    `json:"video"`
	Site    string    `json:"site"`
	Release string    `json:"release,omitempty"`
	Of      []Of      `json:"of"`
	Text    []byte    `json:"text"`
	Speech
	Version Version `json:"version"` // of the video it was made for
	Shift   Shift   `json:"shift,omitzero"`
	Checked bool    `json:"checked,omitempty"` // its timing was measured against the video and is right
}

func choiceKey(video string, s Speech) []byte {
	return ordkey.AppendString(ordkey.AppendString(ordkey.AppendString(nil, video), s.Lang), s.Kind)
}

var (
	choices = bolttable.Must(bolttable.DefineTable(seen, "choices", bolttable.BytesKey{}, bolttable.JSON[Choice](),
		bolttable.TableOptions{ID: "subflux.choices"}))
	_ = bolttable.Must(0, bolttable.DefineEnd(choices, bolttable.EndOptions[[]byte, Choice]{
		At: func(_ []byte, c *Choice) time.Time { return c.At.AddDate(0, 3, 0) },
	}))
)

// SetChoice stores c in place of an older one for the same video and language, with
// a line in the history.
func (s *Store) SetChoice(ctx context.Context, c *Choice, line *Event) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		if err := choices.Put(tx, choiceKey(c.Video, c.Speech), c); err != nil {
			return err
		}
		return tell(tx, line)
	})
}

// DropChoice forgets one, if there is one.
func (s *Store) DropChoice(ctx context.Context, video string, sp Speech) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		_, err := choices.Delete(tx, choiceKey(video, sp))
		return err
	})
}

// ChoiceOf reads one.
func (s *Store) ChoiceOf(ctx context.Context, video string, sp Speech) (Choice, bool, error) {
	return one(ctx, s.db, choices, choiceKey(video, sp))
}

// Choices reads all of them, without their texts.
func (s *Store) Choices(ctx context.Context) ([]Choice, error) {
	list, err := all(ctx, s.db, choices)
	for i := range list {
		list[i].Text = nil
	}
	return list, err
}
