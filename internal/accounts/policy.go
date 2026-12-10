package accounts

import (
	"context"
	"slices"
	"sync/atomic"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
)

// The policy's refusals of a creation while no owner exists, so it admits
// at most one pending bootstrap admin, one SetOwner can mark: a regular
// account; an admin while the auth section failed to load, since SetOwner
// judges the stored settings, not the fallback; an admin while password
// sign-in is off, since an owner's temporary password is replaced only by
// a password, which signs in only while it is on; an admin beside one
// already created, so two first admins never both take the flag.
const (
	reasonFirstAccountAdmin  = "first_account_admin"
	reasonFirstOwnerSettings = "first_owner_needs_auth_settings"
	reasonFirstOwnerPassword = "first_owner_needs_password_login"
	reasonFirstOwnerUnmarked = "first_owner_pending"
)

// reasonTargetDisabled refuses a temporary password to a disabled account,
// which no sign-in redeems it for.
const reasonTargetDisabled = "account_disabled"

// PolicyWords is what the admin does about a refusal for one of the reasons
// above; false for any other reason.
func PolicyWords(reason string) (string, bool) {
	switch reason {
	case reasonFirstAccountAdmin:
		return "the first account must be an admin, which becomes the owner", true
	case reasonFirstOwnerSettings:
		return "the auth section of config.yaml failed to load; repair it, then create the first admin", true
	case reasonFirstOwnerPassword:
		return "the first admin becomes the owner, whose temporary password only a password replaces; run `subflux enable-password-login` first", true
	case reasonFirstOwnerUnmarked:
		return "an admin created earlier is still to become the owner; restart subflux, which marks it, then retry", true
	case reasonTargetDisabled:
		return "the account is disabled, so no sign-in could spend a temporary password", true
	}
	return "", false
}

// policy is account.RolePolicy with KeysAdminOnly, which also applies the
// refusals above, on the user set read inside the operation's Update. auth
// is the auth section in force and whether it parsed, as Deps.Config.
type policy struct {
	auth func() (Config, bool)
	account.RolePolicy
}

// Authorize applies the rules above, then RolePolicy's.
func (p policy) Authorize(ctx context.Context, d account.Decision) error { //nolint:gocritic // hugeParam: account.Policy's signature
	if reason := p.refusal(ctx, &d); reason != "" {
		return &account.PolicyError{Op: d.Op, Reason: reason}
	}
	return p.RolePolicy.Authorize(ctx, d)
}

// ownerSeenKey is the context key under which CreateUser passes the
// *atomic.Bool its creating transaction's decision sets: whether the users
// it read hold an owner.
type ownerSeenKey struct{}

// refusal is the reason above that refuses d, empty when none does.
func (p policy) refusal(ctx context.Context, d *account.Decision) string {
	owned := slices.ContainsFunc(d.Users, isOwner)
	if seen, ok := ctx.Value(ownerSeenKey{}).(*atomic.Bool); ok && d.Op == account.OpCreateUser {
		seen.Store(owned)
	}
	switch {
	case d.Op == account.OpSetTemporaryPassword && d.Target != nil && !d.Target.Enabled:
		return reasonTargetDisabled
	case !owned && d.Op == account.OpCreateUser && d.Via == account.ViaActor:
		return p.createRefusal(d)
	}
	return ""
}

func (p policy) createRefusal(d *account.Decision) string {
	c, parsed := p.auth()
	switch {
	case d.Role != access.RoleAdmin:
		return reasonFirstAccountAdmin
	case !parsed:
		return reasonFirstOwnerSettings
	case !c.get().passwordLogin:
		return reasonFirstOwnerPassword
	case slices.ContainsFunc(d.Users, func(u access.User) bool { return u.Enabled && u.Role == access.RoleAdmin }):
		return reasonFirstOwnerUnmarked
	}
	return ""
}

// isOwner is access's owner rule: the flag on an enabled admin.
func isOwner(u access.User) bool { return u.Owner && u.Enabled && u.Role == access.RoleAdmin } //nolint:gocritic // hugeParam: slices.ContainsFunc's element
