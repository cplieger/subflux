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
	"slices"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/ownersock"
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
	ResetSecondFactor(ctx context.Context, username string) (int64, error)
	RelinkOIDC(ctx context.Context, username string) (accounts.IssuedPassword, error)
	CreateUser(ctx context.Context, username, role string) (accounts.IssuedPassword, error)
	CreateKey(ctx context.Context, username, label string, scopes []string) (accounts.IssuedKey, error)
	SetupToken(ctx context.Context) (string, error)
}

// PasswordLogin is EnablePasswordLogin's outcome: Fields when the settings
// refused it, the save's or the snapshot's, AlreadyOn when the settings in
// force are unconfigured, the accepted defaults of a start with no
// config.yaml.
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

type rootCerts interface {
	RootFingerprint() [sha256.Size]byte
	ServingFingerprint() [sha256.Size]byte
	StageRoot() ([sha256.Size]byte, error)
	ActivateRoot(candidate [sha256.Size]byte) error
}

var (
	_ accountActions = (*accounts.Service)(nil)
	_ inspector      = (*statedb.Store)(nil)
	_ rootCerts      = (*httpserver.Certs)(nil)
)

// Deps is what the socket's commands run through. Every field but Logger
// is required; a nil Logger is slog.Default().
type Deps struct {
	Accounts accountActions
	Settings passwordLogin
	Store    inspector
	Certs    rootCerts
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

// handler serves POST / with one JSON Request, answering a Reply or an
// Error.
func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /{$}", s.handle)
	return httpserver.Recoverer(httpserver.WithRecoverLogger(s.deps.Logger))(mux)
}

// target is what a command acted on, for its log line: IDs the store
// resolved, never the username the request named, which can hold anything
// pasted into it.
type target struct{ user, key int64 }

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	uid, ok := ownersock.Peer(r.Context())
	if !ok {
		s.deps.Logger.Warn("a request on an unverified admin socket connection was refused")
		writeJSON(w, http.StatusForbidden, &Error{Code: "peer_unverified", Message: "the admin socket answers only connections whose peer it verified"})
		return
	}
	req, err := decode(w, r)
	if err != nil {
		s.fail(w, r, uid, &req, err)
		return
	}
	reply, t, err := s.run(r.Context(), &req)
	if err != nil {
		s.fail(w, r, uid, &req, err)
		return
	}
	attrs := []any{"command", req.Command.String(), "peer_uid", uid}
	if t.user != 0 {
		attrs = append(attrs, "user", t.user)
	}
	if t.key != 0 {
		attrs = append(attrs, "key", t.key)
	}
	s.deps.Logger.Info("admin socket command", attrs...)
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

