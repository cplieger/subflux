package mediawrite

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/cplieger/subflux/internal/enumtext"
)

// FolderState is what one check of a reported folder found. Zero is
// invalid.
type FolderState uint8

// The folder states: no configured root contains the folder; its root
// cannot be opened or the check overran; a directory that takes a file; absent
// or not a directory; a directory that takes none.
const (
	FolderOutside FolderState = iota + 1
	FolderUnavailable
	FolderFound
	FolderMissing
	FolderReadOnly
)

var folderText = []string{FolderOutside: "outside", FolderUnavailable: "unavailable", FolderFound: "found", FolderMissing: "missing", FolderReadOnly: "read_only"}

// MarshalText is outside, unavailable, found, missing or read_only, refusing any
// other value.
func (s FolderState) MarshalText() ([]byte, error) {
	return enumtext.Marshal(folderText, "folder state", s)
}

// UnmarshalText reads exactly what MarshalText writes, leaving s unchanged
// on a refusal.
func (s *FolderState) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(folderText, "folder state", b, s)
}

// Values lists the words MarshalText writes.
func (FolderState) Values() []string { return enumtext.Values(folderText) }

// FolderState checks path, and writes nothing there, through the deepest containing
// root's os.Root (its live handle, else one opened for the call and closed
// after it) within rootProbeTimeout. Each root runs one check at a time,
// its open and Lstat included: a call that cannot take the root's slot or
// finish its check in time answers FolderUnavailable, and an overrun check
// keeps the slot until its syscall returns. Once Run has ended every call
// answers FolderUnavailable.
func (w *Writer) FolderState(ctx context.Context, path string) FolderState {
	ctx, cancel := context.WithTimeout(ctx, rootProbeTimeout)
	defer cancel()
	if wait(ctx, w.started) != nil {
		return FolderUnavailable
	}
	w.mu.Lock()
	rs, rel, ok := w.stateOfLocked(filepath.Clean(path))
	ended := w.closed
	w.mu.Unlock()
	switch {
	case ended:
		return FolderUnavailable
	case !ok:
		return FolderOutside
	}
	select {
	case rs.check <- struct{}{}:
	case <-ctx.Done():
		return FolderUnavailable
	}
	answer := make(chan FolderState, 1)
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		<-rs.check
		return FolderUnavailable
	}
	w.goRootLocked(&w.rootCalls, rs.path, func() {
		defer func() { <-rs.check }()
		answer <- w.checkFolder(rs, rel)
	})
	w.mu.Unlock()
	select {
	case s := <-answer:
		return s
	case <-ctx.Done():
		return FolderUnavailable
	}
}

// checkFolder runs while holding rs's check slot.
func (w *Writer) checkFolder(rs *rootState, rel string) FolderState {
	root, done := w.folderRoot(rs)
	if root == nil {
		return FolderUnavailable
	}
	defer done()
	info, err := w.fs.Lstat(root, rel)
	switch {
	case err == nil && info.IsDir():
		switch no := w.fs.Writable(root, rel); {
		case no == nil:
			return FolderFound
		case denied(no), errors.Is(no, syscall.EPERM):
			return FolderReadOnly
		}
	case err == nil, errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return FolderMissing
	}
	return FolderUnavailable
}

// folderRoot borrows rs's live handle or opens one for the call; done
// returns or closes it. A nil root is a root that cannot be opened.
func (w *Writer) folderRoot(rs *rootState) (root *os.Root, done func()) {
	w.mu.Lock()
	h := rs.cur
	if h != nil {
		h.borrows++
	}
	w.mu.Unlock()
	if h != nil {
		return h.root, func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			h.releaseLocked()
		}
	}
	root, err := w.fs.OpenRoot(rs.path)
	if err != nil {
		return nil, nil
	}
	return root, func() { _ = root.Close() }
}
