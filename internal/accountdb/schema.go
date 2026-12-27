package accountdb

import (
	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/bolttable"
)

// schemaName enters every namespace's format digest.
const schemaName = "subflux"

// tables is the schema Open opens.
type tables struct {
	schema *bolttable.Schema
	auth   *authTables
}

// production is the schema Open opens.
var production = bolttable.Must(defineSchema(bolttable.NewSchema(schemaName)))

func defineSchema(s *bolttable.Schema) (*tables, error) {
	a, err := defineAuth(s)
	if err != nil {
		return nil, err
	}
	return &tables{schema: s, auth: a}, nil
}

// defineAuth declares namespace auth in s.
func defineAuth(s *bolttable.Schema) (*authTables, error) {
	ns, err := s.Namespace("auth")
	if err != nil {
		return nil, err
	}
	return defineAuthIn(ns)
}

// declarer keeps the first declaration error, so defineAuthIn checks once.
type declarer struct{ err error }

func define[K, V any](d *declarer, ns *bolttable.Namespace, prefix byte, name string, k bolttable.KeyCodec[K], v bolttable.Codec[V], o bolttable.TableOptions) *bolttable.Table[K, V] {
	if d.err != nil {
		return nil
	}
	t, err := bolttable.Define(ns, prefix, name, k, v, o)
	d.err = err
	return t
}

func index[K, V any](d *declarer, t *bolttable.Table[K, V], name string, o bolttable.IndexOptions, entries func(K, *V) []bolttable.Entry) *bolttable.Index[K, V] {
	if d.err != nil {
		return nil
	}
	ix, err := bolttable.DefineIndex(t, name, o, entries)
	d.err = err
	return ix
}

func cascade[PK, PV, CK, CV any](d *declarer, parent *bolttable.Table[PK, PV], child *bolttable.Table[CK, CV], prefix func(PK) []byte) {
	if d.err == nil {
		d.err = bolttable.CascadePrefix(parent, child, 1, prefix)
	}
}

func one(key []byte) []bolttable.Entry { return []bolttable.Entry{{Key: key}} }

// authTables is namespace auth: tables 0x20 to 0x32, the account store
// v7's account.Store runs on.
type authTables struct {
	users          authTable[int64, userRow]
	sessions       authTable[access.SessionRef, sessionRow]
	activity       authTable[access.SessionRef, activityRow]
	passkeys       authTable[access.PasskeyRef, passkeyRow]
	passkeyUse     authTable[access.PasskeyRef, passkeyUseRow]
	keys           authTable[int64, keyRow]
	keyUse         authTable[int64, keyUseRow]
	tokens         authTable[string, tokenRow]
	failures       authTable[account.FailureRef, failureRow]
	secrets        authTable[constKey, secretsRow]
	attributions   authTable[int64, attributionRow]
	methodState    authTable[constKey, methodStateRow]
	totp           authTable[int64, totpRow]
	recoveryCodes  authTable[int64, recoveryCodeRow]
	temporary      authTable[int64, temporaryPasswordRow]
	ssoMode        authTable[constKey, ssoModeRow]
	sessionPolicy  authTable[constKey, sessionPolicyRow]
	byUsername     authIndex[int64, userRow]
	byOIDC         authIndex[int64, userRow]
	byHandle       authIndex[int64, userRow]
	waiting        authIndex[int64, userRow]
	userCount      authCounter[int64, userRow]
	sessionByHash  authIndex[access.SessionRef, sessionRow]
	sessionByID    authIndex[access.SessionRef, sessionRow]
	byCredential   authIndex[access.PasskeyRef, passkeyRow]
	keyByHash      authIndex[int64, keyRow]
	keysByUser     authIndex[int64, keyRow]
	tokensByPurp   authIndex[string, tokenRow]
	tokensByExpiry authIndex[string, tokenRow]
	tokensByIssuer authIndex[string, tokenRow]
	unreported     authIndex[account.FailureRef, failureRow]
	attrsByUser    authIndex[int64, attributionRow]
	log            authTable[uint64, logRow]
	logClasses     authTable[account.LogClass, logClassRow]
	logByClass     authIndex[uint64, logRow]
	logCounts      map[account.LogClass]authCounter[uint64, logRow]
}

