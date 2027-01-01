package mediaserver

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/core/textsafe"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/panicguard"
	"github.com/cplieger/subflux/internal/status"
)

const (
	labelsTimeout = 5 * time.Second
	// pingServerTimeout is the connection test's folder read, the same
	// bound a server sink gives each call.
	pingServerTimeout = 30 * time.Second
	// maxServerText bounds each string a server answered that the Set
	// passes on (a label's, a mapping report's server folder), marker
	// included.
	maxServerText = 512
	serverMarker  = "…"
)

// RootsFunc answers subflux's own local media roots, and the sources whose
// roots it doesn't know yet. The roots are known only when roots is
// non-empty and unknown is empty.
type RootsFunc func(ctx context.Context) (roots []string, unknown []media.SourceID)

// Set is the configured media servers. It is safe for concurrent use.
type Set struct {
	alerts *status.Store
	roots  RootsFunc
	dir    Dir
	log    *slog.Logger
	byID   map[string]*server
	// secrets are every entry's Secret values, redacted from any server
	// text the Set passes on.
	secrets []string
	// prev is the Set this one replaces, until Activate fences it.
	prev *Set
	// seq numbers every call; a successor shares its predecessor's counter,
	// so each of its calls is newer than any result it carries over.
	seq *atomic.Uint64
	// life is cancelled by Shutdown, which every call's context joins.
	life     context.Context
	cancel   context.CancelFunc
	done     chan struct{} // closed once Shutdown began and every call returned
	ids      []string
	calls    sync.WaitGroup
	once     sync.Once
	activate sync.Once
	mu       sync.Mutex // guards the fields below and each server's evidence
	// active is set by Activate; fenced by the successor's Activate. The
	// Set reports conditions only while active and not fenced. checking marks
	// the connection test's Set, which reads the roots for a configured
	// mapping's report too.
	active, fenced, closing, checking bool
}

// server is one entry; adapter is nil when its New failed with newErr.
type server struct {
	adapter    Adapter
	key        *keygate.Key
	newErr     *ServerError
	cfg        Config
	conn       evidence           // the setup and folder-read results
	failure    evidence           // the unresolved refresh failure
	stopAsking context.CancelFunc // ends the pings of Ask, nil before the first
}

// KeyKind is the kind of server that a media server is to mediasource.Deps.Keys.
const KeyKind = "media_server"

// connKind is what a server's connectivity evidence holds.
type connKind int

const (
	connClear connKind = iota
	connFailed
	connRefused // the server has refused the key
	connUncertain
	connSetup
	// connRead is a read whose roots were not known: it shows the server
	// answered, so it clears a failure, and decides no certainty.
	connRead
)

// evidence is one kind of a server's condition evidence: its state, ""
// when clear, and the sequence number of the call that set it.
type evidence struct {
	retryAt time.Time // when a refused key is sent again
	state   string
	seq     uint64
	kind    connKind
}

// NewSet builds each entry's adapter over deps, roots and dir being what
// every call resolves a video's server path from (production passes
// mediasource.Set.MediaRoots and the os file system), and prev the Set it
// replaces, nil at startup. An unknown type or a duplicate id is a
// programming fault, since the store holds neither. An entry whose New
// fails is kept unavailable until a rebuilt Set retries it. NewSet reports
// no condition: a Set reports only once Activate made it the published one.
func NewSet(kinds []AdapterKind, cfgs []Config, deps mediasource.Deps, alerts *status.Store, roots RootsFunc, dir Dir, prev *Set) (*Set, error) {
	if alerts == nil || roots == nil || !comparableDir(dir) {
		return nil, errtext.New("the media servers need a status store, a roots reader and a comparable directory reader")
	}
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	s := &Set{alerts: alerts, roots: roots, log: log, byID: make(map[string]*server, len(cfgs)), dir: dir, prev: prev, done: make(chan struct{})}
	s.life, s.cancel = context.WithCancel(context.Background())
	if prev != nil {
		s.seq = prev.seq
	} else {
		s.seq = new(atomic.Uint64)
	}
	for _, cfg := range cfgs {
		kind, err := kindOf(kinds, &cfg)
		if err != nil {
			s.cancel()
			return nil, err
		}
		if _, dup := s.byID[cfg.ID]; dup {
			s.cancel()
			return nil, errtext.Errorf("media server %s is configured twice", errtext.Own(cfg.ID))
		}
		cfg.PathMappings = slices.Clone(cfg.PathMappings)
		s.secrets = append(s.secrets, cfg.secrets()...)
		srv := &server{cfg: cfg}
		if srv.key, err = deps.Keys.Key(s.life, KeyKind, cfg.ID, cfg.APIKey); err != nil {
			s.cancel()
			return nil, err
		}
		srv.adapter, srv.newErr = build(kind, &cfg, deps)
		if srv.newErr != nil {
			srv.conn = evidence{kind: connSetup, state: status.StateSetupFailed}
		}
		s.byID[cfg.ID] = srv
		s.ids = append(s.ids, cfg.ID)
	}
	return s, nil
}

