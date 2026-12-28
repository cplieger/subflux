package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/errcode"
	"github.com/cplieger/subflux/internal/accountdb"
	"github.com/cplieger/subflux/internal/formschema"
)

// MethodRecord is the auth_method_state c publishes: password_login, the
// issuer while oidc_enabled, the RP ID passkey_origins names, and SignIn's
// keys as set whatever oidc_enabled says, the client secret as its SHA-256
// only.
func MethodRecord(cfg Config) accountdb.AuthMethodState {
	c := cfg.get()
	st := accountdb.AuthMethodState{
		PasswordLogin: c.passwordLogin,
		RPID:          c.rpID,
		SignIn: accountdb.SignInKeys{
			OIDCClientID:      c.clientID,
			OIDCRedirectURL:   c.redirect,
			OIDCAllowedGroups: setDigest(c.groups),
			PasskeyOrigins:    setDigest(c.origins),
			OIDCAutoProvision: c.autoProvision,
			DisableAuth:       c.disableAuth,
		},
	}
	if c.oidcEnabled {
		st.OIDCIssuer = c.issuer
	}
	if c.secret != "" {
		st.SignIn.OIDCClientSecret = sha256.Sum256([]byte(c.secret))
	}
	return st
}

// setDigest is accountdb.SetDigest's rule over values: the distinct ones,
// sorted, each preceded by its length as a big-endian uint32, so a reorder
// or a duplicate changes nothing.
func setDigest(values []string) accountdb.SetDigest {
	set := slices.Compact(slices.Sorted(slices.Values(values)))
	h := sha256.New()
	for _, v := range set {
		h.Write(binary.BigEndian.AppendUint32(nil, uint32(len(v)))) //nolint:gosec // a settings value is bounded by the 1 MiB file
		h.Write([]byte(v))
	}
	d := accountdb.SetDigest{Count: len(set)}
	h.Sum(d.SHA256[:0])
	return d
}

// MethodGuard is activate's accountdb.MethodGuard, at boot and on every Save.
// Inside the Update it refuses next with *formschema.RefusedError, one field
// error at the first key whose change takes a method away, when an enabled
// user with a usable method under before has none under next; before is the
// stored record, or MethodRecord of the section in force when none is
// stored. Any other error, a store error included, is returned as it is.
func (s *Service) MethodGuard() accountdb.MethodGuard {
	return func(ctx context.Context, tx account.Tx, before accountdb.AuthMethodState, stored bool, next accountdb.AuthMethodState) error {
		if !stored {
			before = MethodRecord(s.config())
		}
		return s.guardMethods(ctx, tx, &before, &next)
	}
}

// PreCheckMethods is prepare's advisory count of next against the stored
// record, read through the store with no write. A read error answers no
// field error: MethodGuard decides inside the Update.
func (s *Service) PreCheckMethods(ctx context.Context, next Config) []formschema.FieldError {
	before, stored, err := accountdb.MethodStateOf(ctx, s.deps.Store)
	if err != nil {
		return nil
	}
	if !stored {
		before = MethodRecord(s.config())
	}
	rec := MethodRecord(next)
	if refused, ok := errors.AsType[*formschema.RefusedError](s.guardMethods(ctx, s.deps.Store, &before, &rec)); ok {
		return refused.Fields
	}
	return nil
}

// guardMethods is the one count of MethodGuard and PreCheckMethods, read
// through tx. A change that takes no method away reads no user. Turning
// single sign-on on with no mode stored can take one away, at
// oidc_enabled: the first resolution stores SSOForLinked, which keeps a
// linked user's password dormant.
func (s *Service) guardMethods(ctx context.Context, tx account.Tx, before, next *accountdb.AuthMethodState) error {
	key, ok, err := removal(ctx, tx, before, next)
	if err != nil || !ok {
		return err
	}
	users, err := tx.ListUsers(ctx)
	if err != nil {
		return err
	}
	stranded := 0
	for i := range users {
		if !users[i].Enabled {
			continue
		}
		had, err := s.signsIn(ctx, tx, users[i].ID, before)
		if err != nil {
			return err
		}
		if !had {
			continue
		}
		has, err := s.signsIn(ctx, tx, users[i].ID, next)
		if err != nil {
			return err
		}
		if !has {
			stranded++
		}
	}
	if stranded > 0 {
		return &formschema.RefusedError{Fields: []formschema.FieldError{{Path: SectionKey + "." + key, Code: errcode.FieldEnum, Message: strandedMessage(stranded)}}}
	}
	return s.keepsBreakGlass(ctx, key, next)
}

