package provider

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// FailureKind is what the funnel routes a failure on.
type FailureKind uint8

// The failure kinds, from 1, so the zero kind is none.
const (
	Auth FailureKind = iota + 1
	RateLimited
	Transient
	Permanent
	NotFound
)

var kindNames = [...]string{Auth: "auth", RateLimited: "rate_limited", Transient: "transient", Permanent: "permanent", NotFound: "not_found"}

func (k FailureKind) String() string {
	if k >= Auth && k <= NotFound {
		return kindNames[k]
	}
	return fmt.Sprintf("FailureKind(%d)", k)
}

// Failure is the boundary's one classification of a provider failure.
type Failure struct { //nolint:errname // the boundary's one error type, named for what it classifies
	// ctxErr is context.Canceled or context.DeadlineExceeded when the call's
	// context ended it, so errors.Is sees the cause without exposing the
	// unredacted error the Client was handed.
	ctxErr     error
	Host       string        // an entry host the request was sent to; "" for any other
	Msg        errtext.Said  // one line, at most 256 bytes, secrets redacted once the wrapper returns it
	RetryAfter time.Duration // RateLimited only; 0: none given
	Status     int           // 0: no HTTP answer
	Cause      httpclient.Cause
	Kind       FailureKind
	// Whole makes a RateLimited pause cover every op of the provider; only
	// an Exception entry's back-off sets it.
	Whole bool
	spent bool
	// final makes a Transient failure one the Client does not resend: a
	// refused redirect chain or credentialed hop, or a transport failure
	// resendable does not admit.
	final bool
}

func (f *Failure) Error() string { return f.Said().String() }

// kindWords is each kind's words in a Failure's line.
var kindWords = [...]string{
	Auth: "the provider refused the credentials", RateLimited: "the provider is rate limiting",
	Transient: "the provider failed for now", Permanent: "the provider failed", NotFound: "the provider found no such item",
}

// Said is the kind's words, the host, the status and Msg, each left out
// when unset.
func (f *Failure) Said() errtext.Said {
	lead := kindWords[Permanent]
	if f.Kind >= Auth && f.Kind <= NotFound {
		lead = kindWords[f.Kind]
	}
	if f.Host != "" {
		lead += " at " + f.Host
	}
	if f.Status != 0 {
		lead += " with HTTP " + strconv.Itoa(f.Status)
	}
	if f.Msg.String() == "" {
		return errtext.Say("%s", errtext.Own(lead))
	}
	return errtext.Say("%s: %s", errtext.Own(lead), f.Msg)
}

// Spent reports whether f is an Exception entry's request cap refusing a
// request, which says nothing of the subtitle asked for.
func (f *Failure) Spent() bool { return f.spent }

// Unwrap answers the context error that ended the call, or nil.
func (f *Failure) Unwrap() error { return f.ctxErr }

// IsTransient lets httpclient.Do, inside the Client, retry a GET or HEAD on a
// Transient failure that is not final.
func (f *Failure) IsTransient() bool { return f.Kind == Transient && !f.final }

// Fail is how an adapter reports a fault a 200 body carries; the wrapper
// redacts its Msg like every other failure's.
func Fail(k FailureKind, msg errtext.Said) *Failure { return &Failure{Kind: k, Msg: msg} }

// quirkBody bounds the body a Quirk sees.
const quirkBody = 4 << 10

// classifyAnswer is 5.1's table for a non-2xx answer, after the entry's quirk.
// credentialed is whether the schema holds a Secret: a credentialless
// provider's 401 or 403 is Permanent, so it has no credential ladder.
func classifyAnswer(resp *http.Response, body []byte, quirk func(*http.Response, []byte) error, credentialed bool) *Failure {
	host := resp.Request.URL.Hostname()
	if quirk != nil {
		if err := quirk(resp, body); err != nil {
			return quirkFailure(err, host, resp.StatusCode)
		}
	}
	f := &Failure{Host: host, Status: resp.StatusCode, Msg: statusText(resp.StatusCode)}
	switch code := resp.StatusCode; {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		f.Kind = Permanent
		if credentialed {
			f.Kind = Auth
		}
	case code == http.StatusTooManyRequests:
		f.Kind = RateLimited
		f.RetryAfter = max(httpclient.ParseRetryAfterResponse(resp), 0)
	case code == http.StatusNotFound || code == http.StatusGone:
		f.Kind = NotFound
	case httpclient.IsRetryableStatus(code):
		f.Kind = Transient
	default:
		f.Kind = Permanent
	}
	return f
}

