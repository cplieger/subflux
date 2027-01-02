package app

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/core/slogx"
	"github.com/cplieger/subflux/internal/settings"
)

// TestLogSetting: the level and the form of the log are those of the settings, at a start and
// at once after a save.
func TestLogSetting(t *testing.T) {
	out := &syncBuffer{}
	save := func(s *stores, to settings.Log) {
		put(t, s.library.DB(), s.settings.Log, func(l *settings.Log) { *l = to })
	}
	b := boot(t, func(s *stores) { save(s, settings.Log{Level: "warn", Format: "text"}) }, func(c *Config) { c.LogOutput = out })
	captured := slog.Default()
	captured.Warn("probe-of-the-start")
	if got := out.String(); !strings.Contains(got, "level=WARN msg=probe-of-the-start") || strings.Contains(got, "app.server.started") {
		t.Errorf("a start with the level warn in text logged:\n%s", got)
	}
	save(b.stores, settings.Log{Level: "debug", Format: "json"})
	if !eventually(func() bool {
		captured.Debug("probe-after-save")
		return strings.Contains(out.String(), `"level":"DEBUG","msg":"probe-after-save"`)
	}) {
		t.Errorf("a logger from before the save has no line at DEBUG in JSON:\n%s", out.String())
	}
}

// TestLoggingWithholdsUnsolicitedBytes drives net/http's idle-connection line
// through the handler Run installs: a server that writes bytes on an
// idle client connection gets their count logged, never the bytes.
func TestLoggingWithholdsUnsolicitedBytes(t *testing.T) {
	// Not parallel: slogx.Setup replaces the slog default and the log package's output.
	prevLogger, prevWriter, prevFlags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(prevLogger)
		log.SetOutput(prevWriter)
		log.SetFlags(prevFlags)
	})
	out := &syncBuffer{}
	slogx.Setup(slogx.Options{Output: out, Format: slogx.JSON, Level: slog.LevelInfo})

	const marker = "token-echoed-by-upstream"
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	served := make(chan struct{})
	go func() {
		defer close(served)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		for {
			line, err := br.ReadString('\n')
			if err != nil || line == "\r\n" {
				break
			}
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
		time.Sleep(50 * time.Millisecond) // let the client's connection go idle first
		_, _ = io.WriteString(conn, marker)
		_, _ = io.Copy(io.Discard, conn) // hold the connection until the client closes it
	}()

	transport := &http.Transport{}
	client := &http.Client{Transport: transport, Timeout: waitBudget}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String()+"/", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	const line = "Unsolicited response received on idle HTTP channel starting with "
	logged := eventually(func() bool { return strings.Contains(out.String(), line) })
	transport.CloseIdleConnections()
	<-served
	got := out.String()
	if !logged {
		t.Fatalf("net/http logged no unsolicited-response line:\n%s", got)
	}
	if strings.Contains(got, marker) {
		t.Errorf("the upstream's bytes reached the log:\n%s", got)
	}
	if want := fmt.Sprintf("%s[%d bytes]", line, len(marker)); !strings.Contains(got, want) {
		t.Errorf("the log does not hold %q:\n%s", want, got)
	}
}
