package accounts

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/subflux/internal/errtext"
	"go.yaml.in/yaml/v4"
)

// adminSocket is the out-of-band channel every admin socket action names in
// its events.
const adminSocket = "admin-socket"

// ErrUnknownRole is a CreateUser role other than admin or user.
var ErrUnknownRole = errtext.New("accounts: the role must be admin or user")

// ErrNoRecoveryMethod is a temporary password no sign-in could finish under
// the settings in force; its message names the setting that would let one.
var ErrNoRecoveryMethod = errtext.New("accounts: no sign-in could finish a temporary password")

// ErrNoSecondFactor is a second-factor reset for a user holding neither an
// authenticator app nor a recovery code.
var ErrNoSecondFactor = errtext.New("accounts: the user has no authenticator app or recovery code")

// ErrNotLinked is a relink for a user that links no single sign-on identity.
var ErrNotLinked = errtext.New("accounts: the user links no single sign-on identity")

// IssuedPassword is a temporary password and what its issue decided, for
// the admin to pass on with it.
type IssuedPassword struct {
	ExpiresAt time.Time
	// Secret is the password, shown once.
	Secret string
	// HTTPSOrigin is the HTTPS address to sign in at, empty when the
	// settings name none.
	HTTPSOrigin string
	// Dormant is an account the SSO mode keeps on single sign-on: the
	// password's one use links the user's identity provider sign-in.
	Dormant bool
	// PasswordKept is a Dormant issue that kept a password the user holds.
	PasswordKept bool
	// Owner is an owner's issue, which only a password replaces.
	Owner bool
}

// TemporaryPassword issues username a temporary password, valid for 24
// hours and for one sign-in, which then asks the user to set a credential;
// for an account the SSO mode keeps on single sign-on, its one use links
// the identity provider sign-in instead. It ends the user's sessions and
// revokes their API keys in one transaction and, unless the account is on
// single sign-on, clears their password, authenticator app, recovery code
// and sign-in locks. A disabled
// account, then recoverable's refusals, come first, before anything is
// cleared; the policy checks the disabled account again inside the write.
func (s *Service) TemporaryPassword(ctx context.Context, username string) (IssuedPassword, error) {
	u, err := s.issuable(ctx, username, false)
	if err != nil {
		return IssuedPassword{}, err
	}
	issued, err := s.account.SetTemporaryPassword(ctx, account.OutOfBand(adminSocket), u.ID, account.TemporaryPasswordOptions{})
	return issuedPassword(issued, isOwner(*u), err)
}

// RelinkOIDC removes username's single sign-on link and issues a temporary
// password in one transaction, so it replaces a link that is the account's
// only way in. It is refused as TemporaryPassword is, judged on the account
// the unlink leaves, and an unlinked user is ErrNotLinked.
func (s *Service) RelinkOIDC(ctx context.Context, username string) (IssuedPassword, error) {
	u, err := s.issuable(ctx, username, true)
	if err != nil {
		return IssuedPassword{}, err
	}
	issued, err := s.account.AdminRelinkOIDC(ctx, account.OutOfBand(adminSocket), u.ID, account.TemporaryPasswordOptions{})
	return issuedPassword(issued, isOwner(*u), err)
}

// ResetSecondFactor deletes username's authenticator app and recovery code
// and ends their sessions; their password, passkeys and API keys stay. A
// user holding neither is ErrNoSecondFactor.
func (s *Service) ResetSecondFactor(ctx context.Context, username string) error {
	u, err := s.lookup(ctx, username)
	if err != nil {
		return err
	}
	err = s.account.ResetSecondFactor(ctx, account.OutOfBand(adminSocket), u.ID)
	if errors.Is(err, account.ErrNotFound) {
		return ErrNoSecondFactor
	}
	return err
}

