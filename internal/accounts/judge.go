package accounts

import (
	"context"
	"errors"
	"fmt"
	"net/netip"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accessdb"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
)

// CodeOwnerLockedOut refuses a setting that would leave an owner without the way
// in that works when everything else fails.
const CodeOwnerLockedOut errcode.Code = "owner_locked_out"

const (
	// CodeProxyNetwork refuses a network as a trusted proxy.
	CodeProxyNetwork errcode.Code = "proxy_is_network"
	// CodeProxyGateway refuses an address every client can come from, such as the
	// gateway of Docker's network.
	CodeProxyGateway errcode.Code = "proxy_is_gateway"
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
	for i, e := range next.TrustedProxies {
		if ip, perr := netip.ParseAddr(e); perr == nil && s.deps.Forwarder(ip.Unmap()) {
			f.Refuse(fmt.Sprintf("%s[%d]", fieldProxies, i), CodeProxyGateway, fieldProxies)
		}
	}
	if v.SSO.Enabled && next.Address == "" {
		f.Refuse(fieldAddress, errcode.FieldRequired, fieldAddress)
		return 0, nil
	}
	return s.judge(ctx, tx, f, &v, fieldAddress)
}

// JudgeSingleSignOn is JudgeReach for the login service.
func (s *Service) JudgeSingleSignOn(ctx context.Context, tx *sqlitestore.Tx, f Findings, next SingleSignOn) (stranded int, err error) {
	v, err := s.deps.Settings.Read(ctx, tx)
	if err != nil {
		return 0, err
	}
	v.SSO = next
	if next.Enabled && v.Reach.Address == "" {
		f.Refuse(fieldEnabled, CodeAddressMissing, fieldEnabled)
		return 0, nil
	}
	return s.judge(ctx, tx, f, &v, fieldEnabled)
}

// CodeAddressMissing refuses single sign-on while subflux has no address for the
// login service to send people back to.
const CodeAddressMissing errcode.Code = "address_missing"

// ways is by what people can sign in under a set of values.
type ways struct{ relyingID, issuer string }

func waysOf(v *Values) ways {
	w := ways{relyingID: relyingID(v.Reach.Address)}
	if v.SSO.Enabled && v.Reach.Address != "" {
		w.issuer = v.SSO.Issuer
	}
	return w
}

func (w ways) usable(u *access.User, m access.Method, now ways) bool {
	switch m {
	case access.MethodPasskey:
		return w.relyingID != "" && w.relyingID == now.relyingID
	case access.MethodOIDC:
		return w.issuer != "" && u.OIDC.Issuer == w.issuer
	}
	return true
}

func (s *Service) judge(ctx context.Context, tx *sqlitestore.Tx, f Findings, next *Values, path string) (stranded int, err error) {
	was, then := waysOf(s.values.Load()), waysOf(next)
	if was == then {
		return 0, nil
	}
	accts := accessdb.In(tx)
	r := s.rules(next)
	r.MethodUsable = func(_ context.Context, _ account.Tx, u *access.User, m access.Method) bool {
		return then.usable(u, m, was)
	}
	err = s.account.CheckRules(ctx, accts, r)
	if refused, ok := errors.AsType[*account.RulesError](err); ok {
		if refused.Field == "MethodUsable" {
			f.Refuse(path, CodeOwnerLockedOut, path)
			return 0, nil
		}
		return 0, errtext.Errorf("the rules of the sign-in are refused at %s: %w", errtext.Own(refused.Field), accessError(err))
	}
	if err != nil {
		return 0, err
	}
	return s.stranded(ctx, accts, was, then)
}

// stranded counts the people who can sign in as things were and not as they will
// be.
func (s *Service) stranded(ctx context.Context, tx account.Tx, was, then ways) (n int, err error) {
	users, err := tx.ListUsers(ctx)
	if err != nil {
		return 0, err
	}
	for i := range users {
		if !users[i].Enabled {
			continue
		}
		before, err := s.signsIn(ctx, tx, users[i].ID, was)
		if err != nil {
			return 0, err
		}
		if !before {
			continue
		}
		after, err := s.signsIn(ctx, tx, users[i].ID, then)
		if err != nil {
			return 0, err
		}
		if !after {
			n++
		}
	}
	return n, nil
}

func (s *Service) signsIn(ctx context.Context, tx account.Tx, id int64, w ways) (bool, error) {
	r := s.rules(s.values.Load())
	r.MethodUsable = nil
	m, err := s.account.UsableMethods(ctx, tx, id, account.MethodState{RPID: w.relyingID, OIDCIssuer: w.issuer, Rules: r})
	return m.HasPassword || m.PasskeyCount > 0 || m.OIDCEnabled, err
}
