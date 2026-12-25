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
	"github.com/cplieger/go/process/health"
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

// name is the app's, in its files, its numbers and its certificate.
const name = "subflux"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	o := parse()
	code := 0
	if flag.Arg(0) == "health" { // what the container asks every half minute
		code = health.Command(ctx, os.Stderr, o.ops)
	} else if flag.NArg() > 0 { // a command: it asks the running app, or works on the files of the stopped one
		code = command.Run(ctx, command.Env{
			In: os.Stdin, Out: os.Stdout, Err: os.Stderr, Socket: o.file("app.sock"), Describe: description, Stopped: stoppedCommands(&o),
		}, flag.Args())
	} else if err := run(ctx, stop, &o); err != nil {
		slog.Error("subflux ends", "error", err)
		code = 1
	}
	stop()
	os.Exit(code)
}

// options are what the app is started with. Everything else is a setting.
type options struct {
	data, page, describe, code, listen, ops, opsNames, url, proxies, secret string
	shift                                                                   int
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
	flag.StringVar(&o.ops, "ops", env("SUBFLUX_OPS", "127.0.0.1:8375"), "address for /healthz and /metrics; whoever reaches it reads the numbers")
	flag.StringVar(&o.opsNames, "ops-names", env("SUBFLUX_OPS_NAMES", ""), "names other machines and containers ask that address by, with commas between")
	flag.StringVar(&o.url, "url", env("SUBFLUX_URL", ""), "https address people open the app under, such as https://subflux.example.org")
	flag.StringVar(&o.proxies, "proxy", env("SUBFLUX_PROXY", ""), "addresses of the proxies in front, with commas between")
	flag.StringVar(&o.secret, "proxy-secret-file", env("SUBFLUX_PROXY_SECRET_FILE", ""), "file with the secret the proxy sends as X-Proxy-Secret")
	flag.StringVar(&o.describe, "describe", "", "write the description of the calls to this file and end")
	flag.StringVar(&o.code, "code", "", "write the page's code for the calls to this file and end")
	flag.IntVar(&o.shift, "shift", 0, "added to every port, for a second one beside the first")
	flag.Parse()
	return o
}

// file is a file in the data folder.
func (o *options) file(name ...string) string { return filepath.Join(o.data, filepath.Join(name...)) }

// The files of the app beside its key.
const (
	ownFile      = "subflux.db"
	accountsFile = "accounts.db"
)

// describes reports that the app only lists its calls, on files that nobody keeps.
func (o *options) describes() bool { return o.describe+o.code != "" }

// key opens the key for the stored secrets. It makes one only where there is no
// data yet: with data, a lost key must come back.
func (o *options) key() (*sealed.Sealer, error) {
	if o.describes() {
		return sealed.NewEphemeral(), nil
	}
	k, err := sealed.KeyFileFor(o.file("key", "seal.key"), o.file(accountsFile), o.file(ownFile))
	if err != nil {
		return nil, err
	}
	return k.Sealer(), nil
}

func run(ctx context.Context, stop func(), o *options) error {
	log := slog.Default()
	if o.describes() {
		dir, err := os.MkdirTemp("", name)
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		o.data = dir
	}
	seal, err := o.key()
	if err != nil {
		return err
	}
	proxy, err := httpclient.ProxyFromEnv(os.LookupEnv)
	if err != nil {
		return err
	}
	changes := api.NewChanges(buildinfo.Version())
	people, err := door.Open(ctx, door.Options{Path: o.file(accountsFile), App: name, Site: o.url, Sealer: seal, Changes: changes, Permissions: rightsOf(permissions)})
	if err != nil {
		return err
	}
	defer people.Close()
	// The settings are a part of what the store holds, so they come before it.
	saved := make(chan struct{}, 1)
	sections := define(func(context.Context) {
		select {
		case saved <- struct{}{}:
		default: // one save is waiting already
		}
	})
	st, err := store.Open(ctx, o.file(ownFile), bolttable.Options{})
	if err != nil {
		return err
	}
	defer closeStore(st)
	a := newApp(st, log, proxy)
	a.titles, a.siteKind, a.settings, a.saved = changes.Kind(titlesKind, readLibrary), changes.Kind(sitesKind, seeSettings), sections, saved
	h, err := a.build(ctx, stop, o, people, changes)
	switch {
	case err != nil:
		return err
	case o.describes():
		return write(h, o)
	}
	if err := a.apply(ctx); err != nil {
		return err
	}
	return a.serve(ctx, stop, o, h, people)
}

// waiting is how many jobs of a kind can wait: a big import brings many new films
// at once, and each is a search.
const waiting = 2000

