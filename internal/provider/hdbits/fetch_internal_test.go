package hdbits

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/cplieger/go/core/slogx/capture"
	"golang.org/x/sync/singleflight"
)

// TestSharedDownloadPanic pins that a download panicking under singleflight
// fails every waiter, and that neither their errors nor a log holds the
// panic's value.
func TestSharedDownloadPanic(t *testing.T) {
	const marker = "MARKERa1b2c3d4"
	log, rec := capture.New()
	capture.SwapDefault(t, log)
	synctest.Test(t, func(t *testing.T) {
		var g singleflight.Group
		release := make(chan struct{})
		errs := make([]error, 2)
		shared := make([]bool, 2)
		done := make(chan int, 2)
		for i := range 2 {
			go func() {
				_, errs[i], shared[i] = g.Do("344222", recovered(func() ([]byte, error) {
					<-release
					panic(errors.New("GET https://hdbits.org/getdox.php?passkey=" + marker))
				}))
				done <- i
			}()
			synctest.Wait()
		}
		close(release)
		<-done
		<-done
		for i, err := range errs {
			if err == nil || strings.Contains(err.Error(), marker) {
				t.Errorf("caller %d: %v, want a failure without the panic value", i, err)
			}
		}
		if !shared[0] || !shared[1] {
			t.Errorf("shared %v, want both callers on one download", shared)
		}
	})
	if v, ok := rec.AttrValue("an HDBits download panicked", "panic_type"); !ok || v != "*errors.errorString" {
		t.Errorf("panic_type = %q, %v; want the logged panic's type", v, ok)
	}
	for _, r := range rec.Records() {
		r.Attrs(func(a slog.Attr) bool {
			if strings.Contains(a.Value.String(), marker) {
				t.Errorf("%s: %s=%s holds the panic value", r.Message, a.Key, a.Value)
			}
			return true
		})
	}
}
