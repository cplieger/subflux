// subflux finds the subtitles that are missing beside your films and saves them.
package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cplieger/access/door"
	"github.com/cplieger/access/rights"
	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/bolttable/v2/copies"
	"github.com/cplieger/go/api"
	"github.com/cplieger/go/api/serve"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/outbound/httpclient"
	copycalls "github.com/cplieger/go/parts/copies"
	jobcalls "github.com/cplieger/go/parts/jobs"
	problemcalls "github.com/cplieger/go/parts/problems"
	settingcalls "github.com/cplieger/go/parts/settings"
	"github.com/cplieger/go/parts/stopped"
	"github.com/cplieger/go/process/command"
	"github.com/cplieger/go/process/job"
	"github.com/cplieger/go/process/measure"
	"github.com/cplieger/go/process/problem"
	"github.com/cplieger/subflux/internal/buildinfo"
	"github.com/cplieger/subflux/internal/store"
)

// description is written by the first of two builds.
//
//go:embed openapi.json
var description []byte

// apiVersion is that of the calls: main.minor.
const apiVersion = "2.0"

func main() {
	if err := run(); err != nil {
		slog.Error("subflux ends", "error", err)
		os.Exit(1)
	}
}

// options are what the app is started with. Everything else is a setting.
type options struct {
	data, page, describe, code, listen, url, proxies, secret string
	shift                                                    int
}

func parse() options {
	var o options
	env := func(name, or string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return or
	}
	flag.StringVar(&o.data, "data", env("SUBFLUX_DATA", "/config"), "the data folder, a whole path")
	flag.StringVar(&o.page, "page", env("SUBFLUX_PAGE", ""), "folder with the page's files")
	flag.StringVar(&o.listen, "listen", env("SUBFLUX_LISTEN", "127.0.0.1"), "IP address the ports for people and programs listen on")
	flag.StringVar(&o.url, "url", env("SUBFLUX_URL", ""), "https address people open the app under, such as https://subflux.example.org")
	flag.StringVar(&o.proxies, "proxy", env("SUBFLUX_PROXY", ""), "addresses of the proxies in front, with commas between")
	flag.StringVar(&o.secret, "proxy-secret-file", env("SUBFLUX_PROXY_SECRET_FILE", ""), "file with the secret the proxy sends as X-Proxy-Secret")
	flag.StringVar(&o.describe, "describe", "", "write the description of the calls to this file and end")
	flag.StringVar(&o.code, "code", "", "write the page's code for the calls to this file and end")
	flag.IntVar(&o.shift, "shift", 0, "added to every port, for a second one beside the first")
	flag.Parse()
	return o
}

func run() error {
	o := parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.Default()
	copyFolder, socket := filepath.Join(o.data, "copies"), filepath.Join(o.data, "app.sock")
	if flag.NArg() > 0 { // a command: it asks the running app, or works on the files of the stopped one
		os.Exit(command.Run(ctx, command.Env{
			In: os.Stdin, Out: os.Stdout, Err: os.Stderr, Socket: socket, Describe: description, Stopped: stoppedCommands(o.data, copyFolder),
		}, flag.Args()))
	}
	running := o.describe+o.code == "" // else it only lists the calls
	files, seal := o.data, sealed.NewEphemeral()
	if running {
		key, err := sealed.CreateKeyFile(filepath.Join(o.data, "key", "seal.key"))
		if err != nil {
			return err
		}
		seal = key.Sealer()
	} else {
		dir, err := os.MkdirTemp("", "subflux")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		files = dir
	}

	changes := api.NewChanges(buildinfo.Version())
	people, err := door.Open(ctx, door.Options{
		Path: filepath.Join(files, "accounts.db"), App: "subflux", Site: o.url, Sealer: seal, Changes: changes, Permissions: rightsOf(permissions),
	})
	if err != nil {
		return err
	}
	defer people.Close()
	// The settings are a part of what the store holds, so they come before it.
	var a *app
	sections := define(func(context.Context) {
		select {
		case a.saved <- struct{}{}:
		default: // one save is waiting already
		}
	})
	st, err := store.Open(ctx, filepath.Join(files, "subflux.db"), bolttable.Options{})
	if err != nil {
		return err
	}
	defer closeStore(st)

	proxy, err := httpclient.ProxyFromEnv(os.LookupEnv)
	if err != nil {
		return err
	}
	a = newApp(st, log, proxy)
	a.titles, a.siteKind = changes.Kind("titles", readLibrary), changes.Kind("sites", seeSettings)
	a.settings = sections

	daily := copies.Set{App: "subflux", Version: buildinfo.Version(), Folder: copyFolder, Stores: []copies.Store{{DB: st.DB(), Name: "subflux.db"}, people.Store()}}
	kinds := append(a.jobs(), job.Kind{Name: copyJob, Cadence: job.Daily(3, 30, time.Local).Retry(time.Hour), Work: func(ctx context.Context, _ *job.Run) error {
		_, err := daily.Make(ctx)
		return err
	}})
	var jobs, problems []api.Call
	if a.runner, jobs, err = jobcalls.New(ctx, job.Config{Store: store.Jobs.In(st.DB()), Kinds: kinds, Log: log}, changes); err != nil {
		return err
	}
	a.problems, problems = problemcalls.New(problem.Config{Log: log, Kinds: append(problemKinds, problem.ProblemKind{Code: serve.CallersUnseen, About: serve.CallersUnseenAbout})}, changes)

	copying := copycalls.Config{Set: &daily, DB: st.DB(), Restart: stop} // the container starts it again
	calls := slices.Concat(a.calls(), people.Calls(), jobs, problems, copycalls.Calls(copying),
		settingcalls.Calls(settingcalls.Config{All: store.Settings, DB: st.DB(), Changes: changes, Copies: &copying}, a.settings.calls...),
		[]api.Call{jobcalls.Start(a.runner, copyJob, "/api/copies", copycalls.Make.Name, "Makes a copy of all data now.",
			func(context.Context, none) (string, any, error) { return "", nil, nil })})
	cfg := api.Config{
		Title: "subflux", Version: apiVersion, Permissions: people.Permissions(), Calls: calls, Changes: changes, Description: description,
		Guard: people.Guard, GuardCodes: door.GuardCodes(), Translate: []func(error) *api.Error{translate}, FieldCodes: settingWords, Log: log,
	}
	maps.Copy(cfg.FieldCodes, settingcalls.FieldCodes)
	maps.Copy(cfg.FieldCodes, door.FieldCodes())
	h, err := api.New(cfg)
	if err != nil {
		return err
	}
	if !running {
		return write(h, o)
	}
	if err := a.apply(ctx); err != nil {
		return err
	}
	return a.serve(ctx, stop, o, h, people, socket)
}

