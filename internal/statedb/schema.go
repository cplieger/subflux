package statedb

import (
	"slices"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
)

// schemaName enters every namespace's format digest.
const schemaName = "subflux"

// tables is the schema Open opens: namespaces core and auth. A test opening
// a file under core alone leaves auth nil.
type tables struct {
	schema *bolttable.Schema
	core   *coreTables
	auth   *authTables
}

// coreTables is namespace core: tables 0x01 to 0x1B with their indexes,
// counter and cascades.
type coreTables struct {
	activation   *bolttable.Table[constKey, activationRow]
	passes       *bolttable.Table[media.SourceID, passRow]
	cursors      *bolttable.Table[media.SourceID, cursorRow]
	roots        *bolttable.Table[rootRef, rootRow]
	sightings    *bolttable.Table[itemRef, sightingRow]
	stamps       *bolttable.Table[itemRef, stampRow]
	overlaps     *bolttable.Table[itemRef, overlapRow]
	items        *bolttable.Table[media.Key, itemRow]
	instances    *bolttable.Table[InstanceID, instanceRow]
	coverage     *bolttable.Table[media.Key, coverageRow]
	locks        *bolttable.Table[lockKey, lockRow]
	files        *bolttable.Table[fileKey, fileRow]
	baselines    *bolttable.Table[fileKey, baselineRow]
	ordinals     *bolttable.Table[OrdinalKey, ordinalRow]
	intents      *bolttable.Table[fileKey, intentRow]
	local        *bolttable.Table[InstanceID, localRow]
	embedded     *bolttable.Table[InstanceID, embeddedRow]
	downloads    *bolttable.Table[uint64, downloadRow]
	work         *bolttable.Table[InstanceID, workRow]
	jobs         *bolttable.Table[status.JobID, jobRow]
	credentials  *bolttable.Table[string, credentialRow]
	noResults    *bolttable.Table[noResultKey, noResultRow]
	rootEvidence *bolttable.Table[rootRef, evidenceRow]
	counts       *bolttable.Table[media.RootKey, countsRow]
	scopes       *bolttable.Table[media.SourceID, scopeRow]
	holds        *bolttable.Table[media.Key, holdRow]
	claimants    *bolttable.Table[claimKey, claimantsRow]

	preserved    *bolttable.Index[rootRef, rootRow]
	conflicts    *bolttable.Index[claimKey, claimantsRow]
	unidentified *bolttable.Index[itemRef, sightingRow]
	noVideo      *bolttable.Index[itemRef, sightingRow]
	overlapsBy   *bolttable.Index[itemRef, overlapRow]
	holdsByItem  *bolttable.Index[media.Key, holdRow]
	holdsByInst  *bolttable.Index[media.Key, holdRow]
	byPath       *bolttable.Index[InstanceID, instanceRow]
	orphaned     *bolttable.Index[InstanceID, instanceRow]
	itemHistory  *bolttable.Index[uint64, downloadRow]
	rootHistory  *bolttable.Index[uint64, downloadRow]
	workOrder    *bolttable.Index[InstanceID, workRow]
	jobByKey     *bolttable.Index[status.JobID, jobRow]
	jobsByOwner  *bolttable.Index[status.JobID, jobRow]
	jobsEnded    *bolttable.Index[status.JobID, jobRow]
	ownerEnded   *bolttable.Index[status.JobID, jobRow]
	userEnded    *bolttable.Index[status.JobID, jobRow]
	owned        *bolttable.Counter[status.JobID, jobRow]
}

// The core table prefixes.
const (
	pActivation   byte = 0x01
	pPasses       byte = 0x02
	pCursors      byte = 0x03
	pRoots        byte = 0x04
	pSightings    byte = 0x05
	pStamps       byte = 0x06
	pOverlaps     byte = 0x07
	pItems        byte = 0x08
	pInstances    byte = 0x09
	pCoverage     byte = 0x0A
	pLocks        byte = 0x0B
	pFiles        byte = 0x0C
	pBaselines    byte = 0x0D
	pOrdinals     byte = 0x0E
	pIntents      byte = 0x0F
	pLocal        byte = 0x10
	pEmbedded     byte = 0x11
	pDownloads    byte = 0x12
	pWork         byte = 0x13
	pJobs         byte = 0x14
	pCredentials  byte = 0x15
	pNoResults    byte = 0x16
	pRootEvidence byte = 0x17
	pCounts       byte = 0x18
	pScopes       byte = 0x19
	pHolds        byte = 0x1A
	pClaimants    byte = 0x1B
)

