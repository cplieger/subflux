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
)

// commandUsage is each local command's argument line.
var commandUsage = map[adminsock.Command]string{
	adminsock.TemporaryPassword:   "<user>",
	adminsock.CreateUser:          "<user> [--role admin|user]",
	adminsock.CreateKey:           "<user> --label <text> [--scope <scope>]...",
	adminsock.SetupToken:          "",
	adminsock.EnablePasswordLogin: "",
	adminsock.Store:               "[--verify [--repair]]",
}

// errUsage is a command line its parser refused; the parser printed why.
var errUsage = errors.New("usage")

// command runs the local command args names through the admin socket and
// answers its exit code, and false when args[0] is no command's word.
func command(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) (int, bool) {
	var c adminsock.Command
	if c.UnmarshalText([]byte(args[0])) != nil {
		return 0, false
	}
	req, err := parse(c, args[1:], stdin, stderr)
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

// parse reads c's arguments into a Request, with the password from stdin
// for the commands that set one.
func parse(c adminsock.Command, args []string, stdin io.Reader, stderr io.Writer) (*adminsock.Request, error) {
	req := &adminsock.Request{Command: c}
	if strings.HasPrefix(commandUsage[c], "<user>") {
		if len(args) == 0 || strings.HasPrefix(args[0], "-") {
			return nil, errUsage
		}
		req.Username, args = args[0], args[1:]
	}
	fs := flags(req, stderr)
	if fs.Parse(args) != nil || fs.NArg() != 0 || (req.Repair && !req.Verify) || (c == adminsock.CreateKey && req.Label == "") {
		return nil, errUsage
	}
	if c == adminsock.CreateUser {
		pw, err := password(stdin, stderr)
		if err != nil {
			return nil, err
		}
		req.Password = pw
	}
	return req, nil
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
	}
	return fs
}

// report writes c's answer and returns the exit code.
func report(c adminsock.Command, req *adminsock.Request, r *adminsock.Reply, stdout, stderr io.Writer) int {
	user := textsafe.SanitizeSingleLine(req.Username)
	switch c {
	case adminsock.TemporaryPassword:
		_, _ = fmt.Fprintln(stdout, r.Secret)
		issuedNote(stderr, user, r.Issued)
	case adminsock.CreateUser:
		_, _ = fmt.Fprintf(stdout, "created %s\n", user)
	case adminsock.EnablePasswordLogin:
		switch {
		case r.AlreadyOn:
			_, _ = fmt.Fprintln(stdout, "password sign-in is already on: there is no config.yaml; nothing was written")
		case len(r.Fields) > 0:
			_, _ = fmt.Fprintln(stderr, "config.yaml was not changed:")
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
	default:
		_, _ = fmt.Fprintln(stdout, r.Secret)
	}
	return 0
}

// noSignInPage is issuedNote's last line while run mounts none of the
// account routes (app.Config.Routes is unset), so no sign-in can spend the
// password on this build.
const noSignInPage = "this build serves no sign-in page: the password is spent at a build that serves one, before it expires"

// issuedNote writes on stderr how user uses the temporary password the
// issue answered, so stdout holds the secret alone.
func issuedNote(stderr io.Writer, user string, in *adminsock.Issued) {
	if in == nil {
		return
	}
	expiry := in.ExpiresAt.UTC().Format(time.RFC3339)
	if in.Dormant {
		kept := ""
		if in.PasswordKept {
			kept = "; their own password is kept, and single sign-on stays their only way in"
		}
		_, _ = fmt.Fprintf(stderr, "%s signs in at the identity provider, then links this account with their user name and this password, once, before %s; their sessions and API keys are revoked%s\n", user, expiry, kept)
	} else {
		_, _ = fmt.Fprintf(stderr, "%s signs in once with it before %s, then sets a password or passkey; their password, sessions and API keys are revoked\n", user, expiry)
	}
	switch {
	case in.HTTPSOnly && in.HTTPSOrigin != "":
		_, _ = fmt.Fprintf(stderr, "it works only over HTTPS, at %s: sent over plain HTTP it is spent without signing in\n", textsafe.SanitizeSingleLine(in.HTTPSOrigin))
	case in.HTTPSOnly:
		_, _ = fmt.Fprintln(stderr, "it works only over HTTPS: sent over plain HTTP it is spent without signing in")
	}
	_, _ = fmt.Fprintln(stderr, noSignInPage)
}

// fail prints err as one JSON error on stderr and answers exit code 1.
func fail(stderr io.Writer, err error) int {
	e, ok := errors.AsType[*adminsock.Error](err)
	if !ok {
		e = &adminsock.Error{Code: "failed", Message: textsafe.SanitizeSingleLine(err.Error())}
	}
	b, _ := json.Marshal(e)
	_, _ = fmt.Fprintln(stderr, string(b))
	return 1
}
