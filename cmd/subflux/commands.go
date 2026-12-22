package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cplieger/go/textsafe"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/errtext"
)

const (
	userArg        = "<user>"
	fingerprintArg = "<fingerprint>"
)

// commandUsage is each local command's argument line.
var commandUsage = map[adminsock.Command]string{
	adminsock.TemporaryPassword:   userArg,
	adminsock.ResetSecondFactor:   userArg,
	adminsock.RelinkOIDC:          userArg,
	adminsock.CreateUser:          userArg + " [--role admin|user]",
	adminsock.CreateKey:           userArg + " --label <text> [--scope <scope>]...",
	adminsock.SetupToken:          "",
	adminsock.EnablePasswordLogin: "",
	adminsock.Store:               "[--verify [--repair]]",
	adminsock.Fingerprint:         "",
	adminsock.StageRoot:           "",
	adminsock.ActivateRoot:        fingerprintArg,
}

// errUsage is a command line its parser refused; the parser printed why.
var errUsage = errtext.New("usage")

// command runs the local command args names through the admin socket and
// answers its exit code, and false when args[0] is no command's word.
func command(ctx context.Context, args []string, stdout, stderr io.Writer) (int, bool) {
	var c adminsock.Command
	if c.UnmarshalText([]byte(args[0])) != nil {
		return 0, false
	}
	req, err := parse(c, args[1:], stderr)
	switch {
	case errors.Is(err, errUsage):
		_, _ = fmt.Fprintln(stderr, strings.TrimSpace("usage: subflux "+c.String()+" "+commandUsage[c]))
		return 2, true
	case err != nil:
		return fail(stderr, err), true
	}
	reply, err := adminsock.Call(ctx, paths.Socket, req)
	if err != nil {
		return fail(stderr, err), true
	}
	return report(c, req, &reply, stdout, stderr), true
}

// parse reads c's arguments into a Request.
func parse(c adminsock.Command, args []string, stderr io.Writer) (*adminsock.Request, error) {
	req := &adminsock.Request{Command: c}
	if arg := positional(req); arg != nil {
		if len(args) == 0 || strings.HasPrefix(args[0], "-") {
			return nil, errUsage
		}
		*arg, args = args[0], args[1:]
	}
	fs := flags(req, stderr)
	if fs.Parse(args) != nil || fs.NArg() != 0 || (req.Repair && !req.Verify) || (c == adminsock.CreateKey && req.Label == "") {
		return nil, errUsage
	}
	return req, nil
}

// positional is the field req's command reads its first argument into, nil
// when it takes none.
func positional(req *adminsock.Request) *string {
	switch {
	case strings.HasPrefix(commandUsage[req.Command], userArg):
		return &req.Username
	case commandUsage[req.Command] == fingerprintArg:
		return &req.Fingerprint
	}
	return nil
}

