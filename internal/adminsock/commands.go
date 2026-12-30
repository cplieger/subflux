// Package adminsock is the admin socket: the server inside the container,
// on a Unix socket whose directory custody is the only authority, and the
// client the local commands call it with.
package adminsock

import (
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
)

// Command is one admin socket action. It travels, and the local CLI parses
// it, as its CLI word.
type Command uint8

// The commands, in Words order.
const (
	StoreStatus Command = iota + 1
	AllowedHosts
	TrustedProxies
	Fingerprint
	StageRoot
	ActivateRoot
)

var words = [...]string{
	StoreStatus:    "store-status",
	AllowedHosts:   "allowed-hosts",
	TrustedProxies: "trusted-proxies",
	Fingerprint:    "fingerprint",
	StageRoot:      "stage-root",
	ActivateRoot:   "activate-root",
}

// errUnknownCommand is a Command or a word outside Words.
var errUnknownCommand = errtext.New("the command is unknown")

// MarshalText answers c's CLI word.
func (c Command) MarshalText() ([]byte, error) {
	if c == 0 || int(c) >= len(words) {
		return nil, errUnknownCommand
	}
	return []byte(words[c]), nil
}

// UnmarshalText reads a CLI word.
func (c *Command) UnmarshalText(b []byte) error {
	for w := StoreStatus; int(w) < len(words); w++ {
		if words[w] == string(b) {
			*c = w
			return nil
		}
	}
	return errUnknownCommand
}

// String is c's CLI word, or "" for an unknown Command.
func (c Command) String() string {
	b, _ := c.MarshalText()
	return string(b)
}

// Words lists every command's CLI word once, so a generated remote CLI can
// refuse a group that would shadow one.
func Words() []string { return slices.Clone(words[1:]) }

// Request is one command and its arguments.
type Request struct {
	Fingerprint string   `json:"fingerprint,omitempty"` // ActivateRoot, in FingerprintText's form
	List        []string `json:"list,omitempty"`        // AllowedHosts and TrustedProxies, whole
	Command     Command  `json:"command"`
	Verify      bool     `json:"verify,omitempty"` // StoreStatus
}

// Reply is a command's answer.
type Reply struct {
	// Inspection is StoreStatus's answer.
	Inspection *statedb.Inspection `json:"inspection,omitempty"`
	// Fingerprints is the answer of Fingerprint, StageRoot and
	// ActivateRoot.
	Fingerprints *Fingerprints `json:"fingerprints,omitempty"`
}

// Fingerprints are the SHA-256 fingerprints of the local TLS root, of the
// certificate the HTTPS port serves a new connection now and, in StageRoot's
// answer, of the staged candidate root, each in FingerprintText's form.
type Fingerprints struct {
	Root      string `json:"root"`
	Serving   string `json:"serving"`
	Candidate string `json:"candidate,omitempty"`
}
