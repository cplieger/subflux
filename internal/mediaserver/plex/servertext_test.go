package plex

import (
	"bufio"
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/plexapi/v4"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// TestServerTextStaysOut: a Plex answering 503 with its own reason phrase
// fails the call through newPlex's own client, retries and logger, and the
// media_server alert, the Labels Err and every log record at debug level
// name the status and not the phrase.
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
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	deps := mediasource.Deps{Logger: logger}
	roots := func(context.Context) ([]string, []media.SourceID) { return []string{"/media/movies"}, nil }
	s, err := mediaserver.NewSet([]mediaserver.AdapterKind{Kind}, []mediaserver.Config{plexConfig("plex", url, testToken)}, deps, st, roots, mediaserver.OSDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Activate()
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })

	if err := s.Ping(t.Context(), "plex"); err == nil || strings.Contains(err.Error(), "MARKER") {
		t.Fatalf("Ping against a 503 = %v, want a failure without the server's text", err)
	}
	if state, raised := alert(st); !raised || state != status.StateUnreachable {
		t.Errorf("alert %q %v, want plex unreachable", state, raised)
	}
	labels, err := s.Labels(t.Context(), localProbe)
	if err != nil || len(labels) != 1 || labels[0].Err != "media server plex: folder read failed: the server answered 503 Service Unavailable" {
		t.Errorf("Labels = %+v, %v; want plex's Err naming 503 and no server text", labels, err)
	}
	if strings.Contains(logs.String(), "MARKER") {
		t.Errorf("logs %q hold the server's text", logs.String())
	}
}

func alert(st *status.Store) (string, bool) {
	snap, _ := st.Snapshot()
	i := slices.IndexFunc(snap.Conditions, func(c health.Condition) bool {
		return c.Code == string(status.CodeMediaServer) && c.ID == "plex"
	})
	if i < 0 {
		return "", false
	}
	state, _ := snap.Conditions[i].Facts.Text(status.FactState)
	return state, true
}

// TestServerKeysStayOut: a section or rating key Plex answered never
// reaches an error: plexapi refuses a key breaking its rule before sending,
// and the Set words the refusal as its own.
func TestServerKeysStayOut(t *testing.T) {
	const marker = "MARKERa1b2c3d4"
	for name, f := range map[string]func() *fakePlex{
		"a section key": func() *fakePlex {
			f := newFakePlex()
			f.addSection("key-"+marker, plexapi.SectionTypeMovie, "/data/plexmedia/movies")
			return f
		},
		"a rating key": func() *fakePlex {
			f := newFakePlex()
			f.addSection("1", plexapi.SectionTypeMovie, "/data/plexmedia/movies")
			f.put("1", row("key-"+marker, "movie", probeMovie))
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, st := setOver(t, inProcess(t, f()), "/media/movies")
			err := s.Refresh(t.Context(), "plex", localProbe)
			labels, lerr := s.Labels(t.Context(), localProbe)
			if err == nil || lerr != nil || len(labels) != 1 || labels[0].Err == "" {
				t.Fatalf("Refresh = %v, Labels = %+v %v; want both to fail", err, labels, lerr)
			}
			text, _ := alert(st)
			for what, got := range map[string]string{"refresh": errtext.Line(err), "labels": labels[0].Err, "alert": text} {
				if strings.Contains(got, marker) {
					t.Errorf("%s: %q holds the key", what, got)
				}
			}
		})
	}
}