// issuable is username's account once a temporary password could be issued
// to it: a disabled account, then recoverable's refusals, come first. unlink
// judges the account as a relink leaves it.
func (s *Service) issuable(ctx context.Context, username string, unlink bool) (*access.User, error) {
	u, err := s.lookup(ctx, username)
	switch {
	case err != nil:
		return nil, err
	case !u.Enabled:
		return nil, &account.PolicyError{Op: account.OpSetTemporaryPassword, Reason: reasonTargetDisabled}
	case unlink && u.OIDC.IsZero():
		return nil, ErrNotLinked
	case unlink:
		u.OIDC = access.OIDCIdentity{}
	}
	if refused := s.recoverable(ctx, u); refused != nil {
		return nil, refused
	}
	return u, nil
}

func issuedPassword(issued account.IssuedTemporaryPassword, owner bool, err error) (IssuedPassword, error) {
	if err != nil {
		return IssuedPassword{}, err
	}
	return IssuedPassword{
		ExpiresAt: issued.ExpiresAt, Secret: issued.Password.Reveal(), HTTPSOrigin: issued.HTTPSOrigin,
		Dormant: issued.Dormant, PasswordKept: issued.PasswordKept, Owner: owner,
	}, nil
}

// recoverable refuses a temporary password u could not spend under the
// settings in force and the stored SSO mode: ErrNoRecoveryMethod, or
// account.ErrSSOLinked for a linked user the mode keeps on single sign-on.
// With single sign-on on and no mode stored, u is judged under SSOForLinked,
// since access reads the unset mode as SSOAlongside. With
// the auth section unparsed and no mode stored, a linked non-owner is
// refused: the repaired file can turn single sign-on on before the issue
// commits. A dormant issue is linkable's to judge.
func (s *Service) recoverable(ctx context.Context, u *access.User) error {
	c, parsed := s.deps.Config()
	if !parsed {
		c = Config{}
	}
	cfg := c.get()
	mode, set, err := s.account.SSO(ctx)
	if err != nil {
		return err
	}
	if !set && cfg.oidcEnabled {
		mode = account.SSOForLinked
	}
	switch {
	case !set && !parsed && dormant(account.SSOForLinked, u):
		return errtext.Errorf("%w: the auth section failed to load and the account links single sign-on; repair config.yaml first", ErrNoRecoveryMethod)
	case dormant(mode, u):
		return s.linkable(ctx, c, u)
	case cfg.passwordLogin, s.passkeys.id(c) != "":
		return nil
	}
	return errtext.Errorf("%w: run `subflux enable-password-login`, or list an https passkey origin in auth.passkey_origins, so the user can set a credential", ErrNoRecoveryMethod)
}

// linkable refuses a dormant issue for u that single sign-on, its only way
// back, could not finish under c: a linked u, OIDC off, or an identity
// provider that does not answer discovery now, a cached provider not
// counting. Auto-provisioning does not refuse it: the user recovers through
// the recovery start, whose callback never creates an account.
func (s *Service) linkable(ctx context.Context, c Config, u *access.User) error {
	cfg := c.get()
	switch {
	case !u.OIDC.IsZero():
		return account.ErrSSOLinked
	case !cfg.oidcEnabled:
		return errtext.Errorf("%w: the account links single sign-on with it, which needs auth.oidc_enabled", ErrNoRecoveryMethod)
	case !s.oidc.refresh(ctx, c) || s.currentOIDC(ctx) == nil:
		return errtext.Errorf("%w: the account links single sign-on with it, and the identity provider is unavailable; the server log names why", ErrNoRecoveryMethod)
	}
	return nil
}