// keepsBreakGlass is account's CheckRules over the rules next publishes: a
// change that takes the break-glass path from an owner, a password that
// signs in, is refused at password_login when it turns password sign-in
// off, else at key. CheckRules reads the users outside tx, through the
// store. Any other error is returned as it is.
func (s *Service) keepsBreakGlass(ctx context.Context, key string, next *accountdb.AuthMethodState) error {
	err := s.account.CheckRules(ctx, s.rulesUnder(next))
	rulesErr, ok := errors.AsType[*account.RulesError](err)
	if !ok {
		return err
	}
	switch rulesErr.Field {
	case "DisablePasswordLogin":
		key = keyPasswordLogin
	case "MethodUsable":
		// The method next stops publishing is key's.
	default:
		return err
	}
	return &formschema.RefusedError{Fields: []formschema.FieldError{{Path: SectionKey + "." + key, Code: errcode.FieldEnum, Message: breakGlassMessage}}}
}

// rulesUnder is the rules in force with next's methods: password sign-in as
// next sets it, and each method usable as next publishes it.
func (s *Service) rulesUnder(next *accountdb.AuthMethodState) account.Rules {
	r := s.rules()
	r.DisablePasswordLogin = !next.PasswordLogin
	rpID := func() string { return next.RPID }
	r.MethodUsable = func(_ context.Context, _ account.Tx, u *access.User, m access.Method) bool {
		return usableUnder(next, u, m, rpID)
	}
	return r
}

// removal is firstRemoval's key, or oidc_enabled for single sign-on turned
// on while tx stores no SSO mode.
func removal(ctx context.Context, tx account.Tx, before, next *accountdb.AuthMethodState) (key string, ok bool, err error) {
	if key, ok = firstRemoval(before, next); ok || before.OIDCIssuer != "" || next.OIDCIssuer == "" {
		return key, ok, nil
	}
	_, set, err := tx.SSOMode(ctx)
	return keyOIDCEnabled, !set && err == nil, err
}

// firstRemoval is the first key, in the order password_login, oidc_enabled,
// oidc_issuer, passkey_origins, whose change from before to next takes a
// method away; false when none does, since a change that only adds a method
// cannot strand a user.
func firstRemoval(before, next *accountdb.AuthMethodState) (string, bool) {
	switch {
	case before.PasswordLogin && !next.PasswordLogin:
		return keyPasswordLogin, true
	case before.OIDCIssuer != "" && next.OIDCIssuer == "":
		return keyOIDCEnabled, true
	case before.OIDCIssuer != "" && next.OIDCIssuer != before.OIDCIssuer:
		return keyOIDCIssuer, true
	case before.RPID != "" && next.RPID != before.RPID:
		return keyPasskeyOrigins, true
	}
	return "", false
}

// signsIn reports whether user id keeps a usable method under st: a
// password, a passkey under its RP ID, or a link of its issuer. The state
// carries what methodUsable answers, so the count runs without it. With
// single sign-on on and no mode stored, id is judged under SSOForLinked,
// since access reads the unset mode as SSOAlongside. A
// dormant user counts by its link or, unlinked under SSOOnly with the
// provider kept, by a temporary password whose one use links single sign-on;
// any other password, while a temporary one can finish by passkey enrolment.
func (s *Service) signsIn(ctx context.Context, tx account.Tx, id int64, st *accountdb.AuthMethodState) (bool, error) {
	r := s.rules()
	r.DisablePasswordLogin, r.MethodUsable = !st.PasswordLogin, nil
	av, err := s.account.UsableMethods(ctx, tx, id, account.MethodState{RPID: st.RPID, OIDCIssuer: st.OIDCIssuer, Rules: r})
	if err != nil {
		return false, err
	}
	u, found, err := tx.UserByID(ctx, id)
	if err != nil || !found {
		return false, err
	}
	mode, set, err := tx.SSOMode(ctx)
	if err != nil {
		return false, err
	}
	if !set && st.OIDCIssuer != "" {
		mode = account.SSOForLinked
	}
	switch {
	case dormant(mode, u):
		av.PasskeyCount = 0
		av.HasPassword = av.HasPassword && mode == account.SSOOnly && u.OIDC.IsZero() && st.OIDCIssuer != ""
	case av.HasPassword:
		av.HasPassword = st.PasswordLogin || st.RPID != ""
	}
	return av.HasPassword || av.PasskeyCount > 0 || av.OIDCEnabled, nil
}

// dormant reports whether mode keeps u's local methods dormant, as access
// decides: never for the owner, always under SSOOnly, and under
// SSOForLinked for a linked user.
func dormant(mode account.SSOMode, u *access.User) bool {
	switch {
	case u.Owner && u.Enabled && u.Role == access.RoleAdmin:
		return false
	case mode == account.SSOOnly:
		return true
	default:
		return mode == account.SSOForLinked && !u.OIDC.IsZero()
	}
}

// breakGlassMessage is the field error of a change that takes the owner's
// break-glass path, the password that signs in when its other methods fail.
const breakGlassMessage = "Turning this off would leave the owner without a password to sign in with if their other sign-in methods stop working. Keep password sign-in on."

func strandedMessage(n int) string {
	if n == 1 {
		return "would leave 1 user with no way to sign in"
	}
	return fmt.Sprintf("would leave %d users with no way to sign in", n)
}
