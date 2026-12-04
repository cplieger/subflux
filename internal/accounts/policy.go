package accounts

import (
	"context"
	"slices"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
)

// The policy's refusals of a creation while no owner exists, when the
// store would hold users and no owner at the next start or the first admin
// could not be made the owner: a regular account; an admin while password
// sign-in is off, since SetOwner needs a local method and a new account's
// password counts only while it is on; an admin beside one already created,
// which CreateUser is marking the owner or account.New marks at the next
// start, so two first admins never both take the flag.
const (
	reasonFirstAccountAdmin  = "first_account_admin"
	reasonFirstOwnerPassword = "first_owner_needs_password_login"
	reasonFirstOwnerUnmarked = "first_owner_pending"
)

// policy is account.RolePolicy with KeysAdminOnly, which also applies the
// refusals above to an actor's creation, on the user set read inside the
// creating Update. passwordLogin is auth.password_login in force.
type policy struct {
	passwordLogin func() bool
	account.RolePolicy
}

// Authorize applies the rules above, then RolePolicy's.
func (p policy) Authorize(ctx context.Context, d account.Decision) error { //nolint:gocritic // hugeParam: account.Policy's signature
	if d.Op != account.OpCreateUser || d.Via != account.ViaActor || slices.ContainsFunc(d.Users, isOwner) {
		return p.RolePolicy.Authorize(ctx, d)
	}
	var reason string
	switch {
	case d.Role != access.RoleAdmin:
		reason = reasonFirstAccountAdmin
	case !p.passwordLogin():
		reason = reasonFirstOwnerPassword
	case slices.ContainsFunc(d.Users, func(u access.User) bool { return u.Enabled && u.Role == access.RoleAdmin }):
		reason = reasonFirstOwnerUnmarked
	default:
		return p.RolePolicy.Authorize(ctx, d)
	}
	return &account.PolicyError{Op: d.Op, Reason: reason}
}

// isOwner is access's owner rule: the flag on an enabled admin.
func isOwner(u access.User) bool { return u.Owner && u.Enabled && u.Role == access.RoleAdmin } //nolint:gocritic // hugeParam: slices.ContainsFunc's element
