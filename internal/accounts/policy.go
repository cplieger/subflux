package accounts

import (
	"context"
	"slices"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
)

// The policy's refusals of a creation while no owner exists, when the
// store would hold users and no owner at the next start or the first admin
// could not be made the owner: a regular account; an admin while the auth
// section failed to load, since its fallback defaults are not the settings
// SetOwner judges under; an admin while password sign-in is off, since
// SetOwner needs a local method and a new account's password counts only
// while it is on; an admin beside one already created, which CreateUser is
// marking the owner or account.New marks at the next start, so two first
// admins never both take the flag.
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
	if reason := p.refusal(&d); reason != "" {
		return &account.PolicyError{Op: d.Op, Reason: reason}
	}
	return p.RolePolicy.Authorize(ctx, d)
}

// refusal is the reason above that refuses d, empty when none does.
func (p policy) refusal(d *account.Decision) string {
	if slices.ContainsFunc(d.Users, isOwner) {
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
