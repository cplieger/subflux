package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/errtext"
)

const (
	fingerprintArg = "<fingerprint>"
	resetArg       = "reset"
)

// commandUsage is each local command's argument line.
var commandUsage = map[adminsock.Command]string{
	adminsock.Store:        "[--verify]",
	adminsock.Reach:        resetArg,
	adminsock.Fingerprint:  "",
	adminsock.StageRoot:    "",
	adminsock.ActivateRoot: fingerprintArg,
}

// errUsage is a command line its parser refused.
var errUsage = errtext.New("usage")

// command runs the local command args names through the admin socket and
// answers its exit code, and false when args[0] is no command's word.
func command(ctx context.Context, args []string, stdout, stderr io.Writer) (int, bool) {
	var c adminsock.Command
	if c.UnmarshalText([]byte(args[0])) != nil {
		return 0, false
	}
	req, err := parse(c, args[1:], stderr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, strings.TrimSpace("usage: subflux "+c.String()+" "+commandUsage[c]))
		return 2, true
	}
	reply, err := adminsock.Call(ctx, paths.Socket, req)
	if err != nil {
		return fail(stderr, err), true
	}
	report(c, &reply, stdout)
	return 0, true
}

// parse reads c's arguments into a Request; its error is errUsage.
func parse(c adminsock.Command, args []string, stderr io.Writer) (*adminsock.Request, error) {
	req := &adminsock.Request{Command: c}
	switch c {
	case adminsock.Store:
		fs := flag.NewFlagSet(c.String(), flag.ContinueOnError)
		fs.SetOutput(stderr)
		fs.Usage = func() {}
		fs.BoolVar(&req.Verify, "verify", false, "read the whole file for damage and count every title anew")
		if fs.Parse(args) != nil || fs.NArg() != 0 {
			return nil, errUsage
		}
		return req, nil
	case adminsock.Reach:
		if !slices.Equal(args, []string{resetArg}) {
			return nil, errUsage
		}
		return req, nil
	case adminsock.ActivateRoot:
		if len(args) != 1 || strings.HasPrefix(args[0], "-") {
			return nil, errUsage
		}
		req.Fingerprint = args[0]
		return req, nil
	case adminsock.Fingerprint, adminsock.StageRoot:
	}
	if len(args) > 0 {
		return nil, errUsage
	}
	return req, nil
}

// report writes c's answer.
func report(c adminsock.Command, r *adminsock.Reply, stdout io.Writer) {
	switch c {
	case adminsock.Store:
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(r.Inspection)
	case adminsock.Reach:
		_, _ = fmt.Fprintln(stdout, "subflux answers for its address and its bare address alone, and trusts no proxy")
	case adminsock.Fingerprint, adminsock.StageRoot, adminsock.ActivateRoot:
		_, _ = fmt.Fprintln(stdout, "root: "+r.Fingerprints.Root)
		_, _ = fmt.Fprintln(stdout, "serving: "+r.Fingerprints.Serving)
		if r.Fingerprints.Candidate != "" {
			_, _ = fmt.Fprintln(stdout, "candidate: "+r.Fingerprints.Candidate)
		}
	}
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
