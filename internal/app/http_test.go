package app

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// acceptLog closes second when Accept is entered for the second time:
// http.Server marks the first connection StateNew before that call.
type acceptLog struct {
	net.Listener
	second chan struct{}
	n      atomic.Int32
}

func (a *acceptLog) Accept() (net.Conn, error) {
	if a.n.Add(1) == 2 {
		close(a.second)
	}
	return a.Listener.Accept()
}

func TestShutdownClosesSilentConnection(t *testing.T) {
	shorten(t, &httpGrace, time.Second)
	shorten(t, &drainBudget, 2*time.Second)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	al := &acceptLog{Listener: ln, second: make(chan struct{})}
	b := boot(t, "", func(c *Config) { c.Listener = al })
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", b.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	select {
	case <-al.second:
	case <-time.After(waitBudget):
		t.Fatal("the server never accepted the connection")
	}
	b.cancel()
	if err := b.wait(t); err != nil {
		t.Errorf("Run = %v with a connection that sent no request", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(waitBudget)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("read on the silent connection after the drain = %v, want EOF", err)
	}
}

func TestProbeHealthNamesTheSettingAlone(t *testing.T) {
	t.Run("not_an_address", func(t *testing.T) {
		var out bytes.Buffer
		if code := ProbeHealth(&out, "MARKER.invalid"); code != 1 {
			t.Errorf("ProbeHealth = %d, want 1", code)
		}
		if !strings.HasPrefix(out.String(), "unhealthy: OPS_LISTEN_ADDR: ") || strings.Contains(out.String(), "MARKER") {
			t.Errorf("output = %q, want a line naming OPS_LISTEN_ADDR and not its value", out.String())
		}
	})
	t.Run("refused", func(t *testing.T) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		ln.Close()
		_, port, _ := net.SplitHostPort(addr)
		var out bytes.Buffer
		if code := ProbeHealth(&out, addr); code != 1 {
			t.Errorf("ProbeHealth = %d, want 1", code)
		}
		if !strings.HasPrefix(out.String(), "unhealthy: OPS_LISTEN_ADDR: ") || strings.Contains(out.String(), port) {
			t.Errorf("output = %q, want a line naming OPS_LISTEN_ADDR and no port", out.String())
		}
	})
	t.Run("healthy", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz" {
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		var out bytes.Buffer
		if code := ProbeHealth(&out, srv.Listener.Addr().String()); code != 0 || out.Len() != 0 {
			t.Errorf("ProbeHealth = %d, %q, want 0 and no output", code, out.String())
		}
	})
}
