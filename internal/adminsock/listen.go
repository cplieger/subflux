package adminsock

import (
	"errors"
	"log/slog"
	"net"
	"syscall"

	"github.com/cplieger/go/filesafe"
	"github.com/cplieger/go/ownersock"
	"github.com/cplieger/subflux/internal/errtext"
)

// Path is the container's socket, in a directory of its own.
const Path = "/tmp/subflux-admin/admin.sock"

// Listen binds the socket at path through ownersock: its directory is
// created 0700, and a symlink, a foreign owner, or a directory or lock file
// another user or a group can modify is refused; a directory others can only
// read and search is served with one warning on logger. The socket is 0600,
// and a connection from any uid but this process's is closed before a byte
// is read and logged on logger.
func Listen(path string, logger *slog.Logger) (net.Listener, error) {
	ln, err := ownersock.Listen(ownersock.Config{Path: path, Logger: logger})
	if err != nil {
		return nil, errtext.Wrap(err, listenWords)
	}
	return ln, nil
}

var listenSentinels = []struct {
	err   error
	words errtext.Said
}{
	{filesafe.ErrNoCustody, errtext.Say("another user or a group can modify the admin socket's directory or its lock file")},
	{filesafe.ErrNotOwned, errtext.Say("another user owns the admin socket's directory")},
	{filesafe.ErrSymlinkTarget, errtext.Say("the admin socket's directory is a symlink")},
	{filesafe.ErrNotDirectory, errtext.Say("the admin socket's directory is not a directory")},
	{filesafe.ErrLeaseHeld, errtext.Say("another start holds the admin socket's lock")},
}

// listenWords is the words of a Listen refusal: a filesafe sentinel's, else
// an errno's, else one sentence for the refusals ownersock gives no
// sentinel (a server already listening, a file that is no socket, a path
// too long).
func listenWords(err error) (errtext.Said, bool) {
	for _, n := range listenSentinels {
		if errors.Is(err, n.err) {
			return n.words, true
		}
	}
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return errtext.Say("could not bind the admin socket: %s", errtext.Own(e.Error())), true
	}
	return errtext.Say("the admin socket's path is refused: a server already listens on it, it is a file that is no socket, or it is too long"), true
}