// The auth table prefixes.
const (
	pUsers         byte = 0x20
	pSessions      byte = 0x21
	pActivity      byte = 0x22
	pPasskeys      byte = 0x23
	pPasskeyUse    byte = 0x24
	pKeys          byte = 0x25
	pKeyUse        byte = 0x26
	pTokens        byte = 0x27
	pFailures      byte = 0x28
	pSecrets       byte = 0x29
	pAttributions  byte = 0x2A
	pMethodState   byte = 0x2B
	pLog           byte = 0x2C
	pLogClasses    byte = 0x2D
	pTOTP          byte = 0x2E
	pRecovery      byte = 0x2F
	pTemporary     byte = 0x30
	pSSOMode       byte = 0x31
	pSessionPolicy byte = 0x32
)

// The unique indexes whose conflict answers an account sentinel (rule 4).
const (
	ixUsername   = "username"
	ixOIDC       = "oidc"
	ixCredential = "credential"
)

// The auth value codecs' own versions; auth holds no tag or timing data.
var (
	userCodec          = rowCodec[userRow, *userRow]{version: 3}
	sessionCodec       = rowCodec[sessionRow, *sessionRow]{version: 4}
	activityCodec      = rowCodec[activityRow, *activityRow]{version: 1}
	passkeyCodec       = rowCodec[passkeyRow, *passkeyRow]{version: 2}
	passkeyUseCodec    = rowCodec[passkeyUseRow, *passkeyUseRow]{version: 1}
	apiKeyCodec        = rowCodec[keyRow, *keyRow]{version: 2}
	keyUseCodec        = rowCodec[keyUseRow, *keyUseRow]{version: 1}
	tokenCodec         = rowCodec[tokenRow, *tokenRow]{version: 3}
	failureCodec       = rowCodec[failureRow, *failureRow]{version: 1}
	secretsCodec       = rowCodec[secretsRow, *secretsRow]{version: 1}
	attributionCodec   = rowCodec[attributionRow, *attributionRow]{version: 1}
	methodStateCodec   = rowCodec[methodStateRow, *methodStateRow]{version: 1}
	logCodec           = rowCodec[logRow, *logRow]{version: 4}
	logClassCodec      = rowCodec[logClassRow, *logClassRow]{version: 1}
	totpCodec          = rowCodec[totpRow, *totpRow]{version: 1}
	recoveryCodec      = rowCodec[recoveryCodeRow, *recoveryCodeRow]{version: 1}
	temporaryCodec     = rowCodec[temporaryPasswordRow, *temporaryPasswordRow]{version: 2}
	ssoModeCodec       = rowCodec[ssoModeRow, *ssoModeRow]{version: 1}
	sessionPolicyCodec = rowCodec[sessionPolicyRow, *sessionPolicyRow]{version: 1}
	logSeqKeys         bolttable.Uint64Key
)

