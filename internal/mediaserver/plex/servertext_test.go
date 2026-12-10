package plex

import (
	"bufio"
	"bytes"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// TestServerTextStaysOut: a Plex answering 503 with its own reason phrase
// fails the call through newPlex's own client, retries and logger, and the
// media_server alert, the Labels Err and every log record at debug level,
// the index build's failure among them, name the status and not the phrase.
func TestServerTextStaysOut(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				for {
					req, err := http.ReadRequest(r)
					if err != nil {
						return
					}
					_ = req.Body.Close()
					if _, err := conn.Write([]byte("HTTP/1.1 503 MARKER\r\nContent-Length: 0\r\n\r\n")); err != nil {
						return
					}
				}
			}()
		}
	}()
	url := "http://" + ln.Addr().String()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	capture.SwapDefault(t, logger)
	kind := mediaserver.AdapterKind{Type: "plex", Schema: schema, New: newAdapter}
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	deps := mediasource.Deps{Logger: logger}
	s, err := mediaserver.NewSet([]mediaserver.AdapterKind{kind}, []mediaserver.Config{plexConfig("plex", url, testToken)}, deps, st)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(t.Context()) })

	if err := s.Ping(t.Context(), "plex"); err == nil {
		t.Fatal("Ping against a 503 succeeded")
	}
	snap, _ := st.Snapshot()
	i := slices.IndexFunc(snap.Alerts, func(a status.Alert) bool { return a.Source == status.MediaServerAlert("plex") })
	if i < 0 || !strings.Contains(snap.Alerts[i].Text, "503") || strings.Contains(snap.Alerts[i].Text, "MARKER") {
		t.Errorf("alerts %+v, want plex's naming 503 and no server text", snap.Alerts)
	}
	labels, err := s.Labels(t.Context(), showPath)
	if err != nil || len(labels) != 1 || !strings.Contains(labels[0].Err, "503") || strings.Contains(labels[0].Err, "MARKER") {
		t.Errorf("Labels = %+v, %v; want plex's Err naming 503 and no server text", labels, err)
	}
	if !strings.Contains(logs.String(), "building the path index failed") || !strings.Contains(logs.String(), "503") {
		t.Errorf("logs %q lack the index build's failure naming 503", logs.String())
	}
	if strings.Contains(logs.String(), "MARKER") {
		t.Errorf("logs %q hold the server's text", logs.String())
	}
}

// TestServerKeysStayOut: a section or rating key Plex answered is shown only
// as digits, so a key echoing a credential fails the walk, the item read and
// the refresh without reaching their errors.
func TestServerKeysStayOut(t *testing.T) {
	const marker = "MARKERa1b2c3d4"
	synctest.Test(t, func(t *testing.T) {
		f := newFakePlex()
		f.addSection("2", "show")
		now := time.Now().Unix()
		f.put("2", row("key-"+marker, "episode", now-3600, now-3600, showPath))
		a := inProcess(t, f)
		if keys, err := locate(t, a, showPath, time.Minute); err != nil || len(keys) != 1 {
			t.Fatalf("locate = %v %v, want the marked key", keys, err)
		}
		_, confirmErr := a.confirm(t.Context(), "key-"+marker, showPath)
		refreshErr := a.Refresh(t.Context(), showPath)
		f.addSection(marker, "show")
		_, walkErr := a.walk(t.Context())
		for name, err := range map[string]error{"walk": walkErr, "confirm": confirmErr, "refresh": refreshErr} {
			if line := errtext.Line(err); err == nil || strings.Contains(line, marker) || !strings.Contains(line, " ?") {
				t.Errorf("%s: %q, want a failure showing the key as ?", name, line)
			}
		}
	})
}