func kindOf(kinds []AdapterKind, cfg *Config) (*AdapterKind, error) {
	k := slices.IndexFunc(kinds, func(k AdapterKind) bool { return k.Type == cfg.Type })
	if k < 0 {
		return nil, errtext.Errorf("the type of media server %s is not a known media server type", errtext.Own(cfg.ID))
	}
	return &kinds[k], nil
}

// build runs kind.New for cfg, its failure as the setup error.
func build(kind *AdapterKind, cfg *Config, deps mediasource.Deps) (Adapter, *ServerError) {
	var ad Adapter
	err := guard(cfg.ID, func() (err error) { ad, err = kind.New(*cfg, deps); return err })
	if err == nil && ad == nil {
		err = errtext.New("the media server adapter's setup answered no adapter")
	}
	if err != nil {
		return nil, &ServerError{Server: cfg.ID, Op: "setup", Cause: CauseSetup, err: err}
	}
	return ad, nil
}

// Activate makes the Set the published one: it fences the Set it replaces,
// which reports no condition from then on, configures its entries as the
// media_server subject, takes over that Set's evidence for each entry whose
// Config is unchanged (a failed folder read, an uncertain mapping, an
// unresolved refresh failure; never a setup failure, which this Set's own
// New decides), and reports each entry's condition. The takeover
// happens here rather than in NewSet, so a result the old Set applied in
// between is kept. Only the first call acts; a concurrent one waits for it.
func (s *Set) Activate() { s.activate.Do(s.takeOver) }

