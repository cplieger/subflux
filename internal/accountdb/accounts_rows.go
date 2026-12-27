package accountdb

import (
	"net/netip"
	"slices"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/jsonx/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// The auth namespace's keys and rows. No row embeds an access record or
// encodes one through encoding/json, since access.Hash marshals only its
// redacted rendering: every hash is stored as its Reveal() text and read
// back through access.NewHash. access's string enums are open sets, so rows
// keep their text.

// maxID is the largest ID a create assigns (rule 17), the largest integer a
// JSON number carries exactly to a browser.
const maxID = jsonx.MaxSafeInteger

var errRowID = errtext.New("a stored account id is out of range")

// idKeys keys users, keys and key attributions by their int64 ID, big-endian
// so byte order is ID order. AppendKey takes any int64, so a lookup of an ID
// no row can have encodes and finds nothing; ParseKey refuses one.
var idKeys = keyCodec[int64]{
	version: 1,
	put:     func(dst []byte, id int64) []byte { return appendUint64(dst, uint64(id)) },
	parse:   (*keyReader).id,
}

// sessionKeys keys a session and its activity by user, then session ID.
var sessionKeys = keyCodec[access.SessionRef]{
	version: 1,
	put: func(dst []byte, r access.SessionRef) []byte {
		return appendText(idKeys.put(dst, r.UserID), r.ID)
	},
	parse: func(r *keyReader) access.SessionRef {
		return access.SessionRef{UserID: r.id(), ID: r.text("session id")}
	},
}

// passkeyKeys keys a passkey and its login stamps by user, then passkey ID.
var passkeyKeys = keyCodec[access.PasskeyRef]{
	version: 1,
	put: func(dst []byte, r access.PasskeyRef) []byte {
		return idKeys.put(idKeys.put(dst, r.UserID), r.ID)
	},
	parse: func(r *keyReader) access.PasskeyRef { return access.PasskeyRef{UserID: r.id(), ID: r.id()} },
}

// failureKeys keys a failure record by name, method and trust context.
var failureKeys = keyCodec[account.FailureRef]{
	version: 1,
	put: func(dst []byte, f account.FailureRef) []byte {
		return append(appendText(appendText(dst, f.Name), string(f.Method)), boolByte(f.Trusted))
	},
	parse: func(r *keyReader) account.FailureRef {
		return account.FailureRef{Name: r.text("failure name"), Method: access.Method(r.text("method")), Trusted: r.bool("trusted")}
	},
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

// 0x20 users, less ID, which the key holds.
type userRow struct {
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	Username        string    `json:"username"`
	Email           string    `json:"email"`
	DisplayName     string    `json:"display_name"`
	PasswordHash    string    `json:"password_hash"`
	Role            string    `json:"role"`
	OIDCIssuer      string    `json:"oidc_issuer"`
	OIDCSubject     string    `json:"oidc_subject"`
	WebAuthnHandle  []byte    `json:"webauthn_handle"`
	RecoveryGen     uint64    `json:"recovery_generation"`
	Enabled         bool      `json:"enabled"`
	Owner           bool      `json:"owner"`
	WaitingApproval bool      `json:"waiting_approval"`
}

func (*userRow) check() error { return nil }

// 0x21 sessions, less the user and session IDs, which the key holds, and
// the activity, which 0x22 holds. The caps are nanoseconds.
type sessionRow struct {
	CreatedAt   time.Time `json:"created_at"`
	AuthTime    time.Time `json:"auth_time"`
	StepUpTime  time.Time `json:"step_up_time"`
	TokenHash   string    `json:"token_hash"`
	AuthMethod  string    `json:"auth_method"`
	UserAgent   string    `json:"user_agent"`
	Label       string    `json:"label"`
	IdleCap     int64     `json:"idle_cap"`
	AbsoluteCap int64     `json:"absolute_cap"`
	MultiFactor bool      `json:"multi_factor"`
}

func (*sessionRow) check() error { return nil }

// 0x22 session_activity: the stamps every verified request writes.
type activityRow struct {
	LastActivity time.Time `json:"last_activity"`
	LastIP       string    `json:"last_ip"`
}

func (*activityRow) check() error { return nil }

// 0x23 passkeys, less the user and passkey IDs, which the key holds, and the
// login stamps, which 0x24 holds. The four flag booleans are never stored:
// a read decodes them from 0x24's RawFlags (rule 8), so they cannot diverge.
type passkeyRow struct {
	CreatedAt    time.Time `json:"created_at"`
	Discoverable *bool     `json:"discoverable"`
	RPID         string    `json:"rp_id"`
	Transport    string    `json:"transport"`
	Name         string    `json:"name"`
	Attachment   string    `json:"attachment"`
	CredentialID []byte    `json:"credential_id"`
	PublicKey    []byte    `json:"public_key"`
	AAGUID       []byte    `json:"aaguid"`
}

func (*passkeyRow) check() error { return nil }

// 0x24 passkey_use: access.PasskeyLoginUpdate, the custody fields a login
// writes together.
type passkeyUseRow struct {
	At           time.Time `json:"at"`
	SignCount    uint32    `json:"sign_count"`
	RawFlags     uint8     `json:"raw_flags"`
	CloneWarning bool      `json:"clone_warning"`
}

func (*passkeyUseRow) check() error { return nil }

// 0x25 keys, less ID, which the key holds, and LastUsedAt, which 0x26 holds.
type keyRow struct {
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	PreviousUntil time.Time `json:"previous_until"`
	KeyHash       string    `json:"key_hash"`
	PreviousHash  string    `json:"previous_hash"`
	KeyPrefix     string    `json:"key_prefix"`
	KeySuffix     string    `json:"key_suffix"`
	Label         string    `json:"label"`
	Scopes        []string  `json:"scopes"`
	LineageIDs    []int64   `json:"lineage_ids"`
	UserID        int64     `json:"user_id"`
}

func (r *keyRow) check() error {
	if err := positive("user id", r.UserID); err != nil {
		return err
	}
	return positiveAll("lineage id", r.LineageIDs)
}

// 0x26 key_use.
type keyUseRow struct {
	LastUsedAt time.Time `json:"last_used_at"`
}

func (*keyUseRow) check() error { return nil }

// 0x27 tokens, less the hash, which the key holds.
type tokenRow struct {
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	Purpose     string    `json:"purpose"`
	Role        string    `json:"role"`
	Username    string    `json:"username"`
	IssuedByKey int64     `json:"issued_by_key"`
}

func (r *tokenRow) check() error { return nonNegative("issued by key", r.IssuedByKey) }

// 0x28 failures: account.FailureCount less its FailureRef, which the key
// holds.
type failureRow struct {
	LockedAt   time.Time `json:"locked_at"`
	Count      int       `json:"count"`
	Locked     bool      `json:"locked"`
	Unreported bool      `json:"unreported"`
}

var errRowCount = errtext.New("a stored sign-in failure count is negative")

func (r *failureRow) check() error {
	if r.Count < 0 {
		return errRowCount
	}
	return nil
}

// 0x29 secrets.
type secretsRow struct {
	FailureKey sum32 `json:"failure_key"`
	DeviceKey  sum32 `json:"device_key"`
}

func (*secretsRow) check() error { return nil }

// 0x2A key_attributions, less ID, which the key holds.
type attributionRow struct {
	At         time.Time `json:"at"`
	Action     string    `json:"action"`
	KeyLineage []int64   `json:"key_lineage"`
	UserID     int64     `json:"user_id"`
}

func (r *attributionRow) check() error {
	if err := positive("user id", r.UserID); err != nil {
		return err
	}
	return positiveAll("lineage id", r.KeyLineage)
}

// 0x2E totp: access.TOTP less UserID, which the key holds.
type totpRow struct {
	CreatedAt time.Time `json:"created_at"`
	Sealed    string    `json:"sealed"`
	LastStep  int64     `json:"last_step"`
}

func (r *totpRow) check() error { return nonNegative("last step", r.LastStep) }

// 0x2F recovery_codes: access.RecoveryCode less UserID, which the key holds.
type recoveryCodeRow struct {
	CreatedAt time.Time `json:"created_at"`
	Hash      string    `json:"hash"`
}

func (*recoveryCodeRow) check() error { return nil }

// 0x30 temporary_passwords: access.TemporaryPassword less UserID, which the
// key holds.
type temporaryPasswordRow struct {
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Hash      string    `json:"hash"`
	Dormant   bool      `json:"dormant"`
}

func (*temporaryPasswordRow) check() error { return nil }

// 0x31 sso_mode: the stored account.SSOMode; its row existing is the mode
// having been set.
type ssoModeRow struct {
	Mode uint8 `json:"mode"`
}

func (r *ssoModeRow) check() error {
	return enumIn("sso mode", r.Mode, uint8(account.SSOAlongside), uint8(account.SSOOnly))
}

// 0x32 session_policy: the stored account.SessionPolicy; its row existing
// is the policy having been set. The timeouts are nanoseconds.
type sessionPolicyRow struct {
	Idle                int64 `json:"idle"`
	Absolute            int64 `json:"absolute"`
	RequireSecondFactor bool  `json:"require_second_factor"`
}

func (*sessionPolicyRow) check() error { return nil }

// 0x2B auth_method_state: AuthMethodState.
type methodStateRow struct {
	OIDCIssuer    string       `json:"oidc_issuer"`
	RPID          string       `json:"rp_id"`
	SignIn        signInKeyRow `json:"sign_in"`
	PasswordLogin bool         `json:"password_login"`
}

type signInKeyRow struct {
	OIDCClientID      string       `json:"oidc_client_id"`
	OIDCRedirectURL   string       `json:"oidc_redirect_url"`
	OIDCAllowedGroups setDigestRow `json:"oidc_allowed_groups"`
	PasskeyOrigins    setDigestRow `json:"passkey_origins"`
	OIDCClientSecret  sum32        `json:"oidc_client_secret"`
	OIDCAutoProvision bool         `json:"oidc_auto_provision"`
	DisableAuth       bool         `json:"disable_auth"`
}

type setDigestRow struct {
	Count  int   `json:"count"`
	SHA256 sum32 `json:"sha256"`
}

var errRowSetCount = errtext.New("a stored sign-in list count is negative")

func (r *methodStateRow) check() error {
	if r.SignIn.OIDCAllowedGroups.Count < 0 || r.SignIn.PasskeyOrigins.Count < 0 {
		return errRowSetCount
	}
	return nil
}

// logClassKeys keys log_classes, and prefixes the class index, by a class
// of account.LogClasses; ParseKey refuses any other.
var logClassKeys = keyCodec[account.LogClass]{
	version: 1,
	put:     func(dst []byte, c account.LogClass) []byte { return appendText(dst, string(c)) },
	parse: func(r *keyReader) account.LogClass {
		c := account.LogClass(r.text("log class"))
		if r.err == nil && !slices.Contains(account.LogClasses(), c) {
			r.fail("log class")
		}
		return c
	},
}

// 0x2C security_log: account.LogEntry less Event.Seq, which the key holds.
type logRow struct {
	At             time.Time  `json:"at"`
	IP             netip.Addr `json:"ip"`
	Class          string     `json:"class"`
	ActorLabel     string     `json:"actor_label"`
	ActorUserAgent string     `json:"actor_user_agent"`
	ActorKeySuffix string     `json:"actor_key_suffix"`
	Detail         string     `json:"detail"`
	Event          eventRow   `json:"event"`
}

type eventRow struct {
	At              time.Time     `json:"at"`
	Kind            string        `json:"kind"`
	Method          string        `json:"method"`
	Role            string        `json:"role"`
	SessionIDs      []string      `json:"session_ids"`
	Actor           eventActorRow `json:"actor"`
	UserID          int64         `json:"user_id"`
	KeyID           int64         `json:"key_id"`
	PasskeyID       int64         `json:"passkey_id"`
	SSOMode         int64         `json:"sso_mode"`
	PreviousSSOMode int64         `json:"previous_sso_mode"`
	Trusted         bool          `json:"trusted"`
}

type eventActorRow struct {
	SessionID string `json:"session_id"`
	OutOfBand string `json:"out_of_band"`
	UserID    int64  `json:"user_id"`
	KeyID     int64  `json:"key_id"`
}

var errRowLogClass = errtext.New("a stored account log class is unknown")

func (r *logRow) check() error {
	if !slices.Contains(account.LogClasses(), account.LogClass(r.Class)) {
		return errRowLogClass
	}
	for _, id := range []struct {
		what string
		v    int64
	}{
		{"event user id", r.Event.UserID},
		{"event key id", r.Event.KeyID},
		{"event passkey id", r.Event.PasskeyID},
		{"actor user id", r.Event.Actor.UserID},
		{"actor key id", r.Event.Actor.KeyID},
	} {
		if err := nonNegative(id.what, id.v); err != nil {
			return err
		}
	}
	return nil
}

func logRowOf(e *account.LogEntry) logRow {
	ev := &e.Event
	return logRow{
		At: e.At, IP: e.IP, Class: string(e.Class),
		ActorLabel: e.ActorLabel, ActorUserAgent: e.ActorUserAgent, ActorKeySuffix: e.ActorKeySuffix, Detail: e.Detail,
		Event: eventRow{
			At: ev.At, Kind: string(ev.Kind), Method: string(ev.Method), Role: string(ev.Role), SessionIDs: ev.SessionIDs,
			Actor:  eventActorRow{SessionID: ev.Actor.SessionID, OutOfBand: ev.Actor.OutOfBand, UserID: ev.Actor.UserID, KeyID: ev.Actor.KeyID},
			UserID: ev.UserID, KeyID: ev.KeyID, PasskeyID: ev.PasskeyID,
			SSOMode: int64(ev.SSOMode), PreviousSSOMode: int64(ev.PreviousSSOMode), Trusted: ev.Trusted,
		},
	}
}

// ssoModeByte stores m as its byte; a mode outside account's three fails
// the row's check, since it maps to no byte in range.
func ssoModeByte(m account.SSOMode) uint8 {
	if m < account.SSOAlongside || m > account.SSOOnly {
		return uint8(account.SSOOnly) + 1
	}
	return uint8(m)
}

func logEntryOf(seq uint64, r *logRow) account.LogEntry {
	ev := &r.Event
	return account.LogEntry{
		At: r.At, IP: r.IP, Class: account.LogClass(r.Class),
		ActorLabel: r.ActorLabel, ActorUserAgent: r.ActorUserAgent, ActorKeySuffix: r.ActorKeySuffix, Detail: r.Detail,
		Event: account.Event{
			At: ev.At, Kind: account.EventKind(ev.Kind), Method: access.Method(ev.Method), Role: access.Role(ev.Role), SessionIDs: ev.SessionIDs,
			Actor:  account.EventActor{SessionID: ev.Actor.SessionID, OutOfBand: ev.Actor.OutOfBand, UserID: ev.Actor.UserID, KeyID: ev.Actor.KeyID},
			UserID: ev.UserID, KeyID: ev.KeyID, PasskeyID: ev.PasskeyID,
			SSOMode: account.SSOMode(ev.SSOMode), PreviousSSOMode: account.SSOMode(ev.PreviousSSOMode), Seq: seq, Trusted: ev.Trusted,
		},
	}
}

// 0x2D log_classes: a class's Keep evictions. A primary row, not a
// bolttable counter, because Verify recomputes counters from rows and would
// zero it.
type logClassRow struct {
	Evicted uint64 `json:"evicted"`
}

func (*logClassRow) check() error { return nil }

func positive(what string, id int64) error {
	if id < 1 {
		return errtext.Errorf("%w: %s %d", errRowID, errtext.Own(what), id)
	}
	return nil
}

func positiveAll(what string, ids []int64) error {
	for _, id := range ids {
		if err := positive(what, id); err != nil {
			return err
		}
	}
	return nil
}

func nonNegative(what string, id int64) error {
	if id < 0 {
		return errtext.Errorf("%w: %s %d", errRowID, errtext.Own(what), id)
	}
	return nil
}