func (s *Server) run(ctx context.Context, req *Request) (Reply, target, error) {
	a := s.deps.Accounts
	switch req.Command {
	case TemporaryPassword:
		return issuedReply(a.TemporaryPassword(ctx, req.Username))
	case ResetSecondFactor:
		user, err := a.ResetSecondFactor(ctx, req.Username)
		return Reply{}, target{user: user}, err
	case RelinkOIDC:
		return issuedReply(a.RelinkOIDC(ctx, req.Username))
	case CreateUser:
		return issuedReply(a.CreateUser(ctx, req.Username, req.Role))
	case CreateKey:
		key, err := a.CreateKey(ctx, req.Username, req.Label, req.Scopes)
		return Reply{Secret: key.Secret}, target{user: key.UserID, key: key.KeyID}, err
	case SetupToken:
		tok, err := a.SetupToken(ctx)
		return Reply{Secret: tok}, target{}, err
	case EnablePasswordLogin:
		out, err := s.deps.Settings.EnablePasswordLogin(ctx)
		return Reply{Fields: out.Fields, AlreadyOn: out.AlreadyOn}, target{}, err
	case Store:
		if req.Repair && !req.Verify {
			return Reply{}, target{}, errRepairNeedsVerify
		}
		in, err := s.deps.Store.Inspect(ctx, statedb.InspectOptions{Verify: req.Verify, Repair: req.Repair})
		if err != nil {
			return Reply{}, target{}, &inspectError{err}
		}
		return Reply{Inspection: &in}, target{}, nil
	case Fingerprint:
		return s.fingerprints(""), target{}, nil
	case StageRoot, ActivateRoot:
		reply, err := s.rotate(req)
		return reply, target{}, err
	}
	return Reply{}, target{}, errUnknownCommand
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

func issuedReply(pw accounts.IssuedPassword, err error) (Reply, target, error) {
	if err != nil {
		return Reply{}, target{}, err
	}
	return Reply{Secret: pw.Secret, Issued: &Issued{
		ExpiresAt: pw.ExpiresAt, HTTPSOrigin: pw.HTTPSOrigin, Dormant: pw.Dormant, PasswordKept: pw.PasswordKept, Owner: pw.Owner,
	}}, target{user: pw.UserID}, nil
}

// errRepairNeedsVerify is a Store request asking for Repair without Verify.
var errRepairNeedsVerify = errtext.New("a store repair needs a verify")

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
// fixed words it answers, never an error's text: a sentence of subflux's
// for an access refusal, and the line of subflux's own sentinel, which
// names the remedy.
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

func textRefused(err error) (string, bool) {
	e, ok := errors.AsType[*account.TextError](err)
	if !ok {
		return "", false
	}
	switch e.Field {
	case account.TextFieldLabel:
		return "the key label " + textReason(e.Reason, "is refused"), true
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

// policyRefused answers subflux's words for its own policy reasons, else
// an access reason as its code word.
func policyRefused(err error) (string, bool) {
	if !errors.Is(err, account.ErrPolicyRefused) {
		return "", false
	}
	e, ok := errors.AsType[*account.PolicyError](err)
	if !ok {
		return "the account policy refuses the command", true
	}
	if words, own := accounts.PolicyWords(e.Reason); own {
		return words, true
	}
	if slices.Contains(account.PolicyReasons(), e.Reason) {
		return "the account policy refuses the command: " + e.Reason, true
	}
	return "the account policy refuses the command", true
}

const (
	codeBadRequest       = "bad_request"
	codeUsernameInvalid  = "username_invalid"
	codeNoRecoveryMethod = "no_recovery_method"
)

var refusals = []refusal{
	{own(errTooLarge), "body_too_large", http.StatusRequestEntityTooLarge, slog.LevelInfo},
	{own(errMalformed), codeBadRequest, http.StatusBadRequest, slog.LevelInfo},
	{own(errUnknownCommand), "unknown_command", http.StatusBadRequest, slog.LevelInfo},
	{own(errRepairNeedsVerify), codeBadRequest, http.StatusBadRequest, slog.LevelInfo},
	{own(errFingerprintMalformed), codeBadRequest, http.StatusBadRequest, slog.LevelInfo},
	{refused(account.ErrNotFound, "no user has that username"), "not_found", http.StatusNotFound, slog.LevelInfo},
	{refused(access.ErrUsernameEmpty, "the username is empty"), codeUsernameInvalid, http.StatusBadRequest, slog.LevelInfo},
	{refused(access.ErrUsernameInvalid, "the username holds a disallowed character"), codeUsernameInvalid, http.StatusBadRequest, slog.LevelInfo},
	{usernameRefused, codeUsernameInvalid, http.StatusBadRequest, slog.LevelInfo},
	{refused(account.ErrUsernameTaken, "the username is taken"), "username_taken", http.StatusConflict, slog.LevelInfo},
	{own(accounts.ErrUnknownRole), "role_invalid", http.StatusBadRequest, slog.LevelInfo},
	{refused(account.ErrUnknownScope, "a key scope is unknown"), "unknown_scope", http.StatusBadRequest, slog.LevelInfo},
	{textRefused, "label_invalid", http.StatusBadRequest, slog.LevelInfo},
	{refused(account.ErrKeyLabelTaken, "the user already has a key with that label"), "label_taken", http.StatusConflict, slog.LevelInfo},
	{refused(account.ErrSetupComplete, "setup is complete: a user exists, so create users with create-user"), "setup_complete", http.StatusConflict, slog.LevelInfo},
	{refused(account.ErrSSOLinked, "the account signs in only by single sign-on while it is linked; relink-oidc replaces the link with a temporary password"), "sso_linked", http.StatusForbidden, slog.LevelInfo},
	{own(accounts.ErrOwnerNeedsPasswordLogin), codeNoRecoveryMethod, http.StatusConflict, slog.LevelInfo},
	{own(accounts.ErrNoCredentialToSet), codeNoRecoveryMethod, http.StatusConflict, slog.LevelInfo},
	{own(accounts.ErrAuthSectionUnloaded), codeNoRecoveryMethod, http.StatusConflict, slog.LevelInfo},
	{own(accounts.ErrSSOOff), codeNoRecoveryMethod, http.StatusConflict, slog.LevelInfo},
	{own(accounts.ErrSSOUnavailable), codeNoRecoveryMethod, http.StatusConflict, slog.LevelInfo},
	{own(accounts.ErrNoRecoveryMethod), codeNoRecoveryMethod, http.StatusConflict, slog.LevelInfo},
	{own(accounts.ErrNoSecondFactor), "no_second_factor", http.StatusConflict, slog.LevelInfo},
	{own(accounts.ErrNotLinked), "not_linked", http.StatusConflict, slog.LevelInfo},
	{refused(account.ErrOwnerNeedsBreakGlass, "the owner would be left without a password to sign in with if their other sign-in methods stop working; issue them a temporary password instead"), "owner_needs_break_glass", http.StatusConflict, slog.LevelInfo},
	{policyRefused, "forbidden", http.StatusForbidden, slog.LevelInfo},
	{rootRefused, "root_refused", http.StatusConflict, slog.LevelWarn},
	{inspected, "inspect_failed", http.StatusInternalServerError, slog.LevelError},
}

// fail answers err, with the file names and fingerprints of a root
// refusal. Its log names the command, the peer and the refusal, never the
// request's username.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, uid int, req *Request, err error) {
	for _, f := range refusals {
		if msg, ok := f.match(err); ok {
			s.deps.Logger.Log(r.Context(), f.level, "an admin socket command was refused", "command", req.Command.String(), "peer_uid", uid, "code", f.code, "error", msg, "error_type", errtext.Type(err))
			writeJSON(w, f.status, &Error{Code: f.code, Message: msg, Root: RootRefusalOf(err)})
			return
		}
	}
	if r.Context().Err() == nil {
		s.deps.Logger.Error("an admin socket command failed", "command", req.Command.String(), "peer_uid", uid, "error", errtext.Line(err), "error_type", errtext.Type(err))
	}
	writeJSON(w, http.StatusInternalServerError, &Error{Code: "internal_error", Message: "the command failed; the server log names why"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
