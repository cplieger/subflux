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
	"github.com/cplieger/subflux/internal/errtext"
)

// Test seams: the boot path and the container layout.
var (
	runApp = app.Run
	paths  = app.PathsFrom(os.Getenv)
)

// usage lists the commands; each local one calls the admin socket of the
// subflux running in this container, but for those that need it stopped.
var usage = func() string {
	var b strings.Builder
	b.WriteString("usage: subflux [health | <command>]\nwhile subflux runs:")
	for _, v := range accessadmin.Verbs() {
		b.WriteString(strings.TrimRight("\n  admin "+v.Name+" "+v.Args, " "))
	}
	for _, w := range adminsock.Words() {
		var c adminsock.Command
		_ = c.UnmarshalText([]byte(w))
		b.WriteString(strings.TrimRight("\n  admin "+w+" "+commandUsage[c], " "))
	}
	b.WriteString("\nwhile subflux is stopped:\n  store help|check|backup|backups|restore|back|confirm|reset")
	return b.String()
}()

// run dispatches every command but health, which main hands to
// app.ProbeHealth, and answers the exit code: 0, 1 on a failure, 2 on a
// usage error. Asked-for help goes to stdout with 0.
func run(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	switch {
	case len(args) == 0:
		if err := runApp(ctx, app.Config{Paths: paths, OpsAddr: app.OpsAddr(os.Getenv(app.OpsAddrSetting))}); err != nil {
			_, _ = fmt.Fprintln(stderr, "subflux: "+errtext.Line(err))
			return 1
		}
		return 0
	case len(args) == 1 && slices.Contains([]string{"-h", "--help", "help"}, args[0]):
		_, _ = fmt.Fprintln(stdout, usage)
		return 0
	}
	if len(args) > 1 {
		switch rest := args[1:]; {
		case args[0] == "store":
			return app.StoreCommand(ctx, &paths, rest, stdout, stderr)
		case args[0] == "admin" && accessadmin.Has(rest[0]):
			return accessadmin.Run(ctx, accessadmin.Command{Program: "subflux", Socket: paths.Socket, Args: rest, Stdout: stdout, Stderr: stderr})
		case args[0] == "admin":
			if code, ok := command(ctx, rest[0], rest[1:], stdout, stderr); ok {
				return code
			}
		}
	}
	_, _ = fmt.Fprintln(stderr, usage)
	return 2
}
