package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg/ffmpegtest"
)

// answer is what one preview call got.
type answer struct {
	err         error
	contentType string
	body        []byte
	status      int
}

func (r *rig) preview(server *httptest.Server, target string) <-chan answer {
	out := make(chan answer, 1)
	go func() {
		res, err := server.Client().Get(server.URL + target)
		if err != nil {
			out <- answer{err: err}
			return
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		out <- answer{status: res.StatusCode, contentType: res.Header.Get("Content-Type"), body: b, err: err}
	}()
	return out
}

func wait(t *testing.T, a <-chan answer) answer {
	t.Helper()
	select {
	case got := <-a:
		return got
	case <-time.After(20 * time.Second):
		t.Fatal("the preview does not end")
		return answer{}
	}
}

// serve answers over a real connection, with the test binary as ffmpeg.
func (r *rig) serve() *httptest.Server {
	ffmpegtest.OnPath(r.t, "ffmpeg", "ffprobe")
	server := httptest.NewServer(r.api)
	r.t.Cleanup(server.Close)
	return server
}

func TestPreview(t *testing.T) {
	r := newRig(t)
	target := "/api/instances/" + r.beside().String() + "/preview"
	server := r.serve()
	ffmpegtest.UseFor(t, ffmpegtest.Preview, "echo-video")
	if got := wait(t, r.preview(server, target+"?from_ms=1000")); got.err != nil || got.status != http.StatusOK || got.contentType != "video/mp4" || string(got.body) != "video" {
		t.Errorf("the preview: %+v, want the video's bytes as video/mp4", got)
	}
	for bad, want := range map[string]struct {
		code   string
		status int
	}{"/api/instances/99/preview": {"instance_unknown", http.StatusNotFound}, target + "?from_ms=86400001": {"bad_query", http.StatusBadRequest}} {
		got := wait(t, r.preview(server, bad))
		if e, err := httpwire.DecodeEnvelope(got.body); err != nil || got.status != want.status || string(e.Code) != want.code {
			t.Errorf("%s = %d %s, want %d %s", bad, got.status, got.body, want.status, want.code)
		}
	}
}

// TestPreviewSaysThatItsShareIsGone: a refusal of the writer reaches the client
// with its code, not as an internal error.
func TestPreviewSaysThatItsShareIsGone(t *testing.T) {
	empty := t.TempDir()
	r := newRig(t, t.TempDir(), empty)
	r.report(sonarr, series("7", "Ex", 1), episode(1, empty+"/1.mkv"))
	rows, err := r.db.Copies(t.Context(), keyOf(t, "tvdb-1-s01e01"))
	r.must(err)
	got := wait(t, r.preview(r.serve(), "/api/instances/"+rows[0].Inst.String()+"/preview"))
	if e, err := httpwire.DecodeEnvelope(got.body); err != nil || got.status != http.StatusServiceUnavailable || e.Code != "media_root_unavailable" {
		t.Errorf("a share that is not mounted: %d %s, want 503 media_root_unavailable", got.status, got.body)
	}
}

func TestNewPreviewEndsTheEarlierOneOfTheSameUser(t *testing.T) {
	r := newRig(t)
	target := "/api/instances/" + r.beside().String() + "/preview"
	server := r.serve()
	calls := ffmpegtest.Calls(t)
	ffmpegtest.UseFor(t, ffmpegtest.Preview, "hang")
	first := r.preview(server, target)
	for began := time.Now(); calls(ffmpegtest.Preview) == 0; time.Sleep(time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatal("the first preview does not begin")
		}
	}
	ffmpegtest.UseFor(t, ffmpegtest.Preview, "echo-video")
	if second := wait(t, r.preview(server, target)); second.status != http.StatusOK {
		t.Errorf("the second preview: %+v", second)
	}
	got := wait(t, first)
	if e, err := httpwire.DecodeEnvelope(got.body); err != nil || got.status != http.StatusConflict || e.Code != "preview_replaced" {
		t.Errorf("the first one ends with %+v, want 409 preview_replaced", got)
	}
}
