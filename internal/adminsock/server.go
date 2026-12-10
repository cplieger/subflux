package adminsock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/httpserver/v2"
	"github.com/cplieger/go/textsafe"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/statedb"
)

// The socket's read bounds, the HTTP port's; it has no write timeout, since
// store --verify runs as long as the store is large.
const (
	maxBody           = 4 << 10
	readTimeout       = 10 * time.Second
	readHeaderTimeout = 10 * time.Second
	maxHeaderBytes    = 64 << 10
)

type accountActions interface {
	TemporaryPassword(ctx context.Context, username string) (accounts.IssuedPassword, error)
	CreateUser(ctx context.Context, username, password, role string) error
	CreateKey(ctx context.Context, username, label string, scopes []string) (string, error)
	SetupToken(ctx context.Context) (string, error)
}

// PasswordLogin is EnablePasswordLogin's outcome: Fields when it was
// refused and nothing was written, AlreadyOn when there is no file.
type PasswordLogin struct {
	Fields    []formschema.FieldError
	AlreadyOn bool
}

type passwordLogin interface {
	EnablePasswordLogin(ctx context.Context) (PasswordLogin, error)
}

type inspector interface {
	Inspect(ctx context.Context, o statedb.InspectOptions) (statedb.Inspection, error)
}

var (
	_ accountActions = (*accounts.Service)(nil)
	_ inspector      = (*statedb.Store)(nil)
)

// Deps is what the socket's commands run through. Every field but Logger
// is required; a nil Logger is slog.Default().
type Deps struct {
	Accounts accountActions
	Settings passwordLogin
	Store    inspector
	Logger   *slog.Logger
}

// Server answers the admin socket's one route.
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

// Serve answers on ln until ctx ends, then shuts down within httpserver's
// default grace, waiting for the requests in flight; it returns a serve
// error at once.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := httpserver.New(s.handler())
	srv.ReadTimeout = readTimeout
	srv.ReadHeaderTimeout = readHeaderTimeout
	srv.MaxHeaderBytes = maxHeaderBytes
	srv.ErrorLog = slog.NewLogLogger(s.deps.Logger.Handler(), slog.LevelWarn)
	return httpserver.Run(ctx, srv, ln)
}

// handler serves POST / with one JSON Request, answering a Reply or an
// Error.
func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /{$}", s.handle)
	return httpserver.Recoverer(httpserver.WithRecoverLogger(s.deps.Logger))(mux)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	req, err := decode(w, r)
	if err != nil {
		s.fail(w, r, &req, err)
		return
	}
	reply, err := s.run(r.Context(), &req)
	if err != nil {
		s.fail(w, r, &req, err)
		return
	}
	s.deps.Logger.Info("adminsock: command", "command", req.Command.String(), "username", textsafe.SanitizeSingleLine(req.Username))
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
	a := s.deps.Accounts
	switch req.Command {
	case TemporaryPassword:
		pw, err := a.TemporaryPassword(ctx, req.Username)
		if err != nil {
			return Reply{}, err
		}
		return Reply{Secret: pw.Secret, Issued: &Issued{
			ExpiresAt: pw.ExpiresAt, HTTPSOrigin: pw.HTTPSOrigin, Dormant: pw.Dormant, PasswordKept: pw.PasswordKept,
		}}, nil
	case CreateUser:
		return Reply{}, a.CreateUser(ctx, req.Username, req.Password, req.Role)
	case CreateKey:
		key, err := a.CreateKey(ctx, req.Username, req.Label, req.Scopes)
		return Reply{Secret: key}, err
	case SetupToken:
		tok, err := a.SetupToken(ctx)
		return Reply{Secret: tok}, err
	case EnablePasswordLogin:
		out, err := s.deps.Settings.EnablePasswordLogin(ctx)
		return Reply{Fields: out.Fields, AlreadyOn: out.AlreadyOn}, err
	case Store:
		if req.Repair && !req.Verify {
			return Reply{}, errRepairNeedsVerify
		}
		in, err := s.deps.Store.Inspect(ctx, statedb.InspectOptions{Verify: req.Verify, Repair: req.Repair})
		if err != nil {
			return Reply{}, &inspectError{err}
		}
		return Reply{Inspection: &in}, nil
	}
	return Reply{}, errUnknownCommand
}

// errRepairNeedsVerify is a Store request asking for Repair without Verify.
var errRepairNeedsVerify = errtext.New("adminsock: repair needs verify")

// inspectError is the store's refusal of an inspection: a damaged row or no
// settings in force, which the operator acts on, so its text is answered.
type inspectError struct{ err error }

func (e *inspectError) Error() string      { return e.Said().String() }
func (e *inspectError) Said() errtext.Said { return errtext.Say("%w", e.err) }
func (e *inspectError) Unwrap() error      { return e.err }

var (
	errTooLarge  = errtext.New("adminsock: the request is over 4 KiB")
	errMalformed = errtext.New("adminsock: the request is not one JSON object of known fields")
)

// refusal is how an error is answered, logged at level; any other error is
// logged and answered as internal. match reports whether it matches and the
// message it answers: fixed words for an access refusal, since access's
// text is not subflux's, and subflux's own words for its own.
type refusal struct {
	match  func(error) (string, bool)
	code   string
	status int
	level  slog.Level
}

// refused answers words for an error matching target.
func refused(target error, words string) func(error) (string, bool) {
	return func(err error) (string, bool) { return words, errors.Is(err, target) }
}

