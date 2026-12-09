package accounts

import (
	"errors"
	"slices"
	"strconv"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/oidc"
	"github.com/cplieger/access/webauthn"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// accessError is an access error as an errtext.Sentence: its text is the
// sentinels and typed facts of err's chain, never access's own text, which
// can quote a configured origin or relying-party ID, and which errtext.Line
// would otherwise render as Go type names.
type accessError struct{ err error }

func (e accessError) Error() string { return e.Said().String() }
func (e accessError) Unwrap() error { return e.err }

// Said is words, built of this file's fixed words, numbers and errtext lines.
func (e accessError) Said() errtext.Said { return errtext.Say("%s", errtext.Own(words(e.err))) }

// words is the first own Sentence in err's chain, else its first access
// fact, else errtext.Line.
func words(err error) string {
	if s, ok := errors.AsType[errtext.Sentence](err); ok {
		return s.Said().String()
	}
	if e, ok := errors.AsType[*webauthn.OriginsError](err); ok {
		reason := access.OriginRejection("unknown")
		if e.Err != nil && slices.Contains(access.OriginRejections(), e.Err.Reason) {
			reason = e.Err.Reason
		}
		return "passkey origin " + strconv.Itoa(e.Index) + " is refused (" + string(reason) + ")"
	}
	for _, s := range sentinelWords {
		if errors.Is(err, s.err) {
			return s.words + causeWords(err)
		}
	}
	return errtext.Line(err)
}

var sentinelWords = []struct {
	err   error
	words string
}{
	{access.ErrOIDCDiscovery, "the OIDC provider's discovery failed"},
	{access.ErrOIDCProviderInvalid, "the OIDC provider's discovery document or keys are refused"},
	{oidc.ErrConfigInvalid, "the OIDC settings are refused"},
	{webauthn.ErrIllegalRPID, "the passkey relying-party ID is illegal"},
	{account.ErrOIDCUnavailable, "the OIDC provider is unavailable"},
	{account.ErrUnknownSSOMode, "the single sign-on mode is unknown"},
	{access.ErrHTTPSRequired, "the request is not HTTPS"},
	{access.ErrAuthBackend, "the account store failed"},
}

// causeWords is ": " and the transport cause's words when err holds one,
// else "".
func causeWords(err error) string {
	if httpclient.CauseOf(err) != httpclient.CauseUnknown {
		return ": " + errtext.Line(err)
	}
	return ""
}