// The value codecs' own versions; a row struct change bumps its constant.
var (
	activationCodec  = rowCodec[activationRow, *activationRow]{version: 1}
	passCodec        = rowCodec[passRow, *passRow]{version: 2}
	cursorCodec      = rowCodec[cursorRow, *cursorRow]{version: 2}
	rootCodec        = rowCodec[rootRow, *rootRow]{version: taggedVersion(5)}
	sightingCodec    = rowCodec[sightingRow, *sightingRow]{version: taggedVersion(4)}
	stampCodec       = rowCodec[stampRow, *stampRow]{version: 1}
	overlapCodec     = rowCodec[overlapRow, *overlapRow]{version: 2}
	itemCodec        = rowCodec[itemRow, *itemRow]{version: 2}
	instanceCodec    = rowCodec[instanceRow, *instanceRow]{version: 2}
	coverageCodec    = rowCodec[coverageRow, *coverageRow]{version: taggedVersion(2)}
	lockCodec        = rowCodec[lockRow, *lockRow]{version: 1}
	fileCodec        = rowCodec[fileRow, *fileRow]{version: timedVersion(1)}
	baselineCodec    = rowCodec[baselineRow, *baselineRow]{version: timedVersion(1)}
	ordinalCodec     = rowCodec[ordinalRow, *ordinalRow]{version: 1}
	intentCodec      = rowCodec[intentRow, *intentRow]{version: timedVersion(1)}
	localCodec       = rowCodec[localRow, *localRow]{version: taggedVersion(1)}
	embeddedCodec    = rowCodec[embeddedRow, *embeddedRow]{version: taggedVersion(1)}
	downloadCodec    = rowCodec[downloadRow, *downloadRow]{version: taggedVersion(1)}
	workCodec        = rowCodec[workRow, *workRow]{version: 1}
	jobCodec         = rowCodec[jobRow, *jobRow]{version: 2}
	credentialCodec  = rowCodec[credentialRow, *credentialRow]{version: 1}
	noResultCodec    = rowCodec[noResultRow, *noResultRow]{version: 1}
	evidenceCodec    = rowCodec[evidenceRow, *evidenceRow]{version: 4}
	countsCodec      = rowCodec[countsRow, *countsRow]{version: taggedVersion(1)}
	scopeCodec       = rowCodec[scopeRow, *scopeRow]{version: 1}
	holdCodec        = rowCodec[holdRow, *holdRow]{version: 1}
	claimantCodec    = rowCodec[claimantsRow, *claimantsRow]{version: 1}
	downloadSeqCodec bolttable.Uint64Key
)

// production is the schema Open opens.
var production = bolttable.Must(defineSchema(bolttable.NewSchema(schemaName)))

// defineSchema declares namespaces core and auth in s.
func defineSchema(s *bolttable.Schema) (*tables, error) {
	c, err := defineCore(s)
	if err != nil {
		return nil, err
	}
	a, err := defineAuth(s)
	if err != nil {
		return nil, err
	}
	return &tables{schema: s, core: c, auth: a}, nil
}

// defineCore declares namespace core in s.
func defineCore(s *bolttable.Schema) (*coreTables, error) {
	ns, err := s.Namespace("core")
	if err != nil {
		return nil, err
	}
	return defineCoreIn(ns)
}

// defineAuth declares namespace auth in s.
func defineAuth(s *bolttable.Schema) (*authTables, error) {
	ns, err := s.Namespace("auth")
	if err != nil {
		return nil, err
	}
	return defineAuthIn(ns)
}

