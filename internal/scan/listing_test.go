package scan_test

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// pagedFilms serves films by offset, two a page, under listing.
func pagedFilms(listing mediasource.Listing) mediasource.Capabilities {
	return mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {Listing: listing}}, Folders: true}
}

// deleteOnce makes the Fake's next page break remove movie 1, once.
func (r *rig) deleteOnce() {
	var once sync.Once
	r.ad.Page(2, func() { once.Do(func() { r.lib.Remove(movieRef(1)) }) })
}

// Deleting movie 1 after page one shifts movie 3 past page two's offset: no
// live film retires under either declaration, and the next walk retires
// movie 1, which page one had listed.
func TestOffsetPagingRetiresNoLiveRoot(t *testing.T) {
	all := []string{"Movie 1", "Movie 2", "Movie 3", "Movie 4", "Movie 5"}
	live := all[1:]
	t.Run("best effort confirms each unseen root", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t, pagedFilms(mediasource.ListBestEffort), daily)
			r.put(1, 5)
			r.ad.Page(2, nil)
			r.start(t)
			advance(30 * time.Second)
			r.deleteOnce()
			r.ad.took("Root")
			r.scanner.Rewalk([]media.SourceID{src})
			synctest.Wait()
			if got := r.listed(t); !slices.Equal(got, all) {
				t.Errorf("listed %v after the shifted walk, want %v", got, all)
			}
			if got := r.confirmed(); !slices.Equal(got, []mediasource.NativeRef{movieRef(3)}) {
				t.Errorf("the shifted walk confirmed %v, want movie 3", got)
			}
			if _, ok := r.alert(sourceAlert); ok {
				t.Error("a confirmed walk raised a source alert")
			}
			r.scanner.Rewalk([]media.SourceID{src})
			synctest.Wait()
			if got := r.listed(t); !slices.Equal(got, live) {
				t.Errorf("listed %v after the next walk, want %v", got, live)
			}
			if got := r.confirmed(); !slices.Equal(got, []mediasource.NativeRef{movieRef(1)}) {
				t.Errorf("the next walk confirmed %v, want movie 1", got)
			}
		})
	})
	t.Run("consistent detects the moved total", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t, pagedFilms(mediasource.ListConsistent), daily)
			r.put(1, 5)
			r.ad.Page(2, nil)
			r.start(t)
			advance(30 * time.Second)
			r.deleteOnce()
			r.ad.took("Root")
			r.scanner.Rewalk([]media.SourceID{src})
			synctest.Wait()
			if got := r.listed(t); !slices.Equal(got, all) {
				t.Errorf("listed %v after an unfinished walk, want %v", got, all)
			}
			if _, ok := r.alert(sourceAlert); !ok {
				t.Error("an unfinished walk raised no source alert")
			}
			if n := len(r.ad.took("Root")); n != 0 {
				t.Errorf("%d Root reads, want none for a consistent kind", n)
			}
		})
	})
	t.Run("a failed confirmation keeps the root", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t, pagedFilms(mediasource.ListBestEffort), daily)
			r.put(1, 5)
			r.ad.Page(2, nil)
			r.start(t)
			advance(30 * time.Second)
			r.deleteOnce()
			r.ad.FailRoot(movieRef(3), unreachable("movie 3 read failed"))
			r.scanner.Rewalk([]media.SourceID{src})
			synctest.Wait()
			if got := r.listed(t); !slices.Equal(got, all) {
				t.Errorf("listed %v after the walk, want %v", got, all)
			}
			if got := r.confirmed(); !slices.Equal(got, []mediasource.NativeRef{movieRef(3)}) {
				t.Errorf("confirmed %v, want movie 3", got)
			}
		})
	})
}

// confirmed lists the roots read with Root since the last took("Root").
func (r *rig) confirmed() []mediasource.NativeRef {
	var out []mediasource.NativeRef
	for _, c := range r.ad.took("Root") {
		out = append(out, c.root)
	}
	return out
}

// A films page failing after page one is an unfinished kind: movie 5, gone
// from the app, does not retire, since the walk never reached its page.
func TestPageFailingMidWalkRetiresNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, pagedFilms(mediasource.ListBestEffort), daily)
		r.put(1, 5)
		r.ad.Page(2, nil)
		r.start(t)
		advance(30 * time.Second)
		r.lib.Remove(movieRef(5))
		var once sync.Once
		r.ad.Page(2, func() {
			once.Do(func() { r.ad.FailKind(media.Movie, &mediasource.SourceError{Cause: mediasource.Unreachable}) })
		})
		r.scanner.Rewalk([]media.SourceID{src})
		synctest.Wait()
		want := []string{"Movie 1", "Movie 2", "Movie 3", "Movie 4", "Movie 5"}
		if got := r.listed(t); !slices.Equal(got, want) {
			t.Errorf("listed %v after the interrupted walk, want %v", got, want)
		}
		if _, ok := r.alert(sourceAlert); !ok {
			t.Error("an interrupted walk raised no source alert")
		}
		if n := len(r.ad.took("Root")); n != 0 {
			t.Errorf("%d Root reads after an unfinished kind, want none", n)
		}
	})
}
