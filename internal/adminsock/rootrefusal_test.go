package adminsock

import (
	"crypto/sha256"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/go/httpserver/v3"
)

// rootStore is a Certs over a temp TLS directory and the bundle file
// beside it, closed when t ends.
type rootStore struct {
	certs       *httpserver.Certs
	dir, bundle string
}

func openRootStore(t *testing.T) rootStore {
	t.Helper()
	base := t.TempDir()
	s := rootStore{dir: filepath.Join(base, "tls"), bundle: filepath.Join(base, "bundle.pem")}
	a, _ := httpserver.NewAuthorities(nil, nil)
	certs, err := httpserver.OpenCerts(t.Context(), httpserver.CertConfig{Dir: s.dir, TrustBundleFile: s.bundle, FixedName: "subflux.internal"}, a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = certs.Close() })
	s.certs = certs
	return s
}

// bundleFingerprints is the fingerprint of each certificate in the bundle.
func (s rootStore) bundleFingerprints(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(s.bundle)
	if err != nil {
		t.Fatal(err)
	}
	var fps []string
	for b, rest := pem.Decode(data); b != nil; b, rest = pem.Decode(rest) {
		fps = append(fps, FingerprintText(sha256.Sum256(b.Bytes)))
	}
	return fps
}

// serveRoot serves the socket over s's certificates.
func serveRoot(t *testing.T, s rootStore) string {
	t.Helper()
	f := &fakes{}
	path, _ := servedDeps(t, Deps{Accounts: f, Settings: f, Store: f, Certs: s.certs})
	return path
}

// rootRefusal calls r and answers its root_refused Error.
func rootRefusal(t *testing.T, path string, r *Request) *Error {
	t.Helper()
	_, err := Call(t.Context(), path, r)
	e, ok := errors.AsType[*Error](err)
	if !ok || e.Code != "root_refused" || e.Root == nil {
		t.Fatalf("%s: %v, want a root_refused Error naming the refusal", r.Command, err)
	}
	return e
}