// defineAuthIn declares auth's tables in ns, so a test can declare one more
// table there and bump auth's digest.
func defineAuthIn(ns *bolttable.Namespace) (*authTables, error) {
	d := declarer{}
	silent := bolttable.TableOptions{Silent: true}
	live := bolttable.TableOptions{}
	a := &authTables{
		users:         authDefine(&d, ns, pUsers, "users", idKeys, userCodec, live),
		sessions:      authDefine(&d, ns, pSessions, "sessions", sessionKeys, sessionCodec, live),
		activity:      authDefine(&d, ns, pActivity, "session_activity", sessionKeys, activityCodec, silent),
		passkeys:      authDefine(&d, ns, pPasskeys, "passkeys", passkeyKeys, passkeyCodec, live),
		passkeyUse:    authDefine(&d, ns, pPasskeyUse, "passkey_use", passkeyKeys, passkeyUseCodec, silent),
		keys:          authDefine(&d, ns, pKeys, "keys", idKeys, apiKeyCodec, live),
		keyUse:        authDefine(&d, ns, pKeyUse, "key_use", idKeys, keyUseCodec, silent),
		tokens:        authDefine(&d, ns, pTokens, "tokens", textKeys, tokenCodec, silent),
		failures:      authDefine(&d, ns, pFailures, "failures", failureKeys, failureCodec, silent),
		secrets:       authDefine(&d, ns, pSecrets, "secrets", constKeys, secretsCodec, silent),
		attributions:  authDefine(&d, ns, pAttributions, "key_attributions", idKeys, attributionCodec, live),
		methodState:   authDefine(&d, ns, pMethodState, "auth_method_state", constKeys, methodStateCodec, silent),
		log:           authDefine(&d, ns, pLog, "security_log", logSeqKeys, logCodec, silent),
		logClasses:    authDefine(&d, ns, pLogClasses, "log_classes", logClassKeys, logClassCodec, silent),
		totp:          authDefine(&d, ns, pTOTP, "totp", idKeys, totpCodec, live),
		recoveryCodes: authDefine(&d, ns, pRecovery, "recovery_codes", idKeys, recoveryCodec, live),
		temporary:     authDefine(&d, ns, pTemporary, "temporary_passwords", idKeys, temporaryCodec, live),
		ssoMode:       authDefine(&d, ns, pSSOMode, "sso_mode", constKeys, ssoModeCodec, live),
		sessionPolicy: authDefine(&d, ns, pSessionPolicy, "session_policy", constKeys, sessionPolicyCodec, silent),
	}
	plain := bolttable.IndexOptions{Version: 1}
	unique := bolttable.IndexOptions{Version: 1, Unique: true}
	a.byUsername = authIndexOf(&d, a.users, ixUsername, unique, usernameEntries)
	a.byOIDC = authIndexOf(&d, a.users, ixOIDC, unique, oidcEntries)
	a.byHandle = authIndexOf(&d, a.users, "handle", unique, handleEntries)
	a.waiting = authIndexOf(&d, a.users, "waiting", plain, waitingEntries)
	a.sessionByHash = authIndexOf(&d, a.sessions, "session_hash", unique, sessionHashEntries)
	a.sessionByID = authIndexOf(&d, a.sessions, "session_id", unique, sessionIDEntries)
	a.byCredential = authIndexOf(&d, a.passkeys, ixCredential, unique, credentialEntries)
	a.keyByHash = authIndexOf(&d, a.keys, "key_hash", bolttable.IndexOptions{Version: 2, Unique: true}, keyHashEntries)
	a.keysByUser = authIndexOf(&d, a.keys, "key_user", plain, keyUserEntries)
	a.tokensByPurp = authIndexOf(&d, a.tokens, "token_purpose", plain, tokenPurposeEntries)
	a.tokensByExpiry = authIndexOf(&d, a.tokens, "token_expires", plain, tokenExpiryEntries)
	a.tokensByIssuer = authIndexOf(&d, a.tokens, "token_issued_by", plain, tokenIssuerEntries)
	a.unreported = authIndexOf(&d, a.failures, "unreported", plain, unreportedEntries)
	a.attrsByUser = authIndexOf(&d, a.attributions, "attribution_user", plain, attributionUserEntries)
	a.logByClass = authIndexOf(&d, a.log, "class", plain, logClassEntries)
	if d.err == nil {
		a.userCount.c, d.err = bolttable.DefineCounter(a.users.t, "user_count", 1, func(int64, *userRow) int64 { return 1 })
	}
	a.logCounts = make(map[account.LogClass]authCounter[uint64, logRow], len(account.LogClasses()))
	for _, class := range account.LogClasses() {
		if d.err == nil {
			var c authCounter[uint64, logRow]
			c.c, d.err = bolttable.DefineCounter(a.log.t, "log_"+string(class), 1, func(_ uint64, v *logRow) int64 {
				if v.Class == string(class) {
					return 1
				}
				return 0
			})
			a.logCounts[class] = c
		}
	}
	byID := func(id int64) []byte { return idKeys.AppendKey(nil, id) }
	cascade(&d, a.users.t, a.sessions.t, byID)
	cascade(&d, a.users.t, a.passkeys.t, byID)
	cascadeIndex(&d, a.users.t, a.keysByUser.ix, byID)
	cascade(&d, a.users.t, a.totp.t, byID)
	cascade(&d, a.users.t, a.recoveryCodes.t, byID)
	cascade(&d, a.users.t, a.temporary.t, byID)
	cascadeIndex(&d, a.users.t, a.attrsByUser.ix, byID)
	cascade(&d, a.sessions.t, a.activity.t, func(r access.SessionRef) []byte { return sessionKeys.AppendKey(nil, r) })
	cascade(&d, a.passkeys.t, a.passkeyUse.t, func(r access.PasskeyRef) []byte { return passkeyKeys.AppendKey(nil, r) })
	cascade(&d, a.keys.t, a.keyUse.t, byID)
	if d.err != nil {
		return nil, d.err
	}
	return a, nil
}