// CreateUser creates username with role admin or user (empty is user),
// under the HTTP plane's username rule, and issues it a temporary password,
// since access creates an account with no sign-in method. recoverable's
// refusals come first, before anything is written. With no owner seen by
// its creating transaction, the admin is the one pending bootstrap admin
// the policy admits, made the owner once its temporary password gives it
// the break-glass path, so the flag can lag the user (first_owner_pending
// until the next start marks it).
func (s *Service) CreateUser(ctx context.Context, username, role string) (IssuedPassword, error) {
	r, err := parseRole(role)
	if err != nil {
		return IssuedPassword{}, err
	}
	if refused := s.recoverable(ctx, &access.User{Role: r, Enabled: true}); refused != nil {
		return IssuedPassword{}, refused
	}
	var owned atomic.Bool
	ctx = context.WithValue(ctx, ownerSeenKey{}, &owned)
	u, err := s.account.CreateUser(ctx, account.OutOfBand(adminSocket), account.NewUser{Username: username, Role: r})
	if err != nil {
		return IssuedPassword{}, err
	}
	issued, err := s.account.SetTemporaryPassword(ctx, account.OutOfBand(adminSocket), u.ID, account.TemporaryPasswordOptions{})
	if err != nil || owned.Load() || r != access.RoleAdmin {
		return issuedPassword(issued, false, err)
	}
	_, err = s.account.SetOwner(ctx, account.OutOfBand(adminSocket), u.ID, true)
	return issuedPassword(issued, true, err)
}

// CreateKey mints a key for username and answers its plaintext, shown once.
// No scope is the owner's full access.
func (s *Service) CreateKey(ctx context.Context, username, label string, scopes []string) (string, error) {
	u, err := s.lookup(ctx, username)
	if err != nil {
		return "", err
	}
	k, err := s.account.CreateAPIKey(ctx, account.OutOfBand(adminSocket), u.ID, account.NewKey{Label: label, Scopes: scopes})
	if err != nil {
		return "", err
	}
	return k.Plaintext.Reveal(), nil
}

// SetupToken mints a setup token, voiding earlier ones; account's
// ErrSetupComplete once a user exists, answered before access is called,
// since access resolves the OIDC provider first, which can set the SSO
// mode.
func (s *Service) SetupToken(ctx context.Context) (string, error) {
	n, err := s.users.UserCount(ctx)
	switch {
	case err != nil:
		return "", errtext.Errorf("%w: %w", errAuthBackend, err)
	case n > 0:
		return "", account.ErrSetupComplete
	}
	tok, err := s.account.IssueSetupToken(ctx, account.OutOfBand(adminSocket), setupTokenTTL)
	if err != nil {
		return "", err
	}
	return tok.Reveal(), nil
}

// lookup reads the user username names after access.NormalizeUsername, the
// bytes the store compares; a missing user is account.ErrNotFound and a
// store failure matches access.ErrAuthBackend, as account's own reads do.
func (s *Service) lookup(ctx context.Context, username string) (*access.User, error) {
	canonical, err := access.NormalizeUsername(username)
	if err != nil {
		return nil, err
	}
	u, ok, err := s.users.UserByUsername(ctx, canonical)
	switch {
	case err != nil:
		return nil, errtext.Errorf("%w: %w", errAuthBackend, err)
	case !ok:
		return nil, account.ErrNotFound
	}
	return u, nil
}

func parseRole(role string) (access.Role, error) {
	switch access.Role(role) {
	case "", access.RoleUser:
		return access.RoleUser, nil
	case access.RoleAdmin:
		return access.RoleAdmin, nil
	}
	return "", ErrUnknownRole
}

// WithPasswordLogin sets auth.password_login true in doc, a whole document
// as settings.Snapshot.Document answers it, adding the section or the key
// when absent, and answers doc. An auth value that is not a mapping is left
// for the Save to refuse at its path.
func WithPasswordLogin(doc *yaml.Node) *yaml.Node {
	on := func() *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: "true"} }
	key := func(k string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: k} }
	section := mappingValue(doc, SectionKey)
	switch {
	case section == nil:
		doc.Content = append(doc.Content, key(SectionKey), &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{key(keyPasswordLogin), on()}})
	case section.Kind != yaml.MappingNode:
	default:
		for i := 0; i+1 < len(section.Content); i += 2 {
			if section.Content[i].Value == keyPasswordLogin {
				section.Content[i+1] = on()
				return doc
			}
		}
		section.Content = append(section.Content, key(keyPasswordLogin), on())
	}
	return doc
}

// mappingValue is the value under key in the mapping m, nil when absent.
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}