// TestRootRotationThroughSocket pins the two phases against a real store:
// stage-root answers a new candidate beside the live root, which the bundle
// holds both of, and activate-root makes it the live root alone.
func TestRootRotationThroughSocket(t *testing.T) {
	s := openRootStore(t)
	path := serveRoot(t, s)
	before, err := Call(t.Context(), path, &Request{Command: Fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	old := before.Fingerprints.Root
	staged, err := Call(t.Context(), path, &Request{Command: StageRoot})
	if err != nil {
		t.Fatal(err)
	}
	cand := staged.Fingerprints.Candidate
	if cand == "" || cand == old || staged.Fingerprints.Root != old {
		t.Fatalf("stage-root answered %+v, want the old root live beside a new candidate", staged.Fingerprints)
	}
	if got := s.bundleFingerprints(t); len(got) != 2 || !strings.Contains(strings.Join(got, " "), old) || !strings.Contains(strings.Join(got, " "), cand) {
		t.Errorf("the staged bundle holds %v, want the live root and the candidate", got)
	}
	activated, err := Call(t.Context(), path, &Request{Command: ActivateRoot, Fingerprint: strings.ToLower(cand)})
	if err != nil {
		t.Fatal(err)
	}
	want := Fingerprints{Root: cand, Serving: FingerprintText(s.certs.ServingFingerprint())}
	if *activated.Fingerprints != want || want.Serving == before.Fingerprints.Serving {
		t.Errorf("activate-root answered %+v, want the candidate live and a new serving certificate %+v", activated.Fingerprints, want)
	}
	if got := s.bundleFingerprints(t); len(got) != 1 || got[0] != cand {
		t.Errorf("the activated bundle holds %v, want the new root alone", got)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "root.candidate.pem")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the candidate file is left after activation: %v", err)
	}
}

// TestRootVerbRefusals pins each refusal a root verb answers in subflux's
// words, with the fingerprints and file names it names.
func TestRootVerbRefusals(t *testing.T) {
	other := FingerprintText([sha256.Size]byte{0x0d})
	t.Run("activate-root with no staged candidate", func(t *testing.T) {
		s := openRootStore(t)
		e := rootRefusal(t, serveRoot(t, s), &Request{Command: ActivateRoot, Fingerprint: other})
		live := FingerprintText(s.certs.RootFingerprint())
		if e.Message != "no candidate root is staged and the fingerprint is not the live root's; run stage-root first" || e.Root.Given != other || e.Root.RootFile != live {
			t.Errorf("refusal = %q %+v", e.Message, e.Root)
		}
	})
	t.Run("activate-root with another fingerprint than the candidate's", func(t *testing.T) {
		s := openRootStore(t)
		path := serveRoot(t, s)
		staged, err := Call(t.Context(), path, &Request{Command: StageRoot})
		if err != nil {
			t.Fatal(err)
		}
		e := rootRefusal(t, path, &Request{Command: ActivateRoot, Fingerprint: other})
		if e.Message != "the fingerprint is not the staged candidate root's; give the candidate line stage-root prints" || e.Root.Candidate != staged.Fingerprints.Candidate {
			t.Errorf("refusal = %q %+v", e.Message, e.Root)
		}
	})
	t.Run("stage-root over a candidate file that does not load", func(t *testing.T) {
		s := openRootStore(t)
		if err := os.WriteFile(filepath.Join(s.dir, "root.candidate.pem"), []byte("not a certificate\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		e := rootRefusal(t, serveRoot(t, s), &Request{Command: StageRoot})
		if e.Message != "the staged candidate root, root.candidate.pem, does not load; it must be a regular file, not a link, owned by subflux's user at mode 0600 and holding a root, so fix its owner or mode, or remove it and run stage-root again" || e.Root.File != "root.candidate.pem" {
			t.Errorf("refusal = %q %+v", e.Message, e.Root)
		}
	})
	t.Run("stage-root with another root in root.pem than the live one", func(t *testing.T) {
		s, other := openRootStore(t), openRootStore(t)
		data, err := os.ReadFile(filepath.Join(other.dir, "root.pem"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.dir, "root.pem"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		e := rootRefusal(t, serveRoot(t, s), &Request{Command: StageRoot})
		want := RootRefusal{RootFile: FingerprintText(other.certs.RootFingerprint()), Live: FingerprintText(s.certs.RootFingerprint())}
		if e.Message != "root.pem holds another root than the one subflux serves; put back your copy of root.pem whose fingerprint the live field names" || *e.Root != want {
			t.Errorf("refusal = %q %+v, want %+v", e.Message, e.Root, want)
		}
	})
	t.Run("activate-root with a malformed fingerprint", func(t *testing.T) {
		_, err := Call(t.Context(), serveRoot(t, openRootStore(t)), &Request{Command: ActivateRoot, Fingerprint: "0A:0B"})
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "bad_request" || e.Message != errFingerprintMalformed.Error() {
			t.Errorf("Call: %v, want bad_request naming the form", err)
		}
	})
}

// TestRootReasonWords: every reason the pinned httpserver names has its
// own words, and a reason past those falls back to the general sentence.
// The walk stops at the first value String does not name, so a reason a
// bumped httpserver adds fails here until it has words.
func TestRootReasonWords(t *testing.T) {
	want := map[httpserver.RootRefusalReason]string{
		httpserver.RootFileUnreadable:       "root.pem in the TLS directory does not load; it must be a regular file, not a link, owned by subflux's user at mode 0600 and holding the root, so fix its owner or mode, or restore your copy of it",
		httpserver.RootCandidateWithoutRoot: "root.pem is gone while a candidate root is staged; restore your copy of root.pem, or rename root.candidate.pem to root.pem if it loads, or remove it for a new root; either of the last two costs every proxy and client a re-pin",
		httpserver.RootCandidateUnreadable:  "the staged candidate root, root.candidate.pem, does not load; it must be a regular file, not a link, owned by subflux's user at mode 0600 and holding a root, so fix its owner or mode, or remove it and run stage-root again",
		httpserver.RootFingerprintUnknown:   "no candidate root is staged and the fingerprint is not the live root's; run stage-root first",
		httpserver.RootFingerprintNotStaged: "the fingerprint is not the staged candidate root's; give the candidate line stage-root prints",
		httpserver.RootFileNotLive:          "root.pem holds another root than the one subflux serves; put back your copy of root.pem whose fingerprint the live field names",
		httpserver.RootStatesDisagree:       "root.pem, the root subflux serves and the staged candidate root are three different roots; put back your copy of root.pem whose fingerprint the live field names",
		httpserver.RootKeyFileMovedAside:    "a key file write found another file and moved it aside to the sibling name; inspect and remove it, then run the command again",
		httpserver.RootKeyFileNotMoved:      "a key file write found another file and could not move it aside; remove the named file by hand before the next command or start",
	}
	r := httpserver.RootFileUnreadable
	for ; !strings.HasPrefix(r.String(), "RootRefusalReason("); r++ {
		words, ok := rootReasonWords(r)
		if w, listed := want[r]; !listed {
			t.Errorf("%v has no expected words in this table; give it words of its own", r)
		} else if !ok || words.String() != w {
			t.Errorf("%v words %q (%v), want %q", r, words.String(), ok, w)
		}
	}
	if n := int(r - httpserver.RootFileUnreadable); n != len(want) {
		t.Errorf("httpserver names %d reasons, the table %d", n, len(want))
	}
	if _, ok := rootReasonWords(r); ok {
		t.Errorf("%v, past the named reasons, has words; want the general sentence", r)
	}
}

func TestParseFingerprint(t *testing.T) {
	fp := [sha256.Size]byte{0x0a, 0xf1, 31: 0xff}
	for _, s := range []string{FingerprintText(fp), strings.ToLower(FingerprintText(fp))} {
		if got, err := parseFingerprint(s); err != nil || got != fp {
			t.Errorf("parseFingerprint(%q) = %x, %v", s, got, err)
		}
	}
	text := FingerprintText(fp)
	for _, s := range []string{"", text[:len(text)-1], text + ":00", strings.ReplaceAll(text, ":", "-"), "ZZ" + text[2:], strings.ReplaceAll(text, ":", "")} {
		if _, err := parseFingerprint(s); !errors.Is(err, errFingerprintMalformed) {
			t.Errorf("parseFingerprint(%q): %v, want errFingerprintMalformed", s, err)
		}
	}
}
