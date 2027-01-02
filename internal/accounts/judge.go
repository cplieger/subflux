package accounts

import (
	"context"
	"errors"
	"slices"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accessdb"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
)

// Findings is where a judge refuses a value.
type Findings interface {
	Refuse(path string, code errcode.Code, restsOn ...string)
}

// JudgeReach holds next against the accounts inside tx, the save of it or a
// check before one. It refuses at f what no save may do, and answers how many
// people would have no way to sign in any more: passkeys belong to the name of
// the address they were made under.
func (s *Service) JudgeReach(ctx context.Context, tx *sqlitestore.Tx, f Findings, next Reach) (stranded int, err error) {
	v, err := s.deps.Settings.Read(ctx, tx)
	if err != nil {
		return 0, err
	}
	v.Reach = next
	if v.SSO.Enabled && next.Address == "" {
		f.Refuse(fieldAddress, errcode.FieldRequired, fieldAddress)
		return 0, nil
	}
	r := s.rules(&v, nil)
	return s.judge(ctx, tx, f, &r, fieldAddress)
}

// JudgeSingleSignOn is JudgeReach for the login service.
func (s *Service) JudgeSingleSignOn(ctx context.Context, tx *sqlitestore.Tx, f Findings, next SingleSignOn) (stranded int, err error) {
	v, err := s.deps.Settings.Read(ctx, tx)
	if err != nil {
		return 0, err
	}
	ends := v.SSO.Enabled && !next.Enabled
	v.SSO = next
	if next.Enabled && v.Reach.Address == "" {
		f.Refuse(fieldEnabled, CodeAddressMissing, fieldEnabled)
		return 0, nil
	}
	r := s.rules(&v, nil)
	if ends {
		r.OIDC = account.OIDCMethod{}
	}
	return s.judge(ctx, tx, f, &r, fieldEnabled)
}

// CodeAddressMissing refuses single sign-on while subflux has no address for the
// login service to send people back to.
const CodeAddressMissing errcode.Code = "address_missing"

// CodeSingleSignOnInUse refuses to switch single sign-on off while the people linked
// to it sign in by it alone.
const CodeSingleSignOnInUse errcode.Code = "single_sign_on_in_use"

func (s *Service) judge(ctx context.Context, tx *sqlitestore.Tx, f Findings, next *account.Rules, path string) (stranded int, err error) {
	accts := accessdb.In(tx)
	err = s.account.CheckRules(ctx, accts, *next)
	if refused, ok := errors.AsType[*account.RulesError](err); ok {
		if refused.Field == "OIDC" {
			f.Refuse(path, CodeSingleSignOnInUse, path)
			return 0, nil
		}
		return 0, errtext.Errorf("the rules of the sign-in are refused at %s: %w", errtext.Own(refused.Field), accessError(err))
	}
	if err != nil {
		return 0, err
	}
	takes, err := s.account.RulesImpact(ctx, accts, *next)
	return takes.LockedOut, err
}

// SetAddress saves the address people open subflux by from the server, empty for none,
// and answers what that takes from them. The old one stays as a further name.
func (s *Service) SetAddress(ctx context.Context, address string) (account.RulesImpact, error) {
	var takes account.RulesImpact
	err := s.deps.DB.Save(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := s.deps.Settings.Reach.Repair(ctx, tx, "subflux admin set-address", func(r *Reach) error {
			if old := hostOf(r.Address); old != "" && r.Address != address && !slices.Contains(r.Names, old) {
				r.Names = append(r.Names, old)
			}
			r.Address = address
			return nil
		}, fieldAddress)
		if err != nil {
			return err
		}
		v, err := s.deps.Settings.Read(ctx, tx)
		if err != nil {
			return err
		}
		if v.SSO.Enabled && address == "" {
			return errcode.FieldErrors{{Path: fieldAddress, Code: errcode.FieldRequired}}
		}
		takes, err = s.account.RulesImpact(ctx, accessdb.In(tx), s.rules(&v, nil))
		return err
	})
	if err != nil {
		return account.RulesImpact{}, errtext.Errorf("could not save the address: %w", err)
	}
	return takes, nil
}

// RequireOwner asks again, inside a save, whether p is an owner who has just signed
// in: that can have ended while the save waited for its turn.
func (s *Service) RequireOwner(ctx context.Context, tx *sqlitestore.Tx, p access.Principal) error {
	return s.account.RequireOwnerIn(ctx, accessdb.In(tx), p)
}
