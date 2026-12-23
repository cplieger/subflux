// Package adminsock is the admin socket: the server inside the container,
// on a Unix socket whose directory custody is the only authority, and the
// client the local commands call it with.
package adminsock

import (
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/statedb"
)

// Command is one admin socket action. It travels, and the local CLI parses
// it, as its CLI word.
type Command uint8

// The commands, in Words order.
const (
	TemporaryPassword Command = iota + 1
	ResetSecondFactor
	RelinkOIDC
	CreateUser
	CreateKey
	SetupToken
	EnablePasswordLogin
	Store
	Fingerprint
	StageRoot
	ActivateRoot
)

var words = [...]string{
	TemporaryPassword:   "temporary-password",
	ResetSecondFactor:   "reset-second-factor",
	RelinkOIDC:          "relink-oidc",
	CreateUser:          "create-user",
	CreateKey:           "create-key",
	SetupToken:          "setup-token",
	EnablePasswordLogin: "enable-password-login",
	Store:               "store",
	Fingerprint:         "fingerprint",
	StageRoot:           "stage-root",
	ActivateRoot:        "activate-root",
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
	for w := TemporaryPassword; int(w) < len(words); w++ {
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
	Username    string   `json:"username,omitempty"`
	Role        string   `json:"role,omitempty"`        // CreateUser: admin or user
	Label       string   `json:"label,omitempty"`       // CreateKey
	Fingerprint string   `json:"fingerprint,omitempty"` // ActivateRoot, in FingerprintText's form
	Scopes      []string `json:"scopes,omitempty"`      // CreateKey; none is full access
	Command     Command  `json:"command"`
	Verify      bool     `json:"verify,omitempty"` // Store
	Repair      bool     `json:"repair,omitempty"` // Store, with Verify
}

// Reply is a command's answer.
type Reply struct {
	// Inspection is Store's answer.
	Inspection *statedb.Inspection `json:"inspection,omitempty"`
	// Fingerprints is the answer of Fingerprint, StageRoot and
	// ActivateRoot.
	Fingerprints *Fingerprints `json:"fingerprints,omitempty"`
	// Secret is the key, temporary password or token, shown once.
	Secret string `json:"secret,omitempty"`
	// Issued is what the issue of TemporaryPassword, RelinkOIDC or
	// CreateUser decided, beside its Secret.
	Issued *Issued `json:"issued,omitempty"`
	// Fields are EnablePasswordLogin's refusal: the Save's field errors, or
	// the snapshot's when the settings in force hold no document to save.
	Fields []formschema.FieldError `json:"fields,omitempty"`
	// AlreadyOn is EnablePasswordLogin over unconfigured settings in force,
	// the accepted defaults of a start with no config.yaml: password sign-in
	// is on and nothing was written.
	AlreadyOn bool `json:"already_on,omitempty"`
}

// Fingerprints are the SHA-256 fingerprints of the local TLS root, of the
// certificate the HTTPS port serves a new connection now and, in StageRoot's
// answer, of the staged candidate root, each in FingerprintText's form.
type Fingerprints struct {
	Root      string `json:"root"`
	Serving   string `json:"serving"`
	Candidate string `json:"candidate,omitempty"`
}

// Issued is how a temporary password is used, as its issue decided.
type Issued struct {
	ExpiresAt time.Time `json:"expires_at"`
	// HTTPSOrigin is the HTTPS address to sign in at, empty when none is
	// set.
	HTTPSOrigin string `json:"https_origin,omitempty"`
	// Dormant is an account kept on single sign-on: the password's one use
	// links the user's identity provider sign-in.
	Dormant bool `json:"dormant,omitempty"`
	// PasswordKept is a Dormant issue that kept the user's own password.
	PasswordKept bool `json:"password_kept,omitempty"`
	// Owner is an owner's issue, which only a password replaces.
	Owner bool `json:"owner,omitempty"`
}
