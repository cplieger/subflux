package orders

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/subflux/internal/skyhook"
	"github.com/cplieger/subflux/internal/store"
)

// recorded answers with what SkyHook answered once.
type recorded struct {
	err   error
	asked []string
}

func (r *recorded) Show(_ context.Context, tvdb int, lang, order string) (skyhook.Show, bool, error) {
	r.asked = append(r.asked, order)
	if r.err != nil {
		return skyhook.Show{}, false, r.err
	}
	b, err := os.ReadFile(filepath.Join("..", "skyhook", "testdata", itoa(tvdb)+"-"+lang+"-"+order+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return skyhook.Show{}, false, nil
	}
	if err != nil {
		return skyhook.Show{}, false, err
	}
	var w struct {
		SeasonTypes []struct{ Type string }
		Episodes    []struct {
			SeasonNumber, EpisodeNumber int
			TVDBID                      uint64
		}
	}
	err = json.Unmarshal(b, &w)
	var out skyhook.Show
	for _, s := range w.SeasonTypes {
		out.Orders = append(out.Orders, s.Type)
	}
	for _, e := range w.Episodes {
		out.Episodes = append(out.Episodes, skyhook.Episode{ID: e.TVDBID, Season: e.SeasonNumber, Number: e.EpisodeNumber})
	}
	return out, true, err
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func newBook(t *testing.T) (*Book, *recorded) {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "subflux.db"), bolttable.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close(context.Background()) })
	r := &recorded{}
	return &Book{shows: r, store: st}, r
}

const firefly = 78874

func TestTheDiscsCountOtherwise(t *testing.T) {
	b, r := newBook(t)
	got, known, err := b.Of(t.Context(), firefly, []uint64{297989})
	if err != nil || !known {
		t.Fatal(known, err)
	}
	if !slices.Equal(r.asked, []string{"official", "dvd"}) {
		t.Errorf("asked for %q", r.asked)
	}
	// The Train Job was shown first and is the second on the discs.
	if i := slices.IndexFunc(got.Aired, func(n store.Numbered) bool { return n.TVDB == 297989 }); i < 0 || got.Aired[i].Season != 1 || got.Aired[i].Number != 1 {
		t.Errorf("%+v", got.Aired)
	}
	if !slices.Contains(got.Doubted, store.Episode{Season: 1, Number: 1}) {
		t.Errorf("1x01 means two episodes, but only %v are doubted", got.Doubted)
	}
	if _, _, err := b.Of(t.Context(), firefly, []uint64{297989}); err != nil || len(r.asked) != 2 {
		t.Errorf("asked again: %q, %v", r.asked, err)
	}
}

func TestWhenItIsAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, r := newBook(t)
		ask := func(want int, episodes ...uint64) {
			t.Helper()
			r.asked = nil
			if _, known, err := b.Of(t.Context(), firefly, episodes); err != nil || !known || len(r.asked) != want {
				t.Errorf("asked %q, known %t, %v; want %d questions", r.asked, known, err, want)
			}
		}
		ask(2)
		ask(0, 1) // an episode it does not know, a moment later
		time.Sleep(2 * young)
		ask(0, 297989)
		ask(2, 1)
		time.Sleep(2 * kept)
		r.err = errors.New("nobody answers")
		ask(1)
		ask(0) // it is left alone for a while
		if _, known, err := b.Of(t.Context(), 1, nil); err == nil || known {
			t.Errorf("without any answer: known %t, %v", known, err)
		}
		time.Sleep(2 * rest)
		r.err = nil
		ask(2)
	})
}

// Futurama has four orders, of which two were recorded.
func TestAnOrderThatIsNotThere(t *testing.T) {
	b, _ := newBook(t)
	if got, known, err := b.Of(t.Context(), 73871, nil); err != nil || !known || !got.Partial {
		t.Errorf("known %t, partial %t, %v", known, got.Partial, err)
	}
	if got, _, err := b.Of(t.Context(), firefly, nil); err != nil || got.Partial {
		t.Errorf("partial %t, %v; want all of it", got.Partial, err)
	}
}

func TestANumberNoSeriesCanHave(t *testing.T) {
	b, r := newBook(t)
	if _, known, err := b.Of(t.Context(), 1<<40, nil); known || err != nil || len(r.asked) != 0 {
		t.Errorf("known %t, %v, asked %q", known, err, r.asked)
	}
}