// defineCoreIn declares core's tables in ns, so a test can declare one more
// table there and bump core's digest.
func defineCoreIn(ns *bolttable.Namespace) (*coreTables, error) {
	d := declarer{}
	silent := bolttable.TableOptions{Silent: true}
	live := bolttable.TableOptions{}
	c := &coreTables{
		activation:   define(&d, ns, pActivation, "activation", constKeys, activationCodec, silent),
		passes:       define(&d, ns, pPasses, "passes", sourceKeys, passCodec, silent),
		cursors:      define(&d, ns, pCursors, "cursors", sourceKeys, cursorCodec, silent),
		roots:        define(&d, ns, pRoots, "roots", rootRefKeys, rootCodec, live),
		sightings:    define(&d, ns, pSightings, "sightings", itemRefKeys, sightingCodec, live),
		stamps:       define(&d, ns, pStamps, "stamps", itemRefKeys, stampCodec, silent),
		overlaps:     define(&d, ns, pOverlaps, "overlaps", itemRefKeys, overlapCodec, silent),
		items:        define(&d, ns, pItems, "items", mediaKeys, itemCodec, live),
		instances:    define(&d, ns, pInstances, "instances", instKeys, instanceCodec, live),
		coverage:     define(&d, ns, pCoverage, "coverage", mediaKeys, coverageCodec, live),
		locks:        define(&d, ns, pLocks, "locks", lockKeys, lockCodec, live),
		files:        define(&d, ns, pFiles, "files", fileKeys, fileCodec, live),
		baselines:    define(&d, ns, pBaselines, "baselines", fileKeys, baselineCodec, silent),
		ordinals:     define(&d, ns, pOrdinals, "ordinals", ordinalKeys, ordinalCodec, silent),
		intents:      define(&d, ns, pIntents, "intents", fileKeys, intentCodec, silent),
		local:        define(&d, ns, pLocal, "local", instKeys, localCodec, live),
		embedded:     define(&d, ns, pEmbedded, "embedded", instKeys, embeddedCodec, live),
		downloads:    define(&d, ns, pDownloads, "downloads", downloadSeqCodec, downloadCodec, live),
		work:         define(&d, ns, pWork, "work", instKeys, workCodec, silent),
		jobs:         define(&d, ns, pJobs, "jobs", jobKeys, jobCodec, silent),
		credentials:  define(&d, ns, pCredentials, "credentials", textKeys, credentialCodec, silent),
		noResults:    define(&d, ns, pNoResults, "no_results", noResultKeys, noResultCodec, silent),
		rootEvidence: define(&d, ns, pRootEvidence, "root_evidence", rootRefKeys, evidenceCodec, silent),
		counts:       define(&d, ns, pCounts, "counts", rootKeys, countsCodec, silent),
		scopes:       define(&d, ns, pScopes, "scopes", sourceKeys, scopeCodec, silent),
		holds:        define(&d, ns, pHolds, "holds", mediaKeys, holdCodec, silent),
		claimants:    define(&d, ns, pClaimants, "claimants", claimKeys, claimantCodec, silent),
	}
	plain := bolttable.IndexOptions{Version: 1}
	unique := bolttable.IndexOptions{Version: 1, Unique: true}
	c.preserved = index(&d, c.roots, "preserved", plain, preservedEntries)
	c.conflicts = index(&d, c.claimants, "conflicts", plain, conflictEntries)
	c.unidentified = index(&d, c.sightings, "unidentified", plain, unidentifiedEntries)
	c.noVideo = index(&d, c.sightings, "no_video", plain, noVideoEntries)
	c.overlapsBy = index(&d, c.overlaps, "owner_key", plain, overlapEntries)
	c.holdsByItem = index(&d, c.holds, "hold_item", plain, holdItemEntries)
	c.holdsByInst = index(&d, c.holds, "hold_inst", plain, holdInstEntries)
	c.byPath = index(&d, c.instances, "path", unique, pathEntries)
	c.orphaned = index(&d, c.instances, "orphaned", plain, orphanedEntries)
	c.itemHistory = index(&d, c.downloads, "item", plain, itemHistoryEntries)
	c.rootHistory = index(&d, c.downloads, "root", plain, rootHistoryEntries)
	c.workOrder = index(&d, c.work, "order", plain, workOrderEntries)
	c.jobByKey = index(&d, c.jobs, "key", unique, jobKeyEntries)
	c.jobsByOwner = index(&d, c.jobs, "owner", plain, jobOwnerEntries)
	c.jobsEnded = index(&d, c.jobs, "ended", plain, jobEndedEntries)
	c.ownerEnded = index(&d, c.jobs, "owner_ended", plain, ownerEndedEntries)
	c.userEnded = index(&d, c.jobs, "user_ended", plain, userEndedEntries)
	if d.err == nil {
		c.owned, d.err = bolttable.DefineCounter(c.jobs, "owned", 1, ownedWeight)
	}
	instPrefix := func(id InstanceID) []byte { return appendUint64(nil, uint64(id)) }
	cascade(&d, c.instances, c.files, instPrefix)
	cascade(&d, c.instances, c.baselines, instPrefix)
	cascade(&d, c.instances, c.ordinals, instPrefix)
	cascade(&d, c.instances, c.local, instPrefix)
	cascade(&d, c.instances, c.embedded, instPrefix)
	cascade(&d, c.instances, c.work, instPrefix)
	cascade(&d, c.items, c.noResults, media.Key.Bytes)
	cascade(&d, c.roots, c.rootEvidence, func(rr rootRef) []byte { return rootRefKeys.AppendKey(nil, rr) })
	if d.err != nil {
		return nil, d.err
	}
	return c, nil
}

// declarer keeps the first declaration error, so defineCore checks once.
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

// preservedEntries keys a preserved root by its source and scope, so a
// read finds a source's preserved roots without decoding every root.
func preservedEntries(rr rootRef, v *rootRow) []bolttable.Entry {
	if v.Preserved == 0 {
		return nil
	}
	return one(appendScope(nil, rr.Source, v.Scope))
}

// conflictEntries keys a claimant set of two or more roots by its source and
// scope, so a read counts a source's conflicts without decoding every set.
func conflictEntries(k claimKey, v *claimantsRow) []bolttable.Entry {
	if len(v.Roots) < 2 {
		return nil
	}
	return one(appendScope(nil, k.Source, k.Scope))
}