// quirkFailure is a quirk's verdict as a *Failure on host, any other error
// Permanent with its errtext line as Msg, with the answer's status when the
// quirk set none.
func quirkFailure(err error, host string, status int) *Failure {
	out := Failure{Kind: Permanent, Msg: errtext.Say("%w", err)}
	if f := (*Failure)(nil); errors.As(err, &f) {
		out = *f
	}
	out.Host = cmp.Or(out.Host, host)
	out.Status = cmp.Or(out.Status, status)
	return &out
}

// transportFailure classifies an error below HTTP: Permanent for an ssrf
// refusal of the URL itself, which a retry meets again, else Transient, since
// a later call can pass, and final unless resendable; with its cause and its
// errtext line as Msg, which names no URL a *url.Error printed (a download
// link's path or query can hold a one-time token no redaction knows),
// carrying the context error when the call's context ended it.
func transportFailure(ctx context.Context, host string, err error) *Failure {
	if f := (*Failure)(nil); errors.As(err, &f) {
		if httpclient.IsPermanent(err) && !f.final {
			marked := *f
			marked.final = true
			return &marked
		}
		return f
	}
	kind := Transient
	if e, ok := errors.AsType[*ssrf.Error](err); ok && urlRefusal(e.Kind) {
		kind = Permanent
	}
	return &Failure{Kind: kind, final: !resendable(ctx, err), Cause: httpclient.CauseOf(err), Host: host, Msg: errtext.Say("%w", err), ctxErr: ctxErr(ctx)}
}

// resendable is whether the Client resends err, which the Failure hides from
// httpclient's retry rule: never under a Permanent mark; then what only the
// Client knows: a proxy's reason, which httpclient does not read, resent for
// an outage on the way to or at the proxy and never for a refused setting,
// login, tunnel, handshake or answer; an address the resolver answered that
// ssrf refused, which the next lookup can change; and a deadline while ctx
// lives, a resolver's or a dialer's bound below the call, which httpclient
// cannot tell from the caller's own (an error joining such a deadline with
// another verdict takes this rule); else httpclient.IsTransient. The resend
// waits the Client's backoff, not a delay err may hint.
func resendable(ctx context.Context, err error) bool {
	if httpclient.IsPermanent(err) {
		return false
	}
	if e, ok := errors.AsType[*ssrf.ProxyError](err); ok {
		switch e.Reason {
		case ssrf.ProxyLookupFailed, ssrf.ProxyDialFailed, ssrf.ProxyTimeout, ssrf.ProxyClosed, ssrf.ProxyUnavailable:
			return true
		}
		return false
	}
	if e, ok := errors.AsType[*ssrf.Error](err); ok && (e.Kind == ssrf.KindNonPublicIP || e.Kind == ssrf.KindPolicyDenied) {
		return true
	}
	if ctxErr(ctx) == nil && errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	return httpclient.IsTransient(err)
}

// urlRefusal reports whether ssrf refuses with k for the URL alone, before
// any lookup.
func urlRefusal(k ssrf.ErrorKind) bool {
	switch k {
	case ssrf.KindInvalidURL, ssrf.KindBadScheme, ssrf.KindEmptyHost, ssrf.KindLocalhost, ssrf.KindBareHostname, ssrf.KindBadPort,
		ssrf.KindInvalidHost:
		return true
	default:
		return false
	}
}

// statusText is net/http's fixed text for code.
func statusText(code int) errtext.Said { return errtext.Say("%s", errtext.Own(http.StatusText(code))) }

// ctxErr is ctx's error once it has ended. A deadline err carries while ctx
// lives is a bound below the call, a resolver's or a dialer's, which
// resendable resends unless it is marked Permanent.
func ctxErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}
