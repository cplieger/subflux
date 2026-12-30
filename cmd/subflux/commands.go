package main

import (
	"cmp"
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
	noneArg        = "none" // an empty list
)

// commandUsage is each local command's argument line.
var commandUsage = map[adminsock.Command]string{
	adminsock.StoreStatus:    "[--verify]",
	adminsock.AllowedHosts:   "<name>,...|" + noneArg,
	adminsock.TrustedProxies: "<address or network>,...|" + noneArg,
	adminsock.Fingerprint:    "",
	adminsock.StageRoot:      "",
	adminsock.ActivateRoot:   fingerprintArg,
}

// commandHelp is what each one does.
var commandHelp = map[adminsock.Command]string{
	adminsock.StoreStatus:    "Prints the counts and sizes of the library database. --verify also reads the whole file for damage and counts the missing subtitles of every title again.",
	adminsock.AllowedHosts:   "Puts these host names in the place of the further ones subflux answers for, for when nobody can open it to change them there.",
	adminsock.TrustedProxies: "Puts these in the place of the reverse proxies subflux trusts, for when nobody can open it to change them there.",
	adminsock.Fingerprint:    "Prints the fingerprints of the local root and of the certificate that subflux serves.",
	adminsock.StageRoot:      "Makes a new local root beside the one in use, for every proxy and client to trust first.",
	adminsock.ActivateRoot:   "Puts the new root in use.",
}

// errUsage is a command line its parser refused.
var errUsage = errtext.New("usage")

// command runs the local command word with args through the admin socket and
// answers its exit code, and false when word is no command's.
func command(ctx context.Context, word string, args []string, stdout, stderr io.Writer) (int, bool) {
	var c adminsock.Command
	if c.UnmarshalText([]byte(word)) != nil {
		return 0, false
	}
	req, err := parse(c, args, stderr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, strings.TrimSpace("usage: subflux admin "+c.String()+" "+commandUsage[c]))
		return 2, true
	}
	reply, err := adminsock.Call(ctx, paths.Socket, req)
	if err != nil {
		return fail(stderr, err), true
	}
	report(req, &reply, stdout)
	return 0, true
}

// parse reads c's arguments into a Request; its error is errUsage.
func parse(c adminsock.Command, args []string, stderr io.Writer) (*adminsock.Request, error) {
	req := &adminsock.Request{Command: c}
	switch c {
	case adminsock.StoreStatus:
		fs := flag.NewFlagSet(c.String(), flag.ContinueOnError)
		fs.SetOutput(stderr)
		fs.Usage = func() {}
		fs.BoolVar(&req.Verify, "verify", false, "read the whole file for damage and count every title anew")
		if fs.Parse(args) != nil || fs.NArg() != 0 {
			return nil, errUsage
		}
		return req, nil
	case adminsock.AllowedHosts, adminsock.TrustedProxies:
		list, ok := entries(args)
		if !ok {
			return nil, errUsage
		}
		req.List = list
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

// entries are the entries of a list, written with commas, with spaces or with both; false
// without any, unless args say that it shall have none.
func entries(args []string) ([]string, bool) {
	list := strings.FieldsFunc(strings.Join(args, ","), func(r rune) bool { return r == ',' || r == ' ' })
	if slices.Equal(list, []string{noneArg}) {
		return nil, true
	}
	return list, len(list) > 0
}

// report writes what q has done.
func report(q *adminsock.Request, r *adminsock.Reply, stdout io.Writer) {
	list := strings.Join(q.List, ", ")
	switch q.Command {
	case adminsock.StoreStatus:
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(r.Inspection)
	case adminsock.AllowedHosts:
		_, _ = fmt.Fprintln(stdout, "Saved. Within seconds subflux answers for its address, for every IP address of its host and for "+cmp.Or(list, "no other name"))
	case adminsock.TrustedProxies:
		_, _ = fmt.Fprintln(stdout, "Saved. Within seconds subflux trusts "+cmp.Or(list, "no proxy"))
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