func rightsOf(own []api.Permission) []rights.Permission {
	all := slices.Concat(own, []api.Permission{jobcalls.Read, jobcalls.Stop, problemcalls.Read, copycalls.Read, copycalls.Make, copycalls.Restore})
	out := make([]rights.Permission, len(all))
	for i, p := range all {
		grave := p.Grave || p.Name == copycalls.Make.Name || p.Name == copycalls.Restore.Name
		out[i] = rights.Permission{Name: p.Name, About: p.About, Grave: grave, Fresh: p.Fresh || grave && p.Name != deleteAny}
	}
	return out
}

// write writes what a build needs of the calls.
func write(h *api.API, o options) error {
	text, code, err := h.Generate()
	if err != nil {
		return err
	}
	for path, b := range map[string][]byte{o.describe: text, o.code: code} {
		if path != "" {
			err = errors.Join(err, os.WriteFile(path, b, 0o600))
		}
	}
	return err
}

func (a *app) serve(ctx context.Context, stop func(), o options, h *api.API, people *door.Door, socket string) error {
	numbers := measure.New("subflux", buildinfo.Version(), a.log)
	a.problems.Numbers(numbers)
	at := func(ip string, port int) string { return net.JoinHostPort(ip, strconv.Itoa(port+o.shift)) }
	c := serve.Config{
		Name: "subflux", Data: o.data, HTTPS: at(o.listen, 8374), Plain: at(o.listen, 8373), Ops: at("127.0.0.1", 8375),
		Cookies: people.Cookies(), Count: numbers.Requests(), Metrics: numbers,
		Help: map[string]string{
			api.HostNotAllowed.Name: "Set SUBFLUX_URL to this address.",
			api.ProxyWrong.Name:     "It stands in the file SUBFLUX_PROXY_SECRET_FILE names.",
		},
		Blind: func() { a.problems.Set(serve.CallersUnseen, "", nil) },
	}
	if o.url != "" {
		c.PublicURLs = []string{o.url}
	}
	if o.secret != "" {
		b, err := os.ReadFile(o.secret)
		if err != nil {
			return errors.New("the file SUBFLUX_PROXY_SECRET_FILE names cannot be read")
		}
		c.ProxySecret = strings.TrimSpace(string(b))
	}
	if o.proxies != "" {
		c.Proxies = strings.Split(o.proxies, ",")
	}
	if o.page != "" {
		c.Files = os.DirFS(o.page)
	}
	s, err := serve.Open(ctx, h, c)
	if err != nil {
		return err
	}
	a.log.Info("subflux runs", "version", buildinfo.Version(), "https", s.HTTPS, "plain", s.Plain, "ops", s.Ops)
	var side sync.WaitGroup
	side.Go(func() { a.runner.Run(ctx) })
	side.Go(func() { a.watch(ctx) })
	side.Go(func() { a.follow(ctx) })
	side.Go(func() {
		if err := command.Serve(ctx, socket, h.For(people.ServerGuard), a.log); err != nil {
			a.log.Error("no command can reach the app", "error", err)
		}
	})
	err = s.Run()
	stop()
	side.Wait()
	return err
}

func closeStore(st *store.Store) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := st.Close(ctx); err != nil {
		slog.Error("the memory did not close", "error", err)
	}
}

// stoppedCommands bring back a copy, or what was there before an update, while
// the app is stopped.
func stoppedCommands(data, folder string) []command.Stopped {
	set := &copies.Set{App: "subflux", Folder: folder}
	own, accounts, key := filepath.Join(data, "subflux.db"), filepath.Join(data, "accounts.db"), filepath.Join(data, "key", "seal.key")
	return []command.Stopped{
		stopped.Restore("restore", "Replaces the data by a copy; the accounts stay.", set, stopped.File{Name: "subflux.db", Restore: func(ctx context.Context, from string) error {
			return store.Restore(ctx, own, from)
		}}),
		stopped.Restore("restore-accounts", "Replaces everybody's accounts by those of a copy; afterwards everybody sleeps.", set, stopped.File{Name: "accounts.db", Restore: func(ctx context.Context, from string) error {
			k, err := sealed.OpenKeyFile(key)
			if err != nil {
				return fmt.Errorf("open the key: %w", err)
			}
			return door.RestoreFile(ctx, accounts, from, k.Sealer(), slog.Default())
		}}),
		stopped.GoBack("go-back", "Goes back to the data from before the last update.", own),
		stopped.NewKey("new-key", "Gives the app a new key for its stored secrets.", key, stopped.Sealed{Path: accounts, Change: func(ctx context.Context, both, fresh *sealed.Sealer) error {
			return door.ChangeKey(ctx, accounts, both, fresh, slog.Default())
		}}),
	}
}
