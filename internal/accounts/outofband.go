package accounts

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"go.yaml.in/yaml/v4"
)

// adminSocket is the out-of-band channel every admin socket action names in
// its events.
const adminSocket = "admin-socket"

// ErrUnknownRole is a CreateUser role other than admin or user.
var ErrUnknownRole = errors.New("accounts: the role must be admin or user")

// ErrNoRecoveryMethod is a temporary password no sign-in could finish under
// the settings in force; its message names the setting that would let one.
var ErrNoRecoveryMethod = errors.New("accounts: no sign-in could finish a temporary password")

// IssuedPassword is a temporary password and what its issue decided, for
// the admin to pass on with it.
type IssuedPassword struct {
	ExpiresAt time.Time
	// Secret is the password, shown once.
	Secret string
	// HTTPSOrigin is the HTTPS address to sign in at, empty when the
	// settings name none.
	HTTPSOrigin string
	// HTTPSOnly is access's TemporaryPasswordHTTPSOnly: the password is
	// to be used over HTTPS, since over plain HTTP its sign-in can be spent
	// without signing in. It reads the global rules and mode, not the
	// target's own redemption rule, so an owner under SSOOnly may still
	// redeem it over plain HTTP (decisions.md D8).
	HTTPSOnly bool
	// Dormant is an account the SSO mode keeps on single sign-on: the
	// password's one use links the user's identity provider sign-in.
	Dormant bool
	// PasswordKept is a Dormant issue that kept a password the user holds.
	PasswordKept bool
}

// TemporaryPassword issues username a temporary password, valid for 24
// hours and for one sign-in, which then asks the user to set a credential;
// for an account the SSO mode keeps on single sign-on, its one use links
// the identity provider sign-in instead. It ends the user's sessions and
// sign-in locks and revokes their API keys in one transaction, and clears
// their password unless the account is on single sign-on. A disabled
// account, then recoverable's refusals, come first, before anything is
// cleared; the policy checks the disabled account again inside the write.
func (s *Service) TemporaryPassword(ctx context.Context, username string) (IssuedPassword, error) {
	u, err := s.lookup(ctx, username)
	if err != nil {
		return IssuedPassword{}, err
	}
	if !u.Enabled {
		return IssuedPassword{}, &account.PolicyError{Op: account.OpSetTemporaryPassword, Reason: reasonTargetDisabled}
	}
	if refused := s.recoverable(ctx, u); refused != nil {
		return IssuedPassword{}, refused
	}
	issued, err := s.account.SetTemporaryPassword(ctx, account.OutOfBand(adminSocket), u.ID, account.TemporaryPasswordOptions{})
	if err != nil {
		return IssuedPassword{}, err
	}
	return IssuedPassword{
		ExpiresAt: issued.ExpiresAt, Secret: issued.Password.Reveal(), HTTPSOrigin: issued.HTTPSOrigin,
		HTTPSOnly: s.account.TemporaryPasswordHTTPSOnly(issued), Dormant: issued.Dormant, PasswordKept: issued.PasswordKept,
	}, nil
}

// recoverable refuses a temporary password u could not spend under the
// settings in force and the stored SSO mode: ErrNoRecoveryMethod, or
// account.ErrSSOLinked for a linked user the mode keeps on single sign-on.
// With single sign-on on and no mode stored, u is judged under SSOForLinked,
// since access reads the unset mode as SSOAlongside (decisions.md D3a). With
// the auth section unparsed and no mode stored, a linked non-owner is
// refused: the repaired file can turn single sign-on on before the issue
// commits. A dormant issue needs discovery to answer now, not a cached
// provider, and auto-provisioning off, since a sign-in it provisions makes
// another account instead of offering the link (decisions.md D9).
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
		return fmt.Errorf("%w: the auth section failed to load and the account links single sign-on; repair config.yaml first", ErrNoRecoveryMethod)
	case dormant(mode, u):
		return s.linkable(ctx, c, u)
	case cfg.passwordLogin, s.passkeys.id(c) != "":
		return nil
	}
	return fmt.Errorf("%w: run `subflux enable-password-login`, or list an https passkey origin in auth.passkey_origins, so the user can set a credential", ErrNoRecoveryMethod)
}

// linkable refuses a dormant issue for u that single sign-on, its only way
// back, could not finish under c: a linked u, OIDC off, auto-provisioning
// on, or an identity provider that does not answer discovery now.
func (s *Service) linkable(ctx context.Context, c Config, u *access.User) error {
	cfg := c.get()
	switch {
	case !u.OIDC.IsZero():
		return account.ErrSSOLinked
	case !cfg.oidcEnabled:
		return fmt.Errorf("%w: the account links single sign-on with it, which needs auth.oidc_enabled", ErrNoRecoveryMethod)
	case cfg.autoProvision:
		return fmt.Errorf("%w: the account links single sign-on with it, and auth.oidc_auto_provision could create a new account instead; turn it off first", ErrNoRecoveryMethod)
	case !s.oidc.refresh(ctx, c) || s.currentOIDC(ctx) == nil:
		return fmt.Errorf("%w: the account links single sign-on with it, and the identity provider is unavailable; the server log names why", ErrNoRecoveryMethod)
	}
	return nil
}

// CreateUser creates username with role admin or user (empty is user) and
// password, under the HTTP plane's username and password rules. A password
// outside access's length bounds, empty included, is refused first, since
// access stores an account with no password unchecked. The policy records
// whether its creating transaction saw an owner: then the creation is
// access's one CreateUser. Else it is the one pending bootstrap admin the
// policy admits, made the owner in a second write, so the flag can lag the
// user (first_owner_pending until the next start marks it; decisions.md D7).
func (s *Service) CreateUser(ctx context.Context, username, password, role string) error {
	r, err := parseRole(role)
	if err != nil {
		return err
	}
	if pwErr := access.ValidatePasswordLength(password); pwErr != nil {
		return pwErr
	}
	var owned atomic.Bool
	ctx = context.WithValue(ctx, ownerSeenKey{}, &owned)
	u, err := s.account.CreateUser(ctx, account.OutOfBand(adminSocket), account.NewUser{Username: username, Password: access.NewSecret(password), Role: r})
	if err != nil || owned.Load() || r != access.RoleAdmin {
		return err
	}
	_, err = s.account.SetOwner(ctx, account.OutOfBand(adminSocket), u.ID, true)
	return err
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
// since access resolves the OIDC provider first, which can set the SSO mode
// (decisions.md D3a).
func (s *Service) SetupToken(ctx context.Context) (string, error) {
	n, err := s.users.UserCount(ctx)
	switch {
	case err != nil:
		return "", fmt.Errorf("%w: %w", access.ErrAuthBackend, err)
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
		return nil, fmt.Errorf("%w: %w", access.ErrAuthBackend, err)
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
