package server_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg/ffmpegtest"
	"github.com/cplieger/subflux/internal/wirespec"
)

// answer is what one preview call got.
type answer struct {
	err         error
	contentType string
	body        []byte
	status      int
}

func preview(server *httptest.Server, target string) <-chan answer {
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
	if got := wait(t, preview(server, target+"?from_ms=1000")); got.err != nil || got.status != http.StatusOK || got.contentType != "video/mp4" || string(got.body) != "video" {
		t.Errorf("the preview: %+v, want the video's bytes as video/mp4", got)
	}
	for bad, want := range map[string]struct {
		code   string
		status int
	}{"/api/instances/99/preview": {"instance_unknown", http.StatusNotFound}, target + "?from_ms=86400001": {"bad_query", http.StatusBadRequest}} {
		got := wait(t, preview(server, bad))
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
	got := wait(t, preview(r.serve(), "/api/instances/"+rows[0].Inst.String()+"/preview"))
	if e, err := httpwire.DecodeEnvelope(got.body); err != nil || got.status != http.StatusServiceUnavailable || e.Code != "media_root_unavailable" {
		t.Errorf("a share that is not mounted: %d %s, want 503 media_root_unavailable", got.status, got.body)
	}
}

// flood opens a preview that never ends and answers its status line; the client
// reads no more after it.
func (r *rig) flood(server *httptest.Server, target string) string {
	r.t.Helper()
	c, err := net.Dial("tcp", server.Listener.Addr().String())
	r.must(err)
	r.t.Cleanup(func() { _ = c.Close() })
	r.must(c.(*net.TCPConn).SetReadBuffer(4096))
	r.must(c.SetReadDeadline(time.Now().Add(20 * time.Second)))
	_, err = io.WriteString(c, "GET "+target+" HTTP/1.1\r\nHost: x\r\n\r\n")
	r.must(err)
	status, err := bufio.NewReaderSize(c, 16).ReadString('\n')
	r.must(err)
	return strings.TrimSpace(status)
}

// TestSeekIsNeverRefused: somebody else holds one of the two places, and this
// user begins one preview after another while the last one waits for a client
// that reads no more.
func TestSeekIsNeverRefused(t *testing.T) {
	r := newRig(t)
	target := "/api/instances/" + r.beside().String() + "/preview"
	server := r.serve()
	ffmpegtest.UseFor(t, ffmpegtest.Preview, "stdout-flood")
	began := time.Now()
	r.caller.Owner = 8
	if got := r.flood(server, target); got != "HTTP/1.1 200 OK" {
		t.Fatalf("the other user: %s", got)
	}
	r.caller.Owner = 7
	for i := range 5 {
		if got := r.flood(server, target); got != "HTTP/1.1 200 OK" {
			t.Errorf("preview %d: %s, want 200", i+1, got)
		}
	}
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("six previews took %v: one waits for a client that has stopped reading", took)
	}
}

func TestPreviewOfWhatIsNoVideo(t *testing.T) {
	r := newRig(t)
	target := "/api/instances/" + r.beside().String() + "/preview"
	server := r.serve()
	for behaviour, want := range map[string]struct {
		code   string
		status int
	}{"fail": {"video_unreadable", http.StatusUnprocessableEntity}, "pcm:0": {"preview_range", http.StatusBadRequest}} {
		ffmpegtest.UseFor(t, ffmpegtest.Preview, behaviour)
		got := wait(t, preview(server, target))
		if e, err := httpwire.DecodeEnvelope(got.body); err != nil || got.status != want.status || string(e.Code) != want.code {
			t.Errorf("ffmpeg that does %s: %d %s, want %d %s", behaviour, got.status, got.body, want.status, want.code)
		}
	}
	r.must(os.Remove(filepath.Join(r.media, "1.mkv")))
	got := wait(t, preview(server, target))
	if e, err := httpwire.DecodeEnvelope(got.body); err != nil || got.status != http.StatusConflict || e.Code != "video_gone" {
		t.Errorf("a video that has gone: %d %s, want 409 video_gone", got.status, got.body)
	}
}

func TestNewPreviewEndsTheEarlierOneOfTheSameUser(t *testing.T) {
	for _, http2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("HTTP/2 %v", http2), func(t *testing.T) { testReplaced(t, http2) })
	}
}

func testReplaced(t *testing.T, http2 bool) {
	r := newRig(t)
	target := "/api/instances/" + r.beside().String() + "/preview"
	server := r.serve()
	if http2 {
		server = httptest.NewUnstartedServer(r.api)
		server.EnableHTTP2 = true
		server.StartTLS()
		t.Cleanup(server.Close)
	}
	calls := ffmpegtest.Calls(t)
	ffmpegtest.UseFor(t, ffmpegtest.Preview, "hang")
	first := preview(server, target)
	for began := time.Now(); calls(ffmpegtest.Preview) == 0; time.Sleep(time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatal("the first preview does not begin")
		}
	}
	ffmpegtest.UseFor(t, ffmpegtest.Preview, "echo-video")
	if second := wait(t, preview(server, target)); second.status != http.StatusOK {
		t.Errorf("the second preview: %+v", second)
	}
	got := wait(t, first)
	if e, err := httpwire.DecodeEnvelope(got.body); err != nil || got.status != http.StatusConflict || e.Code != "preview_replaced" {
		t.Errorf("the first one ends with %+v, want 409 preview_replaced", got)
	}
}

// TestSpeech: a page hears when somebody speaks in a piece of the video, and why not.
func TestSpeech(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(1, r.file("1.mkv", "video")))
	rows, err := r.db.Copies(t.Context(), keyOf(t, "tvdb-1-s01e01"))
	r.must(err)
	ffmpegtest.OnPath(t, "ffmpeg", "ffprobe")
	ffmpegtest.UseSpeech(t, []subsync.Span{{StartMs: 1000, EndMs: 3000}}, 6000)
	target := "/api/instances/" + rows[0].Inst.String() + "/speech"
	got := get[wirespec.SpeechDoc](r, "instances.speech", target+"?from_ms=60000&length_ms=6000").Spans
	if len(got) != 1 || got[0].StartMs < 60_700 || got[0].StartMs > 61_300 || got[0].EndMs < 62_700 || got[0].EndMs > 63_500 {
		t.Errorf("%+v, want one stretch from about 61 to 63 s", got)
	}
	ffmpegtest.UseFor(t, ffmpegtest.PCM, "fail")
	for target, want := range map[string]string{target: "sound_unreadable", target + "?from_ms=90000000": "bad_query", "/api/instances/99/speech": "instance_unknown"} {
		if code, e := r.call("instances.speech", http.MethodGet, target, "", nil); string(e.Code) != want {
			t.Errorf("%s = %d %s, want %s", target, code, e.Code, want)
		}
	}
}