// build puts the calls together, and with them the jobs, the problems and the
// copies they are about.
func (a *app) build(ctx context.Context, stop func(), o *options, people *door.Door, changes *api.Changes) (*api.API, error) {
	daily := &copies.Set{App: name, Version: buildinfo.Version(), Folder: o.file("copies"), Stores: []copies.Store{{DB: a.store.DB(), Name: ownFile}, people.Store()}}
	kinds := append(a.jobs(), job.Kind{Name: copyJob, Cadence: job.Daily(3, 30, time.Local).Retry(time.Hour), Limit: 2 * time.Hour, Work: func(ctx context.Context, _ *job.Run) error {
		_, err := daily.Make(ctx)
		if err != nil && ctx.Err() == nil {
			a.problems.Set(copyFailed, "", nil)
		} else if err == nil {
			a.problems.Clear(copyFailed, "")
		}
		return err
	}})
	runner, jobs, err := jobcalls.New(ctx, job.Config{Store: store.Jobs.In(a.store.DB()), Kinds: kinds, Log: a.log, Waiting: waiting}, changes)
	if err != nil {
		return nil, err
	}
	a.runner = runner
	open, problems := problemcalls.New(problem.Config{Log: a.log, Kinds: append(problemKinds, problem.ProblemKind{Code: serve.CallersUnseen, About: serve.CallersUnseenAbout})}, changes)
	a.problems = open

	copying := copycalls.Config{Set: daily, DB: a.store.DB(), Restart: stop} // the container starts it again
	cfg := api.Config{
		Title: name, Version: apiVersion, Permissions: people.Permissions(), Changes: changes, Description: description,
		Guard: people.Guard, GuardCodes: door.GuardCodes(), Translate: []func(error) *api.Error{translate}, FieldCodes: maps.Clone(settingWords), Log: a.log,
		Calls: slices.Concat(a.calls(), people.Calls(), jobs, problems, copycalls.Calls(copying),
			settingcalls.Calls(settingcalls.Config{All: store.Settings, DB: a.store.DB(), Changes: changes, Copies: &copying}, a.settings.calls...),
			[]api.Call{jobcalls.Start(runner, copyJob, "/api/copies", copycalls.Make.Name, "Makes a copy of all data now.",
				func(context.Context, none) (string, any, error) { return "", nil, nil })}),
	}
	maps.Copy(cfg.FieldCodes, settingcalls.FieldCodes)
	maps.Copy(cfg.FieldCodes, door.FieldCodes())
	return api.New(cfg)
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
func write(h *api.API, o *options) error {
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

func (a *app) serve(ctx context.Context, stop func(), o *options, h *api.API, people *door.Door) error {
	numbers := measure.New(name, buildinfo.Version(), a.log)
	a.problems.Numbers(numbers)
	at := func(ip string, port int) string { return net.JoinHostPort(ip, strconv.Itoa(port+o.shift)) }
	ops, err := shifted(o.ops, o.shift)
	if err != nil {
		return err
	}
	c := serve.Config{
		Name: name, Data: o.data, HTTPS: at(o.listen, 8374), Plain: at(o.listen, 8373), Ops: ops,
		Cookies: people.Cookies(), Count: numbers.Requests(), Metrics: numbers,
		Help: map[string]string{
			api.HostNotAllowed.Name: "Set SUBFLUX_URL to this address.",
			api.ProxyWrong.Name:     "It stands in the file SUBFLUX_PROXY_SECRET_FILE names.",
		},
		Blind: func() { a.problems.Set(serve.CallersUnseen, "", nil) },
		// Only a restart ends such a job, as one on a disk that never answers.
		Health: health.Handler(health.Check{Name: "a job does not end", OK: a.runner.OK}),
	}
	if o.opsNames != "" {
		c.OpsHosts = strings.Split(o.opsNames, ",")
	}
	if o.url != "" {
		c.PublicURLs = []string{o.url}
	}
	if o.secret != "" {
		b, rerr := os.ReadFile(o.secret)
		if rerr != nil {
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
	side.Go(func() { a.report(ctx) })
	side.Go(func() {
		if serr := command.Serve(ctx, o.file("app.sock"), h.For(people.ServerGuard), a.log); serr != nil {
			a.log.Error("no command can reach the app", "error", serr)
		}
	})
	err = s.Run()
	stop()
	side.Wait()
	return err
}

// shifted is address with its port moved by n.
func shifted(address string, n int) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", errors.New("SUBFLUX_OPS is no address with a port, such as 127.0.0.1:8375")
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		return "", errors.New("the port in SUBFLUX_OPS is no number")
	}
	return net.JoinHostPort(host, strconv.Itoa(p+n)), nil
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
func stoppedCommands(o *options) []command.Stopped {
	set := &copies.Set{App: name, Folder: o.file("copies")}
	key := o.file("key", "seal.key")
	return []command.Stopped{
		stopped.Restore("restore", "Replaces the data by a copy; the accounts stay.", set, stopped.File{Name: ownFile, Restore: func(ctx context.Context, from string) error {
			return store.Restore(ctx, o.file(ownFile), from)
		}}),
		stopped.Restore("restore-accounts", "Replaces everybody's accounts by those of a copy; afterwards everybody sleeps.", set, stopped.File{Name: accountsFile, Restore: func(ctx context.Context, from string) error {
			k, err := sealed.OpenKeyFile(key)
			if err != nil {
				return fmt.Errorf("open the key: %w", err)
			}
			return door.RestoreFile(ctx, o.file(accountsFile), from, k.Sealer(), slog.Default())
		}}),
		stopped.GoBack("go-back", "Goes back to the data from before the last update.", o.file(ownFile), o.file(accountsFile)),
		stopped.NewKey("new-key", "Gives the app a new key for its stored secrets.", key, stopped.Sealed{Path: o.file(accountsFile), Change: func(ctx context.Context, both, fresh *sealed.Sealer) error {
			return door.ChangeKey(ctx, o.file(accountsFile), both, fresh, slog.Default())
		}}),
	}
}
