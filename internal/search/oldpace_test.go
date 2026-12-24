package search_test

import (
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/statedb"
)

// fourOld is a rig searching four old videos a day, one every 6 hours, on a
// site that is down, so no answer ends the season's searches early.
func fourOld(r *rig) *scripted {
	r.cfg.OldVideosPerDay = 4
	return r.provider("p", "en").answer(provider.Fail(provider.Transient, errtext.Say("down")))
}

func TestOldVideosSpreadOverDay(t *testing.T) {
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := fourOld(r)
		ids := r.instances(8)
		r.enqueue(statedb.Scan, ids[:6]...)
		defer r.drain(r.engine())()
		var at []int
		for hour := range 25 {
			if n := p.calls(); n > len(at) {
				at = append(at, slices.Repeat([]int{hour}, n-len(at))...)
			}
			time.Sleep(time.Hour)
			synctest.Wait()
		}
		if want := []int{6, 12, 18, 24}; !slices.Equal(at, want) {
			t.Errorf("old videos were searched at hours %v, want %v", at, want)
		}
		r.enqueue(statedb.Import, ids[6:]...)
		time.Sleep(time.Minute)
		if got := p.calls() - len(at); got != 2 {
			t.Errorf("%d of 2 new videos searched at once, want both beside the waiting old ones", got)
		}
	})
}

func TestRestartGrantsNoOldVideo(t *testing.T) {
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := fourOld(r)
		r.enqueue(statedb.Scan, r.instances(6)...)
		for range 6 {
			stop := r.drain(r.engine())
			time.Sleep(5 * time.Hour)
			_ = stop()
			r.reopen()
		}
		if n := p.calls(); n != 0 {
			t.Errorf("%d old videos searched over 6 restarts, 5 hours apart, want none before a whole wait", n)
		}
	})
}

func TestCoveredVideoTakesNoTurn(t *testing.T) {
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := fourOld(r)
		ids := r.instances(3)
		for _, id := range ids[:2] {
			in, _, err := r.db.Instance(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(strings.TrimSuffix(in.VideoPath, ".mkv")+".en.srt", srtBytes, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		r.enqueue(statedb.Scan, ids...)
		defer r.drain(r.engine())()
		time.Sleep(6*time.Hour + time.Minute)
		synctest.Wait()
		if n, left := p.calls(), r.queued(); n != 1 || left != 0 {
			t.Errorf("%d searches and %d videos left, want the third searched in the first turn", n, left)
		}
	})
}

func TestZeroOldVideosSearchesNone(t *testing.T) {
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := fourOld(r)
		r.cfg.OldVideosPerDay = 0
		r.enqueue(statedb.Scan, r.instances(1)...)
		defer r.drain(r.engine())()
		time.Sleep(48 * time.Hour)
		synctest.Wait()
		if n, left := p.calls(), r.queued(); n != 0 || left != 1 {
			t.Errorf("%d searches and %d videos queued, want the old video left waiting", n, left)
		}
	})
}
