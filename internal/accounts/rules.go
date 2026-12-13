package accounts

import (
	"context"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/subflux/internal/statedb"
)

// The key scopes subflux's API keys carry. No scope manages users or mints
// keys: those stay with a person's session, so a stolen key cannot make
// itself a lasting way in.
const (
	scopeRead    = "read"
	scopeOperate = "operate"
	scopeAdmin   = "admin"
)

// groupsClaim is the OIDC claim oidc_allowed_groups is matched against.
const groupsClaim = "groups"

// rulesOf is the account.Rules c sets, with setup as the token rule and
// MethodUsable methodUsable over the published RP ID.
func rulesOf(c Config, setup func(context.Context, account.Client) bool, rpID func() string) account.Rules {
	cfg := c.get()
	breach := account.BreachOff
	if cfg.breach {
		breach = account.BreachFailOpen
	}
	var prov account.Provisioning
	var admission account.OIDCAdmission
	if cfg.autoProvision {
		prov = account.Provisioning{Enabled: true}
		admission = account.OIDCAdmission{Claim: groupsClaim, AllowedValues: cfg.groups}
	}
	return account.Rules{
		DisablePasswordLogin:         !cfg.passwordLogin,
		SetupTokenRequired:           setup,
		MethodUsable:                 methodUsable(rpID),
		RecentAuth:                   10 * time.Minute,
		Breach:                       breach,
		OIDCAdmission:                admission,
		Provisioning:                 prov,
		ForbiddenWords:               []string{"subflux"},
		Scopes:                       []string{scopeRead, scopeOperate, scopeAdmin},
		KeyPrefix:                    "sfx_",
		MaxSessionsPerUser:           50,
		RevokeKeysOnCredentialChange: true,
	}
}

// timeouts is c's session timeouts.
func (c Config) timeouts() access.SessionTimeouts {
	cfg := c.get()
	return access.SessionTimeouts{Idle: cfg.idle, Absolute: cfg.absolute}
}

// setupTokenRequired is Rules.SetupTokenRequired: s.locality() with no host
// names, so only a Host that is an IP literal or localhost sets up without
// the token. A host name can arrive through a proxy that forwards no client
// address, which makes a remote visitor look like a direct local peer. Every
// client is asked for the token while the server section failed, since its
// proxy list may be incomplete.
func (s *Service) setupTokenRequired(ctx context.Context, c account.Client) bool { //nolint:gocritic // hugeParam: Rules.SetupTokenRequired's signature
	if !s.deps.ServerParsed() {
		return true
	}
	return s.locality().TokenRequired(ctx, c)
}

// locality is the one locality rule setup and the password gate read:
// account.Locality over Deps.Forwarder.
func (s *Service) locality() account.Locality {
	return account.Locality{Forwarder: s.deps.Forwarder}
}

// methodUsable answers from table 2B's record read through tx, so a
// removal's last-method guard judges on the committed record inside its own
// Update. A read error or a foreign tx counts the method unusable; no record
// leaves v7's own arms to decide. No passkey counts while the record's RP ID
// differs from rpID(), the published one, since v7 counts each passkey under
// the published RP ID; the OIDC arm needs no such check, since a user holds
// one link and v7's arm compares it with the published issuer.
func methodUsable(rpID func() string) func(context.Context, account.Tx, *access.User, access.Method) bool {
	return func(ctx context.Context, tx account.Tx, u *access.User, m access.Method) bool {
		st, ok, err := statedb.MethodStateOf(ctx, tx)
		if err != nil || !ok {
			return err == nil
		}
		return usableUnder(&st, u, m, rpID)
	}
}

// usableUnder reports whether st leaves u's method m usable, a passkey only
// while st's RP ID is rpID().
func usableUnder(st *statedb.AuthMethodState, u *access.User, m access.Method, rpID func() string) bool {
	switch m {
	case access.MethodPassword:
		return st.PasswordLogin
	case access.MethodOIDC:
		return st.OIDCIssuer != "" && u.OIDC.Issuer == st.OIDCIssuer
	case access.MethodPasskey:
		return st.RPID != "" && st.RPID == rpID()
	default:
		return false
	}
}
