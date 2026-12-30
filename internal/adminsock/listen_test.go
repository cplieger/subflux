package adminsock

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/cplieger/go/core/filesafe"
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

// TestListenRefusal: what ownersock refuses comes in subflux's words, and names no path.
func TestListenRefusal(t *testing.T) {
	dir, path := sockPaths(t)
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	_, err := Listen(path, slog.New(slog.DiscardHandler))
	if !errors.Is(err, filesafe.ErrSymlinkTarget) {
		t.Errorf("Listen: %v, want ErrSymlinkTarget", err)
	}
	if said := errtext.Line(err); said != "the admin socket's directory or lock file is a symlink" {
		t.Errorf("Listen words = %q, want the symlink sentence", said)
	}
}

// TestListenWords pins the words of each listenSentinels row, the errno arm
// and the fallback, including refusals a test cannot cause cheaply: a lease
// held past the 10-second wait, a race and an unsynced parent.
func TestListenWords(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"owner", filesafe.ErrNotOwned, "another user owns the admin socket's directory or lock file"},
		{"symlink", filesafe.ErrSymlinkTarget, "the admin socket's directory or lock file is a symlink"},
		{"symlink swapped in during the lease", errors.Join(filesafe.ErrSymlinkTarget, filesafe.ErrRaced), "the admin socket's directory or lock file is a symlink"},
		{"not a directory", filesafe.ErrNotDirectory, "the admin socket's directory is not a directory"},
		{"lock file not regular", filesafe.ErrNotRegular, "the admin socket's lock file is not a regular file"},
		{"race", filesafe.ErrRaced, "the admin socket's directory or lock file changed while it was checked; a restart tries again"},
		{"parent not synced", filesafe.ErrParentNotSynced, "the parent of the admin socket's directory could not be flushed to disk; a restart tries again"},
		{"lease wait", filesafe.ErrLeaseHeld, "timed out waiting for the admin socket's lock"},
		{"errno", &os.PathError{Op: "open", Path: "/MARKER", Err: syscall.EACCES}, "could not set up the admin socket: permission denied"},
		{"fallback", errors.New("MARKER: a server is already listening on the socket path"), "the admin socket's path is refused: a server may already listen on it, a file there may be no socket, or the path may be unusable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := errtext.Wrap(fmt.Errorf("MARKER: %w", tc.err), listenWords)
			if got := errtext.Line(err); got != tc.want {
				t.Errorf("words = %q, want %q", got, tc.want)
			}
		})
	}
}
