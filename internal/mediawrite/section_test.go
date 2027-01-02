package mediawrite_test

import (
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
)

func TestSaveAppliesToNextDelivery(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, enOnly, mediawrite.Deps{}, nil)
	first := delivery(t, l.inst, "[music] hello")
	rec, err := l.w.Deliver(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, l.path(rec.Name)); !strings.Contains(got, "[music]") {
		t.Fatalf("the first delivery reads %q; strip_hi was off", got)
	}
	l.w.SetConfig(mediawrite.Config{Clean: timing.CleanOptions{StripHI: true}})
	second := delivery(t, l.inst, "[music] hello")
	second.Numbered = true
	again, err := l.w.Deliver(t.Context(), second)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, l.path(again.Name)); strings.Contains(got, "[music]") || !strings.Contains(got, "hello") {
		t.Errorf("the delivery after the save reads %q, want the note stripped", got)
	}
	if got := readFile(t, l.path(rec.Name)); !strings.Contains(got, "[music]") {
		t.Errorf("the save rewrote the earlier delivery: %q", got)
	}
}

func TestNormalizeFalseThroughDeliverAndRetime(t *testing.T) {
	t.Parallel()
	clean := mediawrite.NewSection().Default()
	clean.NormalizeUTF8 = false
	l := newLibrary(t, "fr", mediawrite.Deps{}, nil)
	l.w.SetConfig(mediawrite.Config{Clean: clean})
	// windows-1252 French; its \x92 quote is what tells it from ISO-8859-1.
	doc := "1\r\n00:00:01,000 --> 00:00:03,000\r\nO\xf9 \xeates-vous all\xe9s hier soir ?\r\n\r\n" +
		"2\r\n00:00:04,000 --> 00:00:06,000\r\n\xc0 la f\xeate, c\x92\xe9tait d\xe9j\xe0 fini.\r\n"
	cues, err := timing.ParseCues([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	d := delivery(t, l.inst, "")
	d.Cues, d.Tag, d.Target = cues, mustTag("fr"), mustTag("fr")
	rec, err := l.w.Deliver(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, l.path(rec.Name)); got != doc {
		t.Fatalf("delivered %q, want the windows-1252 bytes kept", got)
	}
	retimed, err := l.w.Retime(t.Context(), mediawrite.RefOf(rec), expectOf(rec), timing.Shift{Ms: 1000}, nil, statedb.VideoStamp{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer("00:00:01,000 --> 00:00:03,000", "00:00:02,000 --> 00:00:04,000", "00:00:04,000 --> 00:00:06,000", "00:00:05,000 --> 00:00:07,000").Replace(doc)
	if got := readFile(t, l.path(retimed.Name)); got != want {
		t.Errorf("retimed %q, want only the stamps moved: %q", got, want)
	}
}

func TestRootsChangedProbesNewRoots(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeFile(t, filepath.Join(a, "keep"), "x")
	writeFile(t, filepath.Join(b, "keep"), "x")
	store := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		roots := rootsOf(a)
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: roots}, nil)
		run(t, w)
		roots.set(a, b)
		w.SetConfig(mediawrite.Config{})
		synctest.Wait()
		before := roots.reads()
		if mediawrite.Available(w, b) {
			t.Error("SetConfig probed the roots; a section save leaves them to RootsChanged")
		}
		w.RootsChanged()
		synctest.Wait()
		if !mediawrite.Available(w, b) {
			t.Error("a root added before RootsChanged is not probed until the next interval")
		}
		if n := roots.reads() - before; n != 1 {
			t.Errorf("RootsChanged read the roots %d times, want one probe pass", n)
		}
	})
}
