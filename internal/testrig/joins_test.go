package testrig

import (
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/app"
	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
)

// subfluxCode prefixes every function a subflux package defines.
const subfluxCode = "github.com/cplieger/subflux/internal/"

// subfluxGoroutines returns the stack of every goroutine but the caller's
// running subflux code or started by it. A frame is matched rather than the
// creator alone because sync.WaitGroup.Go names itself the creator.
func subfluxGoroutines() []string {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	var out []string
	for i, g := range strings.Split(string(buf), "\n\n") {
		if i == 0 {
			continue
		}
		for line := range strings.SplitSeq(g, "\n") {
			if strings.HasPrefix(strings.TrimPrefix(line, "created by "), subfluxCode) {
				out = append(out, g)
				break
			}
		}
	}
	return out
}

func TestRunJoinsEveryGoroutine(t *testing.T) {
	srv := arrtest.Load(t, sonarrRecording)
	reached := make(chan struct{}, 1)
	srv.Handle("/api/v5/rootfolder", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case reached <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	})
	r := sourceRig(t, srv.URL(), "")
	select {
	case <-reached:
	case <-time.After(readyBudget):
		t.Fatal("the media writer's root-folder fill never reached Sonarr")
	}
	if err := r.Stop(); err != nil {
		t.Fatalf("app.Run = %v", err)
	}
	var left []string
	if !within(2*time.Second, func() bool { left = subfluxGoroutines(); return len(left) == 0 }) {
		t.Errorf("app.Run returned with %d subflux goroutines running:\n\n%s", len(left), strings.Join(left, "\n\n"))
	}
}

// A Run that fails after building the media sources, here at an ops address
// another listener holds, closes them, so a probe they started does not
// outlive it.
func TestFailedRunJoinsTheSources(t *testing.T) {
	srv := arrtest.Load(t, sonarrRecording)
	r := sourceRig(t, srv.URL(), "")
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	srv.Handle("/api/v5/system/status", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	listen := func() net.Listener {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		return ln
	}
	taken, product, plain := listen(), listen(), listen()
	if err := app.Run(t.Context(), app.Config{Paths: r.Paths, HTTPS: product, Plain: plain, OpsAddr: taken.Addr().String(), LogOutput: io.Discard}); err == nil {
		t.Fatal("app.Run succeeded with its ops address taken")
	}
	var left []string
	if !within(2*time.Second, func() bool { left = subfluxGoroutines(); return len(left) == 0 }) {
		t.Errorf("the failed app.Run left %d subflux goroutines running:\n\n%s", len(left), strings.Join(left, "\n\n"))
	}
}
