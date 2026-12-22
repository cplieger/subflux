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
// which directories and lock files it refuses, and words a refusal for the
// operator. logger is ownersock's Config.Logger: it takes the warning for a
// directory others can read but not modify, and the refused peers.
func Listen(path string, logger *slog.Logger) (net.Listener, error) {
	ln, err := ownersock.Listen(ownersock.Config{Path: path, Logger: logger})
	if err != nil {
		return nil, errtext.Wrap(err, listenWords)
	}
	return ln, nil
}

// listenSentinels words the filesafe sentinels ownersock.Listen's directory
// and lock refusals match, first match first: a symlink swapped in during the
// lease also matches ErrRaced. A refusal does not say whether the directory
// or the lock file failed, so the words name both where both can fail that
// way; only the directory is ErrNotDirectory or ErrParentNotSynced, only the
// lock file ErrNotRegular.
var listenSentinels = []struct {
	err   error
	words errtext.Said
}{
	{filesafe.ErrNoCustody, errtext.Say("the admin socket's directory or lock file is not under this server's exclusive control")},
	{filesafe.ErrNotOwned, errtext.Say("another user owns the admin socket's directory or lock file")},
	{filesafe.ErrSymlinkTarget, errtext.Say("the admin socket's directory or lock file is a symlink")},
	{filesafe.ErrNotDirectory, errtext.Say("the admin socket's directory is not a directory")},
	{filesafe.ErrNotRegular, errtext.Say("the admin socket's lock file is not a regular file")},
	{filesafe.ErrRaced, errtext.Say("the admin socket's directory or lock file changed while it was checked; a restart tries again")},
	{filesafe.ErrParentNotSynced, errtext.Say("the admin socket's directory was made but could not be flushed to disk; a restart tries again")},
	{filesafe.ErrLeaseHeld, errtext.Say("the admin socket's lock stayed held by another holder for the whole wait")},
}

// listenWords is the words of a Listen refusal: a filesafe sentinel's, else
// an errno's, else one sentence for ownersock's own refusals, which match no
// sentinel: a server already listening, a file at the path that is no
// socket, and a path that is not absolute, clean and at most 107 bytes.
func listenWords(err error) (errtext.Said, bool) {
	for _, n := range listenSentinels {
		if errors.Is(err, n.err) {
			return n.words, true
		}
	}
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return errtext.Say("could not set up the admin socket: %s", errtext.Own(e.Error())), true
	}
	return errtext.Say("the admin socket's path is refused: a server may already listen on it, a file there may be no socket, or the path may be unusable"), true
}