// flags is the flag set of req's command, each flag writing into req.
func flags(req *adminsock.Request, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(req.Command.String(), flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	switch req.Command {
	case adminsock.CreateUser:
		fs.StringVar(&req.Role, "role", "user", "admin or user")
	case adminsock.CreateKey:
		fs.StringVar(&req.Label, "label", "", "the key's label, unique among the user's unexpired keys")
		fs.Func("scope", "a scope the key carries; none is full access", func(s string) error {
			req.Scopes = append(req.Scopes, s)
			return nil
		})
	case adminsock.Store:
		fs.BoolVar(&req.Verify, "verify", false, "rescan every index, counter and derived row")
		fs.BoolVar(&req.Repair, "repair", false, "with --verify, rewrite what differs")
	case adminsock.TemporaryPassword, adminsock.ResetSecondFactor, adminsock.RelinkOIDC,
		adminsock.SetupToken, adminsock.EnablePasswordLogin, adminsock.Fingerprint,
		adminsock.StageRoot, adminsock.ActivateRoot:
		// these commands take no flags
	}
	return fs
}

// report writes c's answer and returns the exit code.
func report(c adminsock.Command, req *adminsock.Request, r *adminsock.Reply, stdout, stderr io.Writer) int {
	user := textsafe.SanitizeSingleLine(req.Username)
	switch c {
	case adminsock.TemporaryPassword, adminsock.RelinkOIDC, adminsock.CreateUser:
		_, _ = fmt.Fprintln(stdout, r.Secret)
		issuedNote(stderr, user, c, r.Issued)
	case adminsock.ResetSecondFactor:
		_, _ = fmt.Fprintln(stdout, user+"'s authenticator app and recovery code are deleted and their sessions signed out; their password, passkeys and API keys are kept")
	case adminsock.EnablePasswordLogin:
		switch {
		case r.AlreadyOn:
			_, _ = fmt.Fprintln(stdout, "password sign-in is already on: subflux runs with no config.yaml; nothing was written")
		case len(r.Fields) > 0:
			_, _ = fmt.Fprintln(stderr, "password sign-in was not turned on:")
			for _, f := range r.Fields {
				_, _ = fmt.Fprintln(stderr, "  "+textsafe.SanitizeSingleLine(f.Path+": "+f.Message))
			}
			return 1
		default:
			_, _ = fmt.Fprintln(stdout, "password sign-in is on")
		}
	case adminsock.Store:
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(r.Inspection)
	case adminsock.Fingerprint, adminsock.StageRoot, adminsock.ActivateRoot:
		_, _ = fmt.Fprintln(stdout, "root: "+r.Fingerprints.Root)
		_, _ = fmt.Fprintln(stdout, "serving: "+r.Fingerprints.Serving)
		if r.Fingerprints.Candidate != "" {
			_, _ = fmt.Fprintln(stdout, "candidate: "+r.Fingerprints.Candidate)
		}
	default:
		_, _ = fmt.Fprintln(stdout, r.Secret)
	}
	return 0
}

// noSignInPage is issuedNote's last line while run mounts none of the
// account routes (app.Config.Routes is unset), so no sign-in can spend the
// password on this build.
const noSignInPage = "this build serves no sign-in page: the password is spent at a build that serves one, before it expires"

// issuedNote writes on stderr how user uses the temporary password c's
// issue answered, so stdout holds the secret alone.
func issuedNote(stderr io.Writer, user string, c adminsock.Command, in *adminsock.Issued) {
	if in == nil {
		return
	}
	expiry := in.ExpiresAt.UTC().Format(time.RFC3339)
	revoked := ""
	switch {
	case c == adminsock.CreateUser:
	case in.Dormant:
		revoked = "their sessions and API keys are revoked"
	default:
		revoked = "their password, authenticator app, recovery code, sessions and API keys are revoked"
	}
	if c == adminsock.RelinkOIDC {
		revoked = "their single sign-on link is removed, and " + revoked
	}
	if revoked != "" {
		revoked = "; " + revoked
	}
	switch {
	case in.Dormant:
		if in.PasswordKept {
			revoked += "; their own password is kept, and single sign-on stays their only way in"
		}
		_, _ = fmt.Fprintf(stderr, "%s starts account recovery by single sign-on, then links this account with their user name and this password, once, before %s%s\n", user, expiry, revoked)
	case in.Owner:
		_, _ = fmt.Fprintf(stderr, "%s signs in once with it before %s, then sets a password%s\n", user, expiry, revoked)
	default:
		_, _ = fmt.Fprintf(stderr, "%s signs in once with it before %s, then sets a password or passkey%s\n", user, expiry, revoked)
	}
	if in.HTTPSOrigin != "" {
		_, _ = fmt.Fprintf(stderr, "use it over HTTPS, at %s\n", textsafe.SanitizeSingleLine(in.HTTPSOrigin))
	} else {
		_, _ = fmt.Fprintln(stderr, "use it over HTTPS")
	}
	_, _ = fmt.Fprintln(stderr, noSignInPage)
}

// fail prints err as one JSON error on stderr and answers exit code 1.
func fail(stderr io.Writer, err error) int {
	e, ok := errors.AsType[*adminsock.Error](err)
	if !ok {
		e = &adminsock.Error{Code: "failed", Message: errtext.Line(err)}
	}
	b, _ := json.Marshal(e)
	_, _ = fmt.Fprintln(stderr, string(b))
	return 1
}
