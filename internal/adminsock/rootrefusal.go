package adminsock

import (
	"crypto/sha256"
	"errors"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/errtext"
)

// RootRefusal is what an httpserver root refusal names: its key file names
// in the TLS directory, and its fingerprints in FingerprintText's form, each
// set only when the refusal names it.
type RootRefusal struct {
	File      string `json:"file,omitempty"`
	Sibling   string `json:"sibling,omitempty"`
	RootFile  string `json:"root_file,omitempty"`
	Live      string `json:"live,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	Given     string `json:"given,omitempty"`
	Intended  string `json:"intended,omitempty"`
	Found     string `json:"found,omitempty"`
}

// RootRefusalOf is the *httpserver.RootRefusalError in err's chain as a
// RootRefusal, nil when there is none.
func RootRefusalOf(err error) *RootRefusal {
	rr, ok := errors.AsType[*httpserver.RootRefusalError](err)
	if !ok {
		return nil
	}
	return &RootRefusal{
		File: rr.File(), Sibling: rr.Sibling(),
		RootFile: namedFingerprint(rr.RootFile), Live: namedFingerprint(rr.Live), Candidate: namedFingerprint(rr.Candidate),
		Given: namedFingerprint(rr.Given), Intended: namedFingerprint(rr.Intended), Found: namedFingerprint(rr.Found),
	}
}

// namedFingerprint is fp's text, or "" for the zero fingerprint, which a
// refusal leaves in a field it does not name.
func namedFingerprint(fp [sha256.Size]byte) string {
	if fp == ([sha256.Size]byte{}) {
		return ""
	}
	return FingerprintText(fp)
}

// RootError is err with subflux's words for an httpserver root refusal,
// which errtext.Line cannot read.
func RootError(err error) error { return errtext.Wrap(err, rootWords) }

// rootReasonWords is subflux's words for a root refusal's reason, false
// for a reason a later httpserver adds.
func rootReasonWords(r httpserver.RootRefusalReason) (errtext.Said, bool) {
	switch r {
	case httpserver.RootFileUnreadable:
		return errtext.Say("root.pem in the TLS directory does not load; it must be a regular file, not a link, owned by subflux's user at mode 0600 and holding the root, so fix its owner or mode, or restore your copy of it"), true
	case httpserver.RootCandidateWithoutRoot:
		return errtext.Say("root.pem is gone while a candidate root is staged; restore your copy of root.pem, or rename root.candidate.pem to root.pem if it loads, or remove it for a new root; either of the last two costs every proxy and client a re-pin"), true
	case httpserver.RootCandidateUnreadable:
		return errtext.Say("the staged candidate root, root.candidate.pem, does not load; it must be a regular file, not a link, owned by subflux's user at mode 0600 and holding a root, so fix its owner or mode, or remove it and run stage-root again"), true
	case httpserver.RootFingerprintUnknown:
		return errtext.Say("no candidate root is staged and the fingerprint is not the live root's; run stage-root first"), true
	case httpserver.RootFingerprintNotStaged:
		return errtext.Say("the fingerprint is not the staged candidate root's; give the candidate line stage-root prints"), true
	case httpserver.RootFileNotLive:
		return errtext.Say("root.pem holds another root than the one subflux serves; put back your copy of root.pem whose fingerprint the live field names"), true
	case httpserver.RootStatesDisagree:
		return errtext.Say("root.pem, the root subflux serves and the staged candidate root are three different roots; put back your copy of root.pem whose fingerprint the live field names"), true
	case httpserver.RootKeyFileMovedAside:
		return errtext.Say("a key file write found another file and moved it aside to the sibling name; inspect and remove it, then run the command again"), true
	case httpserver.RootKeyFileNotMoved:
		return errtext.Say("a key file write found another file and could not move it aside; remove the named file by hand before the next command or start"), true
	}
	return errtext.Said{}, false
}

// rootWords is the words of the root refusal in err's chain: its reason's,
// else one sentence for a reason a later httpserver adds.
func rootWords(err error) (errtext.Said, bool) {
	rr, ok := errors.AsType[*httpserver.RootRefusalError](err)
	if !ok {
		return errtext.Said{}, false
	}
	if words, ok := rootReasonWords(rr.Reason()); ok {
		return words, true
	}
	return errtext.Say("the TLS root files are refused; the file names and fingerprints name the state"), true
}
