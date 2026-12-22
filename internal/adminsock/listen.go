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

// Listen binds the socket at path through ownersock.Listen, whose doc says
// which directories and lock files it refuses and which it serves with a
// warning on logger, and words a refusal for the operator.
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
	{filesafe.ErrNoCustody, errtext.Say("the admin socket's directory or lock file is not under this server's exclusive control")},
	{filesafe.ErrNotOwned, errtext.Say("another user owns the admin socket's directory")},
	{filesafe.ErrSymlinkTarget, errtext.Say("the admin socket's directory is a symlink")},
	{filesafe.ErrNotDirectory, errtext.Say("the admin socket's directory is not a directory")},
	{filesafe.ErrLeaseHeld, errtext.Say("the admin socket's lock was still held by another process after waiting")},
}

// listenWords is the words of a Listen refusal: a filesafe sentinel's, else
// an errno's, else one sentence for the refusals ownersock gives no
// sentinel.
func listenWords(err error) (errtext.Said, bool) {
	for _, n := range listenSentinels {
		if errors.Is(err, n.err) {
			return n.words, true
		}
	}
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return errtext.Say("could not bind the admin socket: %s", errtext.Own(e.Error())), true
	}
	return errtext.Say("the admin socket's path is refused: a server may already listen on it, a file there may be no socket, or the path may be unusable"), true
}