// own answers the line of subflux's own sentinel target.
func own(target error) func(error) (string, bool) {
	return refused(target, errtext.Line(target))
}

func usernameRefused(err error) (string, bool) {
	e, ok := errors.AsType[*account.UsernameError](err)
	if !ok {
		return "", false
	}
	return "the username " + textReason(e.Reason, "is refused"), true
}

func passwordRefused(err error) (string, bool) {
	e, ok := errors.AsType[*access.PasswordError](err)
	if !ok {
		return "", false
	}
	switch e.Reason {
	case access.PasswordTooShort:
		return fmt.Sprintf("the password must be at least %d characters", e.Min), true
	case access.PasswordTooLong:
		return fmt.Sprintf("the password must be at most %d characters", e.Max), true
	case access.PasswordContainsUsername:
		return "the password contains the username", true
	case access.PasswordContainsForbiddenWord:
		return "the password contains a forbidden word", true
	case access.PasswordCommon:
		return "the password is too common", true
	case access.PasswordBreached:
		return "the password appears in a known breach", true
	case access.PasswordIsTemporary:
		return "the password is the temporary password", true
	}
	return "the password is refused", true
}

func textRefused(err error) (string, bool) {
	e, ok := errors.AsType[*account.TextError](err)
	if !ok {
		return "", false
	}
	switch e.Field {
	case account.TextFieldLabel:
		return "the label " + textReason(e.Reason, "is refused"), true
	case account.TextFieldDisplayName:
		return "the display name " + textReason(e.Reason, "is refused"), true
	}
	return "a text is refused", true
}

// textReason is account's text refusal reason r in words, otherwise when r
// is none of account's reasons.
func textReason(r, otherwise string) string {
	switch r {
	case account.ReasonEmpty:
		return "is empty"
	case account.ReasonDisallowedCharacter:
		return "holds a disallowed character"
	case account.ReasonTooLong:
		return "is too long"
	}
	return otherwise
}

// inspected answers an inspectError's line.
func inspected(err error) (string, bool) {
	e, ok := errors.AsType[*inspectError](err)
	if !ok {
		return "", false
	}
	return errtext.Line(e), true
}

const codeUsernameInvalid = "username_invalid"

var refusals = []refusal{
	{own(errTooLarge), "body_too_large", http.StatusRequestEntityTooLarge, slog.LevelInfo},
	{own(errMalformed), "bad_request", http.StatusBadRequest, slog.LevelInfo},
	{own(errUnknownCommand), "unknown_command", http.StatusBadRequest, slog.LevelInfo},
	{own(errRepairNeedsVerify), "bad_request", http.StatusBadRequest, slog.LevelInfo},
	{refused(account.ErrNotFound, "the user does not exist"), "not_found", http.StatusNotFound, slog.LevelInfo},
	{refused(access.ErrUsernameEmpty, "the username is empty"), codeUsernameInvalid, http.StatusBadRequest, slog.LevelInfo},
	{refused(access.ErrUsernameInvalid, "the username holds a disallowed character"), codeUsernameInvalid, http.StatusBadRequest, slog.LevelInfo},
	{usernameRefused, codeUsernameInvalid, http.StatusBadRequest, slog.LevelInfo},
	{refused(account.ErrUsernameTaken, "the username is taken"), "username_taken", http.StatusConflict, slog.LevelInfo},
	{passwordRefused, "password_rejected", http.StatusBadRequest, slog.LevelInfo},
	{refused(access.ErrBreachCheckUnavailable, "the breached-password check is unavailable"), "breach_check_unavailable", http.StatusServiceUnavailable, slog.LevelInfo},
	{own(accounts.ErrUnknownRole), "role_invalid", http.StatusBadRequest, slog.LevelInfo},
	{refused(account.ErrUnknownScope, "a key scope is unknown"), "unknown_scope", http.StatusBadRequest, slog.LevelInfo},
	{textRefused, "label_invalid", http.StatusBadRequest, slog.LevelInfo},
	{refused(account.ErrKeyLabelTaken, "a key with this label already exists"), "label_taken", http.StatusConflict, slog.LevelInfo},
	{refused(account.ErrSetupComplete, "setup is already complete"), "setup_complete", http.StatusConflict, slog.LevelInfo},
	{refused(account.ErrSSOLinked, "the user signs in only by single sign-on"), "sso_linked", http.StatusForbidden, slog.LevelInfo},
	{own(accounts.ErrNoRecoveryMethod), "no_recovery_method", http.StatusConflict, slog.LevelInfo},
	{refused(account.ErrPolicyRefused, "the account policy refuses it"), "forbidden", http.StatusForbidden, slog.LevelInfo},
	{inspected, "inspect_failed", http.StatusInternalServerError, slog.LevelError},
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, req *Request, err error) {
	for _, f := range refusals {
		if msg, ok := f.match(err); ok {
			s.deps.Logger.Log(r.Context(), f.level, "adminsock: command refused", "command", req.Command.String(), "username", textsafe.SanitizeSingleLine(req.Username), "code", f.code, "error", msg)
			writeJSON(w, f.status, &Error{Code: f.code, Message: msg})
			return
		}
	}
	if r.Context().Err() == nil {
		s.deps.Logger.Error("adminsock: command failed", "command", req.Command.String(), "error", errtext.Line(err))
	}
	writeJSON(w, http.StatusInternalServerError, &Error{Code: "internal_error", Message: "the command failed; the server log names why"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
