package accounts

import (
	"errors"
	"slices"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/oidc"
	"github.com/cplieger/access/webauthn"
	"github.com/cplieger/subflux/internal/errtext"
)

// accessError is err with accessWords: access's own text can quote a
// configured origin or relying-party ID, and errtext.Line cannot read
// access's types.
func accessError(err error) error { return errtext.Wrap(err, accessWords) }

// errAuthBackend is access.ErrAuthBackend with accessWords, the operand of
// the store failures accounts' own reads return.
var errAuthBackend = accessError(access.ErrAuthBackend)

// accessWords is the words for the first access fact in err's chain, then
// the HTTP status a discovery answered or the transport cause it holds, if
// any.
func accessWords(err error) (errtext.Said, bool) {
	if e, ok := errors.AsType[*webauthn.OriginsError](err); ok {
		reason := access.OriginRejection("unknown")
		if e.Err != nil && slices.Contains(access.OriginRejections(), e.Err.Reason) {
			reason = e.Err.Reason
		}
		return errtext.Say("passkey origin %d is refused (%s)", e.Index, errtext.Own(string(reason))), true
	}
	for _, s := range sentinelWords {
		if !errors.Is(err, s.err) {
			continue
		}
		if d, ok := errors.AsType[*access.OIDCDiscoveryError](err); ok && d.Status != 0 {
			return errtext.Say("%s: HTTP %d", s.words, d.Status), true
		}
		if cause, ok := errtext.Transport(err); ok {
			return errtext.Say("%s: %s", s.words, cause), true
		}
		return s.words, true
	}
	return errtext.Said{}, false
}

var sentinelWords = []struct {
	err   error
	words errtext.Said
}{
	{access.ErrOIDCDiscovery, errtext.Say("the OIDC provider's discovery failed")},
	{access.ErrOIDCProviderInvalid, errtext.Say("the OIDC provider's discovery document or keys are refused")},
	{oidc.ErrConfigInvalid, errtext.Say("the OIDC settings are refused")},
	{webauthn.ErrIllegalRPID, errtext.Say("the passkey relying-party ID is illegal")},
	{account.ErrOIDCUnavailable, errtext.Say("the OIDC provider is unavailable")},
	{account.ErrUnknownSSOMode, errtext.Say("the single sign-on mode is unknown")},
	{access.ErrHTTPSRequired, errtext.Say("the request is not HTTPS")},
	{access.ErrAuthBackend, errtext.Say("the account store failed")},
}
