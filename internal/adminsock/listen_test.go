package adminsock

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/go/filesafe"
	"github.com/cplieger/subflux/internal/errtext"
)

// sockPaths answers a socket directory, not yet created, and its socket,
// under a short temporary root so the path fits a sun_path.
func sockPaths(t *testing.T) (dir, path string) {
	t.Helper()
	root, err := os.MkdirTemp("", "as")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir = filepath.Join(root, "d")
	return dir, filepath.Join(dir, "s.sock")
}

func listens(t *testing.T, path string) net.Listener {
	t.Helper()
	ln, err := Listen(path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func dials(t *testing.T, path string) {
	t.Helper()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial the socket: %v", err)
	}
	_ = c.Close()
}

func TestListenCustody(t *testing.T) {
	t.Run("a fresh directory is 0700 and the socket 0600", func(t *testing.T) {
		dir, path := sockPaths(t)
		listens(t, path)
		for p, want := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
			fi, err := os.Lstat(p)
			if err != nil {
				t.Fatal(err)
			}
			if got := fi.Mode().Perm(); got != want {
				t.Errorf("%s mode = %v, want %v", filepath.Base(p), got, want)
			}
		}
		dials(t, path)
	})
	t.Run("a file at the path that is no socket is refused and left alone", func(t *testing.T) {
		dir, path := sockPaths(t)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("kept"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Listen(path, slog.New(slog.DiscardHandler)); err == nil {
			t.Fatal("Listen bound over a regular file")
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != "kept" {
			t.Errorf("the file at the path = %q, %v; want it unchanged", b, err)
		}
	})
	t.Run("a leftover socket of a dead process is removed and bound", func(t *testing.T) {
		dir, path := sockPaths(t)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		old, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", path)
		if err != nil {
			t.Fatal(err)
		}
		old.(*net.UnixListener).SetUnlinkOnClose(false)
		_ = old.Close()
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("the abandoned socket file is gone: %v", err)
		}
		listens(t, path)
		dials(t, path)
	})
	t.Run("a directory others can only read is served with one warning", func(t *testing.T) {
		dir, path := sockPaths(t)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		var logs bytes.Buffer
		ln, err := Listen(path, slog.New(slog.NewJSONHandler(&logs, nil)))
		if err != nil {
			t.Fatalf("Listen: %v, want the 0750 directory served", err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		dials(t, path)
		warns := 0
		for line := range bytes.Lines(logs.Bytes()) {
			var rec map[string]any
			if err := json.Unmarshal(line, &rec); err != nil {
				t.Fatalf("log line %q: %v", line, err)
			}
			if rec[slog.LevelKey] == slog.LevelWarn.String() {
				warns++
			}
			for k, v := range rec {
				if s, ok := v.(string); ok && strings.Contains(s, dir) {
					t.Errorf("log field %s names the directory: %q", k, s)
				}
			}
		}
		if warns != 1 {
			t.Errorf("Listen logged %d warnings, want 1:\n%s", warns, logs.String())
		}
	})
	for _, mode := range []os.FileMode{0o770, 0o707} {
		t.Run("a "+mode.String()+" directory is refused unchanged", func(t *testing.T) {
			dir, path := sockPaths(t)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, mode); err != nil {
				t.Fatal(err)
			}
			_, err := Listen(path, slog.New(slog.DiscardHandler))
			if !errors.Is(err, filesafe.ErrNoCustody) {
				t.Errorf("Listen: %v, want ErrNoCustody", err)
			}
			if said := errtext.Line(err); !strings.Contains(said, "the admin socket's directory or lock file is not under this server's exclusive control") {
				t.Errorf("Listen words = %q, want the custody sentence", said)
			}
			fi, err := os.Lstat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := fi.Mode().Perm(); got != mode {
				t.Errorf("the refused directory's mode = %v, want %v unchanged", got, mode)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the socket path in a refused directory: Lstat error %v, want not-exist", err)
			}
		})
	}
	t.Run("a symlinked directory is refused", func(t *testing.T) {
		dir, path := sockPaths(t)
		target := dir + "-target"
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, dir); err != nil {
			t.Fatal(err)
		}
		if _, err := Listen(path, slog.New(slog.DiscardHandler)); !errors.Is(err, filesafe.ErrSymlinkTarget) {
			t.Errorf("Listen: %v, want ErrSymlinkTarget", err)
		}
	})
	t.Run("a directory of another owner is refused", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("needs root to chown; the mode and symlink cases are its unprivileged witnesses")
		}
		dir, path := sockPaths(t)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(dir, 65534, 65534); err != nil {
			t.Fatal(err)
		}
		if _, err := Listen(path, slog.New(slog.DiscardHandler)); !errors.Is(err, filesafe.ErrNotOwned) {
			t.Errorf("Listen: %v, want ErrNotOwned", err)
		}
	})
}
