package search

import "time"

// oldPace paces the runs of old videos, the queue's Scan rows: one at a
// time, and none for gap after one that asks a site. The first waits gap
// too, so however often subflux restarts or its settings are saved, no day
// searches more than search.old_videos_per_day, with no count to store. A
// video no site is asked for, such as one with all its subtitles, takes no
// turn. Engine.mu guards it.
type oldPace struct {
	next    time.Time     // no old video starts before it
	gap     time.Duration // 0: none ever starts
	running bool
}

func newOldPace(perDay int, now time.Time) oldPace {
	if perDay == 0 {
		return oldPace{}
	}
	gap := 24 * time.Hour / time.Duration(perDay)
	return oldPace{next: now.Add(gap), gap: gap}
}

// ready reports whether an old video may start at now.
func (p *oldPace) ready(now time.Time) bool {
	return p.gap > 0 && !p.running && !now.Before(p.next)
}

// spendOldTurn starts the wait before the next old video.
func (e *Engine) spendOldTurn() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.old.next = time.Now().Add(e.old.gap)
}
