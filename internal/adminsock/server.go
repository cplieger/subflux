package adminsock

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/ownersock"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
)

// The socket's read bounds, the HTTP port's; it has no write timeout, since
// store-status --verify runs as long as the store is large.
const (
	maxBody           = 4 << 10
	readTimeout       = 10 * time.Second
	readHeaderTimeout = 10 * time.Second
	maxHeaderBytes    = 64 << 10
)

type inspector interface {
	Inspect(ctx context.Context, verify bool) (statedb.Inspection, error)
}

// reach is how subflux is reached, for the day a wrong entry keeps everybody out. Each
// takes a list whole.
type reach interface {
	AllowHosts(ctx context.Context, names []string) error
	TrustProxies(ctx context.Context, proxies []string) error
}

type rootCerts interface {
	RootFingerprint() [sha256.Size]byte
	ServingFingerprint() [sha256.Size]byte
	StageRoot() ([sha256.Size]byte, error)
	ActivateRoot(candidate [sha256.Size]byte) error
}

var (
	_ inspector = (*statedb.Store)(nil)
	_ rootCerts = (*httpserver.Certs)(nil)
)

// Deps is what the socket's commands run through. Every field but Logger
// is required; a nil Logger is slog.Default().
type Deps struct {
	// Accounts answers access's commands for the accounts (accessadmin.Handler).
	Accounts http.Handler
	Reach    reach
	Store    inspector
	Certs    rootCerts
	Logger   *slog.Logger
}

// Server answers the admin socket.
type Server struct {
	deps Deps
}

// New returns a Server over d.
func New(d Deps) *Server {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &Server{deps: d}
}

// Serve answers on ln, a Listen listener, until ctx ends, then shuts down
// within httpserver's default grace, waiting for the requests in flight; it
// returns a serve error at once. A request on a connection Listen did not
// peer-check is refused.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := httpserver.New(s.handler())
	srv.ReadTimeout = readTimeout
	srv.ReadHeaderTimeout = readHeaderTimeout
	srv.MaxHeaderBytes = maxHeaderBytes
	srv.ConnContext = ownersock.ConnContext
	srv.ErrorLog = slog.NewLogLogger(s.deps.Logger.Handler(), slog.LevelWarn)
	return httpserver.Run(ctx, srv, ln)
}

// handler serves POST / with one JSON Request, answering a Reply or an Error,
// and the commands for the accounts at their own path.
func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /{$}", s.handle)
	mux.Handle(accessadmin.Path, s.deps.Accounts)
	return httpserver.Recoverer(httpserver.WithRecoverLogger(s.deps.Logger))(mux)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	uid, ok := ownersock.Peer(r.Context())
	if !ok {
		s.deps.Logger.Warn("admin.peer.refused", "detail", "a request on an unverified admin socket connection was refused")
		writeJSON(w, http.StatusForbidden, &Error{Code: "peer_unverified", Message: "the admin socket answers only connections whose peer it verified"})
		return
	}
	req, err := decode(w, r)
	if err != nil {
		s.fail(w, r, uid, &req, err)
		return
	}
	reply, err := s.run(r.Context(), &req)
	if err != nil {
		s.fail(w, r, uid, &req, err)
		return
	}
	s.deps.Logger.Info("admin.command.done", "command", req.Command.String(), "peer_uid", uid)
	writeJSON(w, http.StatusOK, reply)
}

// decode reads exactly one Request of at most maxBody bytes.
func decode(w http.ResponseWriter, r *http.Request) (Request, error) {
	var req Request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			return Request{}, errTooLarge
		}
		return Request{}, errMalformed
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		return Request{}, errMalformed
	}
	return req, nil
}

func (s *Server) run(ctx context.Context, req *Request) (Reply, error) {
	switch req.Command {
	case StoreStatus:
		in, err := s.deps.Store.Inspect(ctx, req.Verify)
		if err != nil {
			return Reply{}, &inspectError{err}
		}
		return Reply{Inspection: &in}, nil
	case AllowedHosts:
		return Reply{}, s.deps.Reach.AllowHosts(ctx, req.List)
	case TrustedProxies:
		return Reply{}, s.deps.Reach.TrustProxies(ctx, req.List)
	case Fingerprint:
		return s.fingerprints(""), nil
	case StageRoot, ActivateRoot:
		return s.rotate(req)
	}
	return Reply{}, errUnknownCommand
}