func (s *Set) takeOver() {
	carried := map[string]*server{}
	if prev := s.prev; prev != nil {
		prev.mu.Lock()
		prev.fenced = true
		for id, old := range prev.byID {
			carried[id] = &server{cfg: old.cfg, conn: old.conn, failure: old.failure}
		}
		prev.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active, s.prev = true, nil
	s.alerts.Configure(status.SubjectMediaServer, s.ids)
	for _, id := range s.ids {
		srv := s.byID[id]
		if old, ok := carried[id]; ok && srv.newErr == nil && sameConfig(&old.cfg, &srv.cfg) {
			srv.carry(old)
		}
		s.reconcileLocked(id, srv)
		if srv.conn.kind == connRefused {
			s.askLocked(id, srv)
		}
	}
}

// carry takes what is newer of old's evidence over.
func (srv *server) carry(old *server) {
	if old.conn.kind != connSetup && old.conn.seq > srv.conn.seq {
		srv.conn = old.conn
	}
	if old.failure.seq > srv.failure.seq {
		srv.failure = old.failure
	}
}

func sameConfig(a, b *Config) bool {
	return a.ID == b.ID && a.Type == b.Type && slices.Equal(a.PathMappings, b.PathMappings) && a.URL == b.URL && a.APIKey.Equal(b.APIKey)
}

// Servers lists the ids of the entries whose New succeeded, in entry order.
func (s *Set) Servers() []string {
	var out []string
	for _, id := range s.ids {
		if s.byID[id].adapter != nil {
			out = append(out, id)
		}
	}
	return out
}

// call is one Set method's work for one entry: ctx is the caller's context,
// run the one joined to the Set's lifetime, seq the call's sequence number.
type call struct {
	ctx  context.Context
	run  context.Context
	s    *Set
	srv  *server
	stop func()
	id   string
	seq  uint64
}

// enter starts a call on entry id, counted in the Set's in-flight calls
// unless Shutdown began: an unknown id is an error, an entry whose New
// failed answers its setup error, and a closed Set answers the transient
// "server set closed". The caller must end it with done.
func (s *Set) enter(ctx context.Context, id, op string) (*call, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.byID[id]
	switch {
	case !ok:
		return nil, errtext.Errorf("media server %s is not configured", errtext.Own(id))
	case s.closing:
		return nil, &ServerError{Server: id, Op: op, Cause: CauseClosed}
	case srv.newErr != nil:
		return nil, srv.newErr
	}
	s.calls.Add(1)
	run, cancel := context.WithCancel(ctx)
	stopAfter := context.AfterFunc(s.life, cancel)
	return &call{
		ctx: ctx, run: run, s: s, srv: srv, id: id, seq: s.seq.Add(1),
		stop: func() { stopAfter(); cancel(); s.calls.Done() },
	}, nil
}

func (c *call) done() { c.stop() }

// fail is the adapter's err as the Set returns it: the caller's own
// cancellation as is; a call Shutdown overtook as "server set closed"; an
// error carrying context.DeadlineExceeded once the call's deadline passed as
// CauseDeadline, wrapping nothing, since httpclient.IsTransient reads a
// chain holding a context error as final; an adapter's classified error with its class kept; any
// other as CauseUnreachable when httpclient calls it transient, else
// CauseOther. A server answer the adapter returned stays as it is, even when
// Shutdown began meanwhile.
func (c *call) fail(op string, err error) error {
	switch {
	case err == nil || errors.Is(err, ErrNotHeld):
		return err
	case errors.Is(c.ctx.Err(), context.Canceled) && errors.Is(err, context.Canceled):
		return c.ctx.Err()
	case c.s.life.Err() != nil && errors.Is(err, context.Canceled):
		return &ServerError{Server: c.id, Op: op, Cause: CauseClosed}
	case errors.Is(err, context.DeadlineExceeded) && errors.Is(c.ctx.Err(), context.DeadlineExceeded):
		return &ServerError{Server: c.id, Op: op, Cause: CauseDeadline}
	}
	out := &ServerError{Server: c.id, Op: op, Cause: CauseOther, err: err}
	if _, ok := errors.AsType[*keygate.NotSentError](err); ok {
		out.Cause = causeNotSent
	} else if se, ok := errors.AsType[*ServerError](err); ok {
		out.Cause, out.Code, out.Answered, out.Name, out.denied = se.Cause, se.Code, se.Answered, se.Name, se.denied
	} else if httpclient.IsTransient(err) {
		out.Cause = CauseUnreachable
	}
	return out
}

// failedAs is what a failed folder read says of the connection.
func failedAs(err error) connKind {
	if keygate.Refused(err) {
		return connRefused
	}
	return connFailed
}

// reportable is whether a result of this call may change evidence: the
// caller's cancellation says nothing about the server.
func (c *call) reportable() bool { return !errors.Is(c.ctx.Err(), context.Canceled) }

// folders reads the entry's folders and resolves them, sending no further
// request. A failed read, or one no usable folder survives, is the
// folder-read error. With report, the read is the entry's connectivity
// evidence.
func (c *call) folders(report bool) (*resolution, error) {
	var reported []Folder
	err := c.guard(func() (err error) { reported, err = c.srv.adapter.Folders(c.run); return err })
	if err != nil {
		err = c.fail("folder read", err)
		if report && c.reportable() {
			c.s.applyConn(c, failedAs(err))
		}
		return nil, err
	}
	roots, unknown := c.roots()
	res := resolve(roots, unknown, reported, boundedDir{ctx: c.run, dir: c.s.dir}, c.srv.cfg.PathMappings)
	// A read the caller's cancellation or Shutdown cut short says nothing
	// about subflux's folders.
	if err := c.run.Err(); errors.Is(err, context.Canceled) {
		return nil, c.fail("folder read", err)
	}
	if res.dropped > 0 {
		c.s.log.Warn("media_server.folders.refused", "detail", "the media server reports library folders subflux cannot use, which it skips", "media_server_id", c.id, "folders", res.dropped)
	}
	if len(res.folders) == 0 {
		err := &ServerError{Server: c.id, Op: "folder read", Cause: CauseNoFolder, Answered: true}
		if report && c.reportable() {
			c.s.applyConn(c, connFailed)
		}
		return nil, err
	}
	if report && c.reportable() {
		switch {
		case !res.decided():
			c.s.applyConn(c, connRead)
		case res.mapper == nil && res.uncertain():
			c.s.applyConn(c, connUncertain)
		default:
			c.s.applyConn(c, connClear)
		}
	}
	return res, nil
}

// roots reads subflux's roots only to derive the mapping or, in the
// connection test, to report a configured one, since their first read can
// wait for a media source.
func (c *call) roots() ([]string, []media.SourceID) {
	if len(c.srv.cfg.PathMappings) > 0 && !c.s.checking {
		return nil, nil
	}
	return c.s.roots(c.run)
}

func (c *call) uncertain(res *resolution, op string) *ServerError {
	return &ServerError{Server: c.id, Op: op, Cause: CauseUncertain, Answered: true, Folders: res.numbers(res.unpaired), Local: res.empty}
}

// target is local's server view under res: ErrNotHeld for a video no
// library folder holds, else the mapping's refusal, ambiguity, uncertainty
// or undecided roots as op's error. Beside an uncertainty the target is the likely one,
// if there is one.
func (c *call) target(res *resolution, op, local string) (Target, error) {
	lk := res.lookup(local)
	switch lk.kind {
	case lookupTarget:
		return lk.target, nil
	case lookupNotHeld:
		return Target{}, ErrNotHeld
	case lookupAmbiguous:
		local := lk.amb.units
		if len(local) == 0 {
			local = []string{lk.amb.unit}
		}
		return Target{}, &ServerError{Server: c.id, Op: op, Cause: CauseAmbiguous, Answered: true, Folders: res.numbers(lk.amb.folders), Local: local}
	case lookupUncertain:
		return lk.target, c.uncertain(res, op)
	case lookupRootsUnknown:
		e := &ServerError{Server: c.id, Op: op, Cause: CauseRootsUnknown}
		if res.unreadable != "" {
			e.Local = []string{res.unreadable}
		}
		return Target{}, e
	default:
		return Target{}, &ServerError{Server: c.id, Op: op, Cause: CauseConfig, err: lk.err}
	}
}

// Refresh asks server, one entry, to re-read the video at videoPath: one
// folder read, the video's server path resolved from it, then the adapter's
// Refresh. ErrNotHeld, a success, for a video no library folder holds (no
// request after the folder read) or one the server answered it holds no
// item for. Every other failure is a *ServerError. The folder read is the
// entry's connectivity evidence; a refresh that sent its requests and
// succeeded clears an unresolved refresh failure, and a permanent failure
// records one. An ambiguous video touches neither.
func (s *Set) Refresh(ctx context.Context, server, videoPath string) error {
	c, err := s.enter(ctx, server, "refresh")
	if err != nil {
		return err
	}
	defer c.done()
	res, err := c.folders(true)
	if err != nil {
		return err
	}
	t, err := c.target(res, "refresh", videoPath)
	if err != nil && t.Path == "" {
		if !errors.Is(err, ErrNotHeld) && !IsAmbiguous(err) && !httpclient.IsTransient(err) && c.reportable() {
			s.applyFailure(c.seq, server, err)
		}
		return err
	}
	// A library folder nobody can place holds no video back that lies in a placed one.
	// That it may be the right one after all is said when the server has nothing there.
	uncertain := err
	err = c.fail("refresh", c.guard(func() error { return denied(c.srv.adapter.Refresh(c.run, t)) }))
	switch {
	case uncertain != nil && errors.Is(err, ErrNotHeld):
		return uncertain
	case !c.reportable() || errors.Is(err, ErrNotHeld) || httpclient.IsTransient(err):
	case err == nil:
		s.applyFailure(c.seq, server, nil)
	default:
		s.applyFailure(c.seq, server, err)
	}
	return err
}

// Ping is one folder read of server under ctx with the resolver run after
// it, recorded as the entry's connectivity evidence: nil for a reachable
// server, the read's error, or the uncertain mapping's error, which the
// server answered. With derived mapping and roots not known, the read only
// shows the server answered.
func (s *Set) Ping(ctx context.Context, server string) error {
	c, err := s.enter(ctx, server, "folder read")
	if err != nil {
		return err
	}
	defer c.done()
	res, err := c.folders(true)
	if err != nil {
		return err
	}
	if res.decided() && res.mapper == nil && res.uncertain() {
		return c.uncertain(res, "folder read")
	}
	return nil
}

// Ask pings server in the background, for its condition, and again whenever a refused key
// is sent once more. It ends with the Set, or when it is called again.
func (s *Set) Ask(server string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if srv := s.byID[server]; srv != nil {
		s.askLocked(server, srv)
	}
}

func (s *Set) askLocked(id string, srv *server) {
	if s.closing {
		return
	}
	if srv.stopAsking != nil {
		srv.stopAsking()
	}
	life, stop := context.WithCancel(s.life)
	srv.stopAsking = stop
	s.calls.Go(func() {
		defer stop()
		for {
			ctx, cancel := context.WithTimeout(life, pingServerTimeout)
			err := s.Ping(ctx, id)
			cancel()
			at := srv.key.RetryAt()
			if !keygate.Waits(err) || at.IsZero() || httpclient.SleepCtx(life, time.Until(at)) != nil {
				return
			}
		}
	})
}

// Skipped records that the server sink gave up on a video of server after
// its attempts, err being the last error, as the entry's unresolved refresh
// failure. It sends no request.
func (s *Set) Skipped(server string, err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	_, ok := s.byID[server]
	s.mu.Unlock()
	if ok {
		s.applyFailure(s.seq.Add(1), server, err)
	}
}

// Labels asks every configured server in parallel, each under 5 s, how it
// labels the sidecar subtitles of the video at videoPath, in entry order.
// A server's failure is its ServerLabels.Err, an entry whose New failed
// answering its setup error, so Labels fails only when ctx ends. Every
// string is redacted of every entry's secrets and sanitised to one line of
// at most 512 bytes, whatever the server answered. Labels touches no condition.
func (s *Set) Labels(ctx context.Context, videoPath string) ([]ServerLabels, error) {
	out := make([]ServerLabels, len(s.ids))
	var wg sync.WaitGroup
	for i, id := range s.ids {
		wg.Go(func() { out[i] = s.labelsOf(ctx, id, videoPath) })
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Set) labelsOf(ctx context.Context, id, videoPath string) ServerLabels {
	out := ServerLabels{Server: id}
	labels, err := s.labelsCall(ctx, id, videoPath)
	switch {
	case errors.Is(err, ErrNotHeld):
		out.NotHeld = true
	case err != nil:
		out.Err = bound(errtext.Uncut(err), s.secrets)
	default:
		for j := range labels {
			l := &labels[j]
			l.File, l.LanguageTag, l.Display = bound(l.File, s.secrets), bound(l.LanguageTag, s.secrets), bound(l.Display, s.secrets)
		}
		out.Labels = labels
	}
	return out
}

func (s *Set) labelsCall(ctx context.Context, id, videoPath string) ([]Label, error) {
	ctx, cancel := context.WithTimeout(ctx, labelsTimeout)
	defer cancel()
	c, err := s.enter(ctx, id, "labels")
	if err != nil {
		return nil, err
	}
	defer c.done()
	res, err := c.folders(false)
	if err != nil {
		return nil, err
	}
	t, err := c.target(res, "labels", videoPath)
	if err != nil {
		return nil, err
	}
	var labels []Label
	err = c.guard(func() (err error) { labels, err = c.srv.adapter.Labels(c.run, t); return err })
	return labels, c.fail("labels", err)
}

// Shutdown refuses every later call with a transient "server set closed",
// cancels every call in flight, and returns once they have all returned,
// or ctx's error when ctx ends first. A read of subflux's directories a
// hung mount holds never delays it: no call waits past its own context.
func (s *Set) Shutdown(ctx context.Context) error {
	s.once.Do(func() {
		s.mu.Lock()
		s.closing = true
		s.mu.Unlock()
		s.cancel()
		go func() {
			s.calls.Wait()
			close(s.done)
		}()
	})
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// applyConn records a folder read's result for c's entry, when c is newer
// than the result that set the connectivity evidence: a failure, an
// uncertain mapping, connClear, or connRead, which leaves an
// uncertain mapping held but as new as c, so an older result can't replace
// it.
func (s *Set) applyConn(c *call, kind connKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv := c.srv
	if c.seq <= srv.conn.seq {
		return
	}
	if kind == connRead && srv.conn.kind == connUncertain {
		srv.conn.seq = c.seq
		return
	}
	switch kind {
	case connFailed:
		srv.conn = evidence{kind: kind, seq: c.seq, state: status.StateUnreachable}
	case connRefused:
		srv.conn = evidence{kind: kind, seq: c.seq, state: status.StateKeyRefused, retryAt: srv.key.RetryAt()}
	case connUncertain:
		srv.conn = evidence{kind: kind, seq: c.seq, state: status.StateUnusable}
	default:
		srv.conn = evidence{seq: c.seq}
	}
	s.reconcileLocked(c.id, srv)
}

// applyFailure records err, or clears the unresolved refresh failure for a
// nil err, when seq is newer than the result that last set it.
func (s *Set) applyFailure(seq uint64, id string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv := s.byID[id]
	if seq <= srv.failure.seq {
		return
	}
	srv.failure = evidence{seq: seq}
	if err != nil {
		srv.failure.state = status.StateRefreshFailed
	}
	s.reconcileLocked(id, srv)
}

func (srv *server) state() string {
	return cmp.Or(srv.conn.state, srv.failure.state)
}

// reconcileLocked reports srv's media_server condition from its evidence,
// the connectivity state first, while the Set is the published one.
func (s *Set) reconcileLocked(id string, srv *server) {
	if !s.active || s.fenced {
		return
	}
	var facts health.Facts
	state := srv.state()
	if state != "" {
		facts.SetText(status.FactState, health.Text(state))
	}
	if !srv.conn.retryAt.IsZero() {
		facts.SetInstant(status.FactRetryAt, srv.conn.retryAt)
	}
	s.alerts.Report(status.CodeMediaServer, id, state != "", facts)
}

// PingServer is the settings connection test of cfg: it builds cfg's
// adapter, reads its folders under 30 s, drops the adapter, and resolves
// the folders against roots as every call does. It fails when the read
// fails or yields no usable folder, when the mapping is ambiguous or
// uncertain, and when the roots are known and none of them matches a
// library. Otherwise it answers the mapping the resolver made. It touches
// no condition, since cfg may hold edited, unsaved values.
func PingServer(ctx context.Context, kinds []AdapterKind, deps mediasource.Deps, cfg Config, roots RootsFunc, dir Dir) (MappingReport, error) {
	kind, err := kindOf(kinds, &cfg)
	if err != nil {
		return MappingReport{}, err
	}
	ad, serr := build(kind, &cfg, deps)
	if serr != nil {
		return MappingReport{}, serr
	}
	if roots == nil || !comparableDir(dir) {
		return MappingReport{}, errtext.New("a media server check needs a roots reader and a comparable directory reader")
	}
	ctx, cancel := context.WithTimeout(ctx, pingServerTimeout)
	defer cancel()
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	// A Set of this one entry that never reports, so the test resolves the
	// way every call does.
	s := &Set{roots: roots, log: log, byID: map[string]*server{cfg.ID: {adapter: ad, cfg: cfg}}, ids: []string{cfg.ID}, dir: dir, seq: new(atomic.Uint64), checking: true}
	s.life, s.cancel = context.WithCancel(context.Background())
	defer s.cancel()
	c, err := s.enter(ctx, cfg.ID, "folder read")
	if err != nil {
		return MappingReport{}, err
	}
	defer c.done()
	res, err := c.folders(false)
	if err != nil {
		return MappingReport{}, err
	}
	rep := res.report(cfg.ID, cfg.secrets())
	switch {
	case !rep.Known:
	case len(res.ambiguous) > 0:
		a := res.ambiguous[0]
		local := a.units
		if len(local) == 0 {
			local = []string{a.unit}
		}
		return rep, &ServerError{Server: cfg.ID, Op: "connection test", Cause: CauseAmbiguous, Answered: true, Folders: res.numbers(a.folders), Local: local}
	case res.mapper == nil && res.uncertain():
		return rep, c.uncertain(res, "connection test")
	case len(res.pairs) == 0:
		return rep, &ServerError{Server: cfg.ID, Op: "connection test", Cause: CauseNoMatch, Answered: true}
	}
	return rep, nil
}

// guard runs call, one call on c's adapter, under panicguard, unless the server has
// refused its key and waits.
func (c *call) guard(call func() error) error {
	return c.srv.key.Call(c.run, func() error { return guard(c.id, call) })
}

// guard runs call, one call on server id's adapter, under panicguard.
func guard(id string, call func() error) error {
	return panicguard.Run(slog.Default(), "media_server.adapter.panicked", call, "media_server_id", id)
}

// bound is s with every secret redacted, in its own spelling and its
// path-escaped one, then sanitised and capped, the redaction first so the
// cut leaves no secret's prefix.
func bound(s string, secrets []string) string {
	needles := slices.Clone(secrets)
	for _, sec := range secrets {
		if esc := url.PathEscape(sec); esc != sec {
			needles = append(needles, esc)
		}
	}
	out, _ := textsafe.SanitizeSingleLineCapped(s, maxServerText, serverMarker, needles...)
	return out
}
