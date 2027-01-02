package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/app"
	"github.com/cplieger/subflux/internal/buildinfo"
	"github.com/cplieger/subflux/internal/errtext"
)

// Test seams: the boot path and the container layout.
var (
	runApp = app.Run
	paths  = app.PathsFrom(os.Getenv)
)

// verbs are the commands by the words that call them, those for the accounts first.
var verbs = func() []accessadmin.Verb {
	accts, own := accessadmin.Verbs(), adminsock.Words()
	all := append(make([]accessadmin.Verb, 0, 4+len(accts)+len(own)),
		accessadmin.Verb{Name: "health", Help: "Asks the running subflux whether it serves, as Docker does. It ends with 1 when it does not."},
		accessadmin.Verb{Name: "version", Help: "Prints the version."},
		accessadmin.Verb{Name: helpWord, Args: "[<command>]", Help: "Prints this list, or what one command does."},
		accessadmin.Verb{Name: "store", Args: "help|check|backup|backups|restore|back|confirm|reset", Help: "Works on the databases while subflux is stopped. `subflux store help` explains each word."})
	for _, v := range accts {
		v.Name = adminWord + " " + v.Name
		all = append(all, v)
	}
	for _, w := range own {
		var c adminsock.Command
		_ = c.UnmarshalText([]byte(w))
		all = append(all, accessadmin.Verb{Name: adminWord + " " + w, Args: commandUsage[c], Help: commandHelp[c]})
	}
	return all
}()

const (
	adminWord = "admin" // before each command for the running subflux
	helpWord  = "help"
)

// usage lists the commands. Without one, subflux serves.
var usage = func() string {
	var b strings.Builder
	b.WriteString("usage: subflux [<command>]")
	for _, v := range verbs {
		b.WriteString(strings.TrimRight("\n  "+v.Name+" "+v.Args, " "))
	}
	return b.String()
}()

// help answers what the command called by words does, with or without its admin.
func help(words []string) (string, bool) {
	name := strings.Join(words, " ")
	for _, v := range verbs {
		if v.Name == name || v.Name == adminWord+" "+name {
			return strings.TrimRight("usage: subflux "+v.Name+" "+v.Args, " ") + "\n" + v.Help, true
		}
	}
	return usage, false
}

// run dispatches every command but health, which main hands to
// app.ProbeHealth, and answers the exit code: 0, 1 on a failure and when
// subflux wants to be started again, 2 on a usage error. Asked-for help goes to stdout with 0.
func run(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	switch {
	case len(args) == 0:
		if err := runApp(ctx, app.Config{
			Paths: paths, OpsAddr: app.OpsAddr(os.Getenv(app.OpsAddrSetting)),
			HTTPSAddr: os.Getenv(app.ListenSetting), PlainAddr: os.Getenv(app.PlainListenSetting),
		}); err != nil {
			_, _ = fmt.Fprintln(stderr, "subflux: "+errtext.Line(err))
			return 1
		}
		return 0
	case len(args) == 1 && slices.Contains([]string{"-h", "--help", helpWord}, args[0]):
		_, _ = fmt.Fprintln(stdout, usage)
		return 0
	case args[0] == helpWord:
		text, ok := help(args[1:])
		if !ok {
			break
		}
		_, _ = fmt.Fprintln(stdout, text)
		return 0
	case len(args) == 1 && args[0] == "version":
		_, _ = fmt.Fprintln(stdout, buildinfo.Version())
		return 0
	}
	if len(args) > 1 {
		switch rest := args[1:]; {
		case args[0] == "store":
			return app.StoreCommand(ctx, &paths, rest, stdout, stderr)
		case args[0] == adminWord && accessadmin.Has(rest[0]):
			return accessadmin.Run(ctx, accessadmin.Command{Program: "subflux", Socket: paths.Socket, Args: rest, Stdout: stdout, Stderr: stderr})
		case args[0] == adminWord:
			if code, ok := command(ctx, rest[0], rest[1:], stdout, stderr); ok {
				return code
			}
		}
	}
	_, _ = fmt.Fprintln(stderr, usage)
	return 2
}
