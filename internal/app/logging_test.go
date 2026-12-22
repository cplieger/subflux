package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/logtest"
	"github.com/cplieger/subflux/internal/settings"
)

func TestBootLoggingFollowsServerSection(t *testing.T) {
	t.Run("failed_file_keeps_text", func(t *testing.T) {
		out := &syncBuffer{}
		boot(t, "server:\n  log_format: text\nbogus: 1\n"+validLanguages, func(c *Config) { c.LogOutput = out })
		got := out.String()
		if !strings.Contains(got, "level=WARN") || !strings.Contains(got, "msg=\"settings failed to load") || strings.Contains(got, "{\"time\"") {
			t.Errorf("a Failed file with log_format text logged:\n%s", got)
		}
		if !strings.Contains(got, "fields=bogus") {
			t.Errorf("the failure line does not name the path:\n%s", got)
		}
	})
	t.Run("broken_server_section_logs_json_at_info", func(t *testing.T) {
		out := &syncBuffer{}
		boot(t, "server:\n  log_level: debug\n  log_format: yaml\n", func(c *Config) { c.LogOutput = out })
		slog.Debug("probe-debug")
		got := out.String()
		if !slices.ContainsFunc(logtest.Records(t, []byte(got)), func(r map[string]any) bool { return r["level"] == "WARN" }) {
			t.Errorf("a broken server section logged:\n%s", got)
		}
		if strings.Contains(got, "probe-debug") {
			t.Error("a broken server section's debug level was applied")
		}
	})
	t.Run("captured_logger_follows_a_save", func(t *testing.T) {
		out := &syncBuffer{}
		b := boot(t, "", func(c *Config) { c.LogOutput = out })
		captured := slog.Default()
		if captured.Enabled(context.Background(), slog.LevelDebug) {
			t.Fatal("DEBUG enabled before the save")
		}
		saveText(t, b.svc, "server:\n  log_level: debug\n"+validLanguages)
		if !eventually(func() bool { return captured.Enabled(context.Background(), slog.LevelDebug) }) {
			t.Fatal("a logger captured before the save never reached DEBUG")
		}
		captured.Debug("probe-after-save")
		if !strings.Contains(out.String(), "probe-after-save") {
			t.Errorf("the captured logger's DEBUG line is missing:\n%s", out.String())
		}
	})
}

// TestLoggingWithholdsUnsolicitedBytes drives net/http's idle-connection line
// through the handler setupLogging installs: a server that writes bytes on an
// idle client connection gets their count logged, never the bytes.
func TestLoggingWithholdsUnsolicitedBytes(t *testing.T) {
	// Not parallel: setupLogging replaces the slog default and the log package's output.
	prevLogger, prevWriter, prevFlags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(prevLogger)
		log.SetOutput(prevWriter)
		log.SetFlags(prevFlags)
	})
	out := &syncBuffer{}
	setupLogging(settings.Snapshot{}, out)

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
