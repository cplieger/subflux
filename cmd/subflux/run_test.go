package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/app"
	"github.com/cplieger/subflux/internal/buildinfo"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/testchild"
	"github.com/cplieger/subflux/internal/testrig"
)

func swapRunApp(t *testing.T, f func(context.Context, app.Config) error) {
	t.Helper()
	prev := runApp
	runApp = f
	t.Cleanup(func() { runApp = prev })
}

func TestMainExitsOneOnRunError(t *testing.T) {
	var got app.Config
	swapRunApp(t, func(_ context.Context, cfg app.Config) error {
		got = cfg
		return errtext.New("listen tcp :29310: bind: address already in use\nforged line")
	})
	var stdout, stderr strings.Builder
	if code := run(nil, &stdout, &stderr); code != 1 {
		t.Errorf("run = %d, want 1", code)
	}
	if out := stderr.String(); !strings.Contains(out, "address already in use") || strings.Count(out, "\n") != 1 {
		t.Errorf("stderr %q; want the error on one line", out)
	}
	if got.Paths != app.PathsFrom(func(string) string { return "" }) {
		t.Errorf("booted with %+v, want the default paths", got.Paths)
	}
	t.Setenv("LISTEN_ADDR", ":9443")
	t.Setenv("PLAIN_LISTEN_ADDR", ":9080")
	if _ = run(nil, &stdout, &stderr); got.HTTPSAddr != ":9443" || got.PlainAddr != ":9080" {
		t.Errorf("booted with the ports %q and %q, want the variables' own", got.HTTPSAddr, got.PlainAddr)
	}
	for value, want := range map[string]string{"": ":29311", " 127.0.0.1:9375\t": "127.0.0.1:9375"} {
		t.Setenv("OPS_LISTEN_ADDR", value)
		_ = run(nil, &stdout, &stderr)
		if got.OpsAddr != want {
			t.Errorf("OPS_LISTEN_ADDR %q booted with OpsAddr %q, want %q", value, got.OpsAddr, want)
		}
	}
	stderr.Reset()

	swapRunApp(t, func(context.Context, app.Config) error { return nil })
	if code := run(nil, &stdout, &stderr); code != 0 {
		t.Errorf("run after a clean Run = %d, want 0", code)
	}
	for _, args := range [][]string{{"bogus"}, {"health", "extra"}, {"--help", "extra"}} {
		stdout.Reset()
		stderr.Reset()
		if code := run(args, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "usage") || stdout.Len() != 0 {
			t.Errorf("run(%q) = %d, stdout %q, stderr %q; want 2 with usage on stderr", args, code, stdout.String(), stderr.String())
		}
	}
	for _, arg := range []string{"-h", "--help", "help"} {
		stdout.Reset()
		stderr.Reset()
		if code := run([]string{arg}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "usage") || stderr.Len() != 0 {
			t.Errorf("run(%q) = %d, stdout %q, stderr %q; want 0 with usage on stdout", arg, code, stdout.String(), stderr.String())
		}
	}
}

func TestHelpAndVersion(t *testing.T) {
	for _, c := range []struct {
		says string
		args []string
	}{
		{buildinfo.Version() + "\n", []string{"version"}},
		{"usage: subflux admin trusted-proxies <address or network>,...|none\n", []string{"help", "admin", "trusted-proxies"}},
		{"usage: subflux admin setup-token\n", []string{"help", "setup-token"}},
		{"usage: subflux version\n", []string{"help", "version"}},
	} {
		var stdout, stderr strings.Builder
		if code := run(c.args, &stdout, &stderr); code != 0 || !strings.HasPrefix(stdout.String(), c.says) || stderr.Len() > 0 {
			t.Errorf("run(%q) = %d, stdout %q, stderr %q; want 0 and %q", c.args, code, stdout.String(), stderr.String(), c.says)
		}
	}
	for _, v := range verbs {
		if v.Help == "" {
			t.Errorf("nothing says what %q does", v.Name)
		}
	}
	var stdout, stderr strings.Builder
	if code := run([]string{"help", "bogus"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "usage") {
		t.Errorf("help on no command = %d, %q; want 2 and the list", code, stderr.String())
	}
}

// TestHealthHelper is the health subcommand's process when the parent test
// sets SUBFLUX_HEALTH_HELPER to a data directory, which it points every path
// at, and OPS_LISTEN_ADDR to the address to probe.
func TestHealthHelper(t *testing.T) {
	dir := os.Getenv("SUBFLUX_HEALTH_HELPER")
	if dir == "" {
		t.Skip("run as TestHealthProbe's child")
	}
	paths = app.Paths{
		Store: filepath.Join(dir, "sqlite-live"), Backups: filepath.Join(dir, "backups"), Keys: filepath.Join(dir, "keys", "key"), Posters: filepath.Join(dir, "posters"), Socket: filepath.Join(dir, "admin.sock"),
		TLSDir: filepath.Join(dir, "tls"), TrustBundle: filepath.Join(dir, "tls-public", "bundle.pem"),
	}
	os.Args = []string{"subflux", "health"}
	main()
}

func TestHealthProbe(t *testing.T) {
	probe := func(t *testing.T, addr string) (int, string) {
		t.Helper()
		dir := t.TempDir()
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHealthHelper$")
		cmd.Env = append(os.Environ(), "SUBFLUX_HEALTH_HELPER="+dir, "OPS_LISTEN_ADDR="+addr, "GORACE="+testchild.GORACE())
		var stderr strings.Builder
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("health touched the data directory: %v, %v", entries, err)
		}
		return cmd.ProcessState.ExitCode(), stderr.String()
	}
	t.Run("serving", func(t *testing.T) {
		r := testrig.Start(t, testrig.Options{})
		if code, stderr := probe(t, r.OpsAddr); code != 0 || stderr != "" {
			t.Errorf("health = %d, %q; want 0 and no output", code, stderr)
		}
	})
	t.Run("draining", func(t *testing.T) {
		r, release := testrig.StartDraining(t)
		defer release()
		if code, stderr := probe(t, r.OpsAddr); code != 1 || !strings.Contains(stderr, "503") {
			t.Errorf("health while draining = %d, %q; want 1 naming the 503", code, stderr)
		}
	})
	t.Run("closed_listener", func(t *testing.T) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		closed := ln.Addr().String()
		_ = ln.Close()
		if code, stderr := probe(t, closed); code != 1 || stderr == "" {
			t.Errorf("health with nothing listening = %d, %q; want 1 with a reason", code, stderr)
		}
	})
	t.Run("address_refused", func(t *testing.T) {
		for _, addr := range []string{"MARKER.invalid", "MARKER:notaport"} {
			if code, stderr := probe(t, addr); code != 1 || !strings.Contains(stderr, "OPS_LISTEN_ADDR") || strings.Contains(stderr, "MARKER") {
				t.Errorf("health on %q = %d, %q; want 1 naming the setting and not its value", addr, code, stderr)
			}
		}
	})
	t.Run("probes_healthz", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz" {
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		if code, _ := probe(t, srv.Listener.Addr().String()); code != 0 {
			t.Errorf("health against a server answering /healthz = %d, want 0", code)
		}
	})
}