func authDefine[K, V any](d *declarer, ns *bolttable.Namespace, prefix byte, name string, k bolttable.KeyCodec[K], v bolttable.Codec[V], o bolttable.TableOptions) authTable[K, V] {
	return authTable[K, V]{define(d, ns, prefix, name, k, v, o)}
}

func authIndexOf[K, V any](d *declarer, t authTable[K, V], name string, o bolttable.IndexOptions, entries func(K, *V) []bolttable.Entry) authIndex[K, V] {
	return authIndex[K, V]{index(d, t.t, name, o, entries)}
}

func cascadeIndex[PK, PV, CK, CV any](d *declarer, parent *bolttable.Table[PK, PV], via *bolttable.Index[CK, CV], prefix func(PK) []byte) {
	if d.err == nil {
		d.err = bolttable.CascadeIndex(parent, via, 1, prefix)
	}
}

func usernameEntries(_ int64, v *userRow) []bolttable.Entry { return one(appendText(nil, v.Username)) }

// oidcEntries is sparse: an unlinked user has no entry.
func oidcEntries(_ int64, v *userRow) []bolttable.Entry {
	if v.OIDCIssuer == "" && v.OIDCSubject == "" {
		return nil
	}
	return one(appendText(appendText(nil, v.OIDCIssuer), v.OIDCSubject))
}

// handleEntries is sparse: a user with no WebAuthn handle has no entry.
func handleEntries(_ int64, v *userRow) []bolttable.Entry {
	if len(v.WebAuthnHandle) == 0 {
		return nil
	}
	return one(appendText(nil, string(v.WebAuthnHandle)))
}

// waitingEntries is sparse: only a user waiting for approval has an entry,
// keyed by CreatedAt then ID, so UsersWaiting scans oldest first (rule 25).
func waitingEntries(id int64, v *userRow) []bolttable.Entry {
	if !v.WaitingApproval {
		return nil
	}
	return one(idKeys.AppendKey(appendTime(nil, v.CreatedAt), id))
}

func sessionHashEntries(_ access.SessionRef, v *sessionRow) []bolttable.Entry {
	return one(appendText(nil, v.TokenHash))
}

// sessionIDEntries makes a session ID unique across users (rule 4).
func sessionIDEntries(r access.SessionRef, _ *sessionRow) []bolttable.Entry {
	return one(appendText(nil, r.ID))
}

func credentialEntries(_ access.PasskeyRef, v *passkeyRow) []bolttable.Entry {
	return one(appendText(nil, string(v.CredentialID)))
}

// keyHashEntries indexes the current and the previous secret in one unique
// index, so neither can be another key's hash (rule 23).
func keyHashEntries(_ int64, v *keyRow) []bolttable.Entry {
	if v.PreviousHash == "" {
		return one(appendText(nil, v.KeyHash))
	}
	return []bolttable.Entry{{Key: appendText(nil, v.KeyHash)}, {Key: appendText(nil, v.PreviousHash)}}
}

func keyUserEntries(_ int64, v *keyRow) []bolttable.Entry {
	return one(idKeys.AppendKey(nil, v.UserID))
}

func tokenPurposeEntries(_ string, v *tokenRow) []bolttable.Entry {
	return one(appendText(nil, v.Purpose))
}

func tokenExpiryEntries(_ string, v *tokenRow) []bolttable.Entry {
	return one(appendTime(nil, v.ExpiresAt))
}

// tokenIssuerEntries is sparse: a token no key issued has no entry, so
// DeleteOneTimeTokensIssuedBy([0]) matches nothing.
func tokenIssuerEntries(_ string, v *tokenRow) []bolttable.Entry {
	if v.IssuedByKey == 0 {
		return nil
	}
	return one(idKeys.AppendKey(nil, v.IssuedByKey))
}

func unreportedEntries(f account.FailureRef, v *failureRow) []bolttable.Entry {
	if !v.Unreported {
		return nil
	}
	return one(failureKeys.AppendKey(nil, f))
}

func attributionUserEntries(id int64, v *attributionRow) []bolttable.Entry {
	return one(idKeys.AppendKey(idKeys.AppendKey(nil, v.UserID), id))
}

// logClassEntries keys an entry by class, then Seq, so a class's entries
// scan in Seq order, and projects At, which a Before prune compares without
// reading the row.
func logClassEntries(seq uint64, v *logRow) []bolttable.Entry {
	return []bolttable.Entry{{Key: appendUint64(logClassKeys.AppendKey(nil, account.LogClass(v.Class)), seq), Value: appendTime(nil, v.At)}}
}
