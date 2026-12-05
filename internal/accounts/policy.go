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
// sign-in is off, since SetOwner needs a local method and a new password
// counts only while it is on; an admin beside one already created, so two
// first admins never both take the flag. A failed SetOwner leaves that
// admin stored with no owner until the next start marks it.
const (
	reasonFirstAccountAdmin  = "first_account_admin"
	reasonFirstOwnerSettings = "first_owner_needs_auth_settings"
	reasonFirstOwnerPassword = "first_owner_needs_password_login"
	reasonFirstOwnerUnmarked = "first_owner_pending"
)

// The policy's refusals of a temporary password: a disabled account, which
// no sign-in redeems it for; the admin CreateUser has not yet made the
// owner, whose own password SetOwner and account.New need kept.
const (
	reasonTargetDisabled = "account_disabled"
	reasonOwnerPending   = reasonFirstOwnerUnmarked
)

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
	if owned {
		if d.Op == account.OpSetTemporaryPassword && d.Target != nil && !d.Target.Enabled {
			return reasonTargetDisabled
		}
		return ""
	}
	switch d.Op {
	case account.OpSetTemporaryPassword:
		return p.issueRefusal(d.Target)
	case account.OpCreateUser:
		if d.Via == account.ViaActor {
			return p.createRefusal(d)
		}
	}
	return ""
}

func (policy) issueRefusal(target *access.User) string {
	switch {
	case target == nil:
		return ""
	case !target.Enabled:
		return reasonTargetDisabled
	case target.Role == access.RoleAdmin:
		return reasonOwnerPending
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