// unidentifiedEntries keys each entry by its sighting's key, so Unidentified
// pages resume exactly.
func unidentifiedEntries(ref itemRef, v *sightingRow) []bolttable.Entry {
	if v.Key != nil {
		return nil
	}
	return one(itemRefKeys.AppendKey(nil, ref))
}

// noVideoEntries keys a sighting that claims a key with no video by that
// key, so a write finds a key's no-video claims without scanning every
// sighting.
func noVideoEntries(_ itemRef, v *sightingRow) []bolttable.Entry {
	if v.Key == nil || v.VideoPath != "" {
		return nil
	}
	return one(v.Key.k.Bytes())
}

// overlapEntries keys an overlap by its owner and key, so a write finds
// the sightings another source's claim of a key overlaps.
func overlapEntries(_ itemRef, v *overlapRow) []bolttable.Entry {
	return one(overlapPrefix(v.Owner, v.Key.k))
}

func overlapPrefix(owner media.SourceID, k media.Key) []byte {
	return append(appendText(nil, string(owner)), k.Bytes()...)
}

// holdItemEntries keys a hold by its source, root and native item, so an
// observed item finds the keys it held whatever their variant.
func holdItemEntries(_ media.Key, v *holdRow) []bolttable.Entry {
	return one(holdItemPrefix(rootRef{Source: v.Source, Root: v.Root.ref()}, v.Item))
}

// holdInstEntries keys a hold that keeps an instance by its id, so a
// write finds the holds naming an instance without scanning every hold.
func holdInstEntries(_ media.Key, v *holdRow) []bolttable.Entry {
	if v.Inst == 0 {
		return nil
	}
	return one(appendUint64(nil, v.Inst))
}

func holdItemPrefix(rr rootRef, item mediasource.NativeID) []byte {
	return appendText(appendRootRef(nil, rr), string(item))
}

func pathEntries(_ InstanceID, v *instanceRow) []bolttable.Entry {
	return one(appendText(nil, v.VideoPath))
}

func orphanedEntries(_ InstanceID, v *instanceRow) []bolttable.Entry {
	if v.Owner != "" {
		return nil
	}
	return one(appendTime(nil, v.Orphaned))
}

// The history indexes order a key's or root's downloads newest first, by
// the inverted sequence.
func itemHistoryEntries(seq uint64, v *downloadRow) []bolttable.Entry {
	es := make([]bolttable.Entry, 0, len(v.Items))
	for _, k := range v.Items {
		es = append(es, bolttable.Entry{Key: appendUint64(append([]byte(nil), k.k.Bytes()...), ^seq)})
	}
	return es
}

func rootHistoryEntries(seq uint64, v *downloadRow) []bolttable.Entry {
	roots := make([]media.RootKey, 0, len(v.Items))
	for _, k := range v.Items {
		if r := k.k.Root(); !slices.Contains(roots, r) {
			roots = append(roots, r)
		}
	}
	es := make([]bolttable.Entry, 0, len(roots))
	for _, r := range roots {
		es = append(es, bolttable.Entry{Key: appendUint64(append([]byte(nil), r.Bytes()...), ^seq)})
	}
	return es
}

// workOrderEntries leads with the cause class, Item rows first, then the
// enqueue sequence, and projects what NextWork serves from.
func workOrderEntries(_ InstanceID, v *workRow) []bolttable.Entry {
	key := appendUint64([]byte{uint8(Item) - v.Cause}, v.Seq)
	return []bolttable.Entry{{Key: key, Value: appendWorkProjection(nil, v)}}
}

func jobKeyEntries(_ status.JobID, v *jobRow) []bolttable.Entry {
	if v.Key == nil {
		return nil
	}
	return one(appendText(ownerBytes(v.Owner), v.Key.Key))
}

func jobOwnerEntries(_ status.JobID, v *jobRow) []bolttable.Entry {
	return one(ownerBytes(v.Owner))
}

func jobEndedEntries(_ status.JobID, v *jobRow) []bolttable.Entry {
	if v.State != uint8(status.Done) {
		return nil
	}
	return one(appendTime(nil, v.Ended))
}

func ownerEndedEntries(_ status.JobID, v *jobRow) []bolttable.Entry {
	if v.State != uint8(status.Done) {
		return nil
	}
	return one(appendTime(ownerBytes(v.Owner), v.Ended))
}

func userEndedEntries(_ status.JobID, v *jobRow) []bolttable.Entry {
	if v.State != uint8(status.Done) || !userOwned(v.Owner) {
		return nil
	}
	return one(appendTime(nil, v.Ended))
}

func ownedWeight(_ status.JobID, v *jobRow) int64 {
	if userOwned(v.Owner) {
		return 1
	}
	return 0
}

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
