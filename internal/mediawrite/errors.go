package mediawrite

import (
	"errors"
	"io/fs"
	"syscall"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
)

var (
	// ErrInvalidRef is a reference the writer cannot act on: an unknown
	// instance, a name that is not one local subtitle element, or a supersede
	// naming another instance.
	ErrInvalidRef = errtext.New("the file reference is invalid")
	// ErrExpectation is a file whose bytes or record moved since the caller
	// listed it, or the zero Expectation of an unmanaged file listed without
	// hashing; nothing changed.
	ErrExpectation = errtext.New("the file changed since it was listed")
	// ErrPathPending is a name an unsettled write still owns.
	ErrPathPending = errtext.New("a write to this file is pending")
	// ErrRenameUnsafe is a share that offers no way to rename a file without the
	// danger of replacing another.
	ErrRenameUnsafe = errtext.New("this share cannot rename a file without the danger of replacing another")
	// ErrNameFine is a file whose name every media server reads.
	ErrNameFine = errtext.New("the name of this file needs no correction")
	// ErrNameContended is a delivery whose name an outside writer took, or
	// whose numbered names were all taken.
	ErrNameContended = errtext.New("no free name is left for the subtitle")
	// ErrOutsideRoot is a video no configured media root contains.
	ErrOutsideRoot = errtext.New("the video is outside every media root")
	// ErrRootUnavailable is a video whose root is configured but unmounted,
	// empty, read-only, hung or not yet recovered.
	ErrRootUnavailable = errtext.New("the media root is unavailable")
	// ErrVideoGone is a video that is not where its source says.
	ErrVideoGone = errtext.New("the video is no longer where its source says")
	// ErrDenied is a folder or a file in it whose rights, or a read-only
	// mount, keep subflux out; nothing changed.
	ErrDenied = errtext.New("the media folder does not let subflux in")
	// ErrOrderUnavailable is a write to an instance under a preserved root,
	// refused before its intent; nothing changed.
	ErrOrderUnavailable = statedb.ErrRootPreserved
)

// told adds ErrDenied to an err the file system gave for lack of rights.
func told(err error) error {
	if denied(err) && !errors.Is(err, ErrRootUnavailable) {
		return errtext.Errorf("%w: %w", ErrDenied, err)
	}
	return err
}

// gone adds ErrVideoGone to an err that says the video or its folder is absent.
func gone(err error) error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return errtext.Errorf("%w: %w", ErrVideoGone, err)
	}
	return err
}
