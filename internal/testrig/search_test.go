package testrig

import (
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/statedb"
)

// fireflySite is Gestdown listing one subtitle, for Firefly S01E01.
func fireflySite(asked *atomic.Int32) http.Handler {
	answers := map[string]string{
		"/shows/external/tvdb/78874": `{"shows":[{"id":"firefly"}]}`,
		"/shows/firefly/1/en":        `{"episodes":[{"number":1,"subtitles":[{"subtitleId":"s1","version":"WEBDL-FLUX","completed":true,"downloadUri":"/subtitles/download/s1"}]}]}`,
		"/subtitles/download/s1":     bbSRT,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		body, ok := answers[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	})
}

// TestRigSearchSwitch: with search.enabled left out no site is asked for a
// queued video; a save turning it on saves its subtitle and counts it, and
// one turning it off again leaves the next work queued.
func TestRigSearchSwitch(t *testing.T) {
	srv := arrtest.Load(t, sonarrRecording)
	countRescans(srv, nil)
	url := srv.Start(t)
	var asked atomic.Int32
	ctx := providertest.Serve(t, t.Context(), fireflySite(&asked), "api.gestdown.info")
	m := startMediaRig(t, ctx, url, true, nil)
	inst := m.firefly(t)
	queue := func() {
		t.Helper()
		if err := m.store.EnqueueWork(t.Context(), []statedb.InstanceID{inst}, statedb.Import); err != nil {
			t.Fatal(err)
		}
	}
	section := mediaLanguages + sourceSection(url, m.root) + "providers: {gestdown: {}}\n"
	save(t, m.Rig, section)
	queue()
	time.Sleep(500 * time.Millisecond)
	if n := asked.Load(); n != 0 {
		t.Fatalf("the site was asked %d times with search.enabled left out", n)
	}

	save(t, m.Rig, section+"search: {enabled: true}\n")
	if !eventually(func() bool { return metric(t, m.Rig, "subflux_subtitles_saved_total 1") }) {
		t.Fatalf("no subtitle was saved after the switch, %d requests to the site", asked.Load())
	}
	if got, _ := filepath.Glob(filepath.Join(filepath.Dir(m.video), "*.srt")); len(got) != 1 || !strings.HasSuffix(got[0], "-FLUX.en.srt") {
		t.Errorf("beside the video: %q, want its one English subtitle", got)
	}

	save(t, m.Rig, section+"search: {enabled: false}\n")
	time.Sleep(500 * time.Millisecond)
	queue()
	time.Sleep(500 * time.Millisecond)
	if ws, err := m.store.NextWork(t.Context(), 1); err != nil || len(ws) != 1 || ws[0].Inst != inst {
		t.Errorf("queued %+v, %v after the switch went off, want the video's work left waiting", ws, err)
	}
}