// rotate runs StageRoot or ActivateRoot; fail answers a root refusal in
// subflux's words.
func (s *Server) rotate(req *Request) (Reply, error) {
	if req.Command == StageRoot {
		candidate, err := s.deps.Certs.StageRoot()
		if err != nil {
			return Reply{}, err
		}
		return s.fingerprints(FingerprintText(candidate)), nil
	}
	fp, err := parseFingerprint(req.Fingerprint)
	if err != nil {
		return Reply{}, err
	}
	if err := s.deps.Certs.ActivateRoot(fp); err != nil {
		return Reply{}, err
	}
	return s.fingerprints(""), nil
}

// fingerprints answers the live root's and the serving certificate's
// fingerprints beside candidate's text.
func (s *Server) fingerprints(candidate string) Reply {
	c := s.deps.Certs
	return Reply{Fingerprints: &Fingerprints{
		Root: FingerprintText(c.RootFingerprint()), Serving: FingerprintText(c.ServingFingerprint()), Candidate: candidate,
	}}
}

// inspectError is the store's refusal of an inspection: a damaged row or no
// settings in force, which the operator acts on, so its text is answered.
type inspectError struct{ err error }

func (e *inspectError) Error() string      { return e.Said().String() }
func (e *inspectError) Said() errtext.Said { return errtext.Say("%w", e.err) }
func (e *inspectError) Unwrap() error      { return e.err }

var (
	errTooLarge  = errtext.New("the admin socket request is over 4 KiB")
	errMalformed = errtext.New("the admin socket request is not one JSON object of known fields")
)

// refusal is how an error is answered, logged at level; any other error is
// logged and answered as internal. match reports whether it matches and the
// fixed words it answers, the line of subflux's own sentinel, which names the
// remedy, never another error's text.
type refusal struct {
	match  func(error) (string, bool)
	code   string
	status int
	level  slog.Level
}

// own answers the line of subflux's own sentinel target.
func own(target error) func(error) (string, bool) {
	return func(err error) (string, bool) { return errtext.Line(target), errors.Is(err, target) }
}

// rootRefused answers subflux's words for an httpserver root refusal.
func rootRefused(err error) (string, bool) {
	words, ok := rootWords(err)
	return words.String(), ok
}

// inspected answers an inspectError's line.
func inspected(err error) (string, bool) {
	e, ok := errors.AsType[*inspectError](err)
	if !ok {
		return "", false
	}
	return errtext.Line(e), true
}

// entriesRefused names the entries of a list that is refused by their places.
func entriesRefused(err error) (string, bool) {
	fields, ok := errors.AsType[errcode.FieldErrors](err)
	if !ok {
		return "", false
	}
	var at []string
	for _, f := range fields {
		_, i, _ := strings.Cut(strings.TrimSuffix(f.Path, "]"), "[")
		if n, err := strconv.Atoi(i); err == nil {
			at = append(at, strconv.Itoa(n+1))
		}
	}
	if len(at) == 0 {
		return "the list is too long, so nothing is changed", true
	}
	return "nothing is changed, since the list cannot hold its entry " + strings.Join(at, ", "), true
}

const codeBadRequest = "bad_request"

var refusals = []refusal{
	{own(errTooLarge), "body_too_large", http.StatusRequestEntityTooLarge, slog.LevelInfo},
	{own(errMalformed), codeBadRequest, http.StatusBadRequest, slog.LevelInfo},
	{own(errUnknownCommand), "unknown_command", http.StatusBadRequest, slog.LevelInfo},
	{own(errFingerprintMalformed), codeBadRequest, http.StatusBadRequest, slog.LevelInfo},
	{entriesRefused, "invalid_request", http.StatusBadRequest, slog.LevelInfo},
	{rootRefused, "root_refused", http.StatusConflict, slog.LevelWarn},
	{inspected, "inspect_failed", http.StatusInternalServerError, slog.LevelError},
}

// fail answers err, with the file names and fingerprints of a root
// refusal. Its log names the command, the peer and the refusal.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, uid int, req *Request, err error) {
	for _, f := range refusals {
		if msg, ok := f.match(err); ok {
			s.deps.Logger.Log(r.Context(), f.level, "admin.command.refused", "command", req.Command.String(), "peer_uid", uid, "code", f.code, "error", msg, "", errtext.Detail(err))
			writeJSON(w, f.status, &Error{Code: f.code, Message: msg, Root: RootRefusalOf(err)})
			return
		}
	}
	if r.Context().Err() == nil {
		s.deps.Logger.Error("admin.command.failed", "command", req.Command.String(), "peer_uid", uid, "error", errtext.Line(err), "", errtext.Detail(err))
	}
	writeJSON(w, http.StatusInternalServerError, &Error{Code: "internal_error", Message: "the command failed; the server log names why"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
