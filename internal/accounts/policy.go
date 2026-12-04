package accounts

import (
	"context"
	"slices"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
)

// reasonFirstAccountAdmin is the policy's refusal of a regular account
// created while no owner exists: the store would hold users and no admin,
// which account.New refuses at the next start.
const reasonFirstAccountAdmin = "first_account_admin"

// policy is account.RolePolicy with KeysAdminOnly, which also refuses an
// actor's creation of a regular account while the user set, read inside the
// creating Update, holds no owner.
type policy struct{ account.RolePolicy }

// Authorize applies the rule above, then RolePolicy's.
func (p policy) Authorize(ctx context.Context, d account.Decision) error { //nolint:gocritic // hugeParam: account.Policy's signature
	if d.Op == account.OpCreateUser && d.Via == account.ViaActor && d.Role != access.RoleAdmin &&
		!slices.ContainsFunc(d.Users, func(u access.User) bool { return u.Owner && u.Enabled && u.Role == access.RoleAdmin }) {
		return &account.PolicyError{Op: d.Op, Reason: reasonFirstAccountAdmin}
	}
	return p.RolePolicy.Authorize(ctx, d)
}
