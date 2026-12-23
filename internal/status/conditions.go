package status

import (
	"bytes"
	"cmp"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpserver/v3"
)

// ConditionCode names one kind of condition; its values are Codes' names.
type ConditionCode string

// The condition codes, each declared once in Codes.
const (
	CodeConfig         ConditionCode = "config"
	CodeStore          ConditionCode = "store"
	CodeJobRecords     ConditionCode = "job_records"
	CodeBackup         ConditionCode = "backup"
	CodeAuthDisabled   ConditionCode = "auth_disabled"
	CodeAdminSocket    ConditionCode = "admin_socket"
	CodeRestartPending ConditionCode = "restart_pending"
	CodePendingWrites  ConditionCode = "pending_writes"
	CodeProvider       ConditionCode = "provider"
	CodeProviderData   ConditionCode = "provider_data"
	CodeSource         ConditionCode = "source"
	CodeSourceOverlap  ConditionCode = "source_overlap"
	CodeMediaServer    ConditionCode = "media_server"
	CodeMediaRoot      ConditionCode = "media_root"

	CodeTrustedProxiesRefused      ConditionCode = "trusted_proxies_refused"
	CodeTrustedProxiesUnverifiable ConditionCode = "trusted_proxies_unverifiable"
	CodeTLSRootExpiring            ConditionCode = "tls_root_expiring"
	CodeTLSReissueFailed           ConditionCode = "tls_reissue_failed"
	CodeTLSLeafFileUnwritten       ConditionCode = "tls_leaf_file_unwritten"
	CodeTLSCandidateRootInvalid    ConditionCode = "tls_candidate_root_invalid"
	CodeHostListRefused            ConditionCode = "host_list_refused"
)

// Subject is what a condition's id names.
type Subject string

// The subjects, each the Subject of its codes in Codes.
const (
	SubjectProvider     Subject = "provider"
	SubjectSource       Subject = "source"
	SubjectMediaServer  Subject = "media_server"
	SubjectMediaRoot    Subject = "media_root"
	SubjectTrustedProxy Subject = "trusted_proxy"
	SubjectHostEntry    Subject = "host_entry"
)

// Fact names and closed text values the reporters set.
const (
	FactFailedCount      = "failed_count"
	FactLastOKAt         = "last_ok_at"
	FactLogFormat        = "log_format"
	FactAuth             = "auth"
	FactWaitingCount     = "waiting_count"
	FactRemovedRootCount = "removed_root_count"
	FactUnreadableCount  = "unreadable_count"
	FactNotAfterAt       = "not_after_at"
	FactRootFingerprint  = "root_fingerprint"
	FactReason           = "reason"
	FactRefreshedAt      = "refreshed_at"
	FactCause            = "cause"
	FactOtherCount       = "other_count"
	FactCatalogue        = "catalogue"
	FactSeries           = "series"
	FactOwner            = "owner"
	FactOwnerCount       = "owner_count"
	FactState            = "state"

	AuthDisabled = "disabled"

	ReasonRefused    = "credential_refused"
	ReasonRefused401 = "credential_refused_401"
	ReasonRefused403 = "credential_refused_403"
	ReasonDNS        = "dns"
	ReasonRefusedTCP = "connection_refused"
	ReasonTLS        = "tls"

	CauseCredentials = "credentials_refused"
	CauseFailed      = "failed"
	CauseUnserved    = "setting_unserved"
	CauseCatalogue   = "catalogue_refused"
	CauseConflict    = "id_conflict"
	CausePreserved   = "root_preserved"

	CatalogueTVDB = "tvdb"
	CatalogueTMDB = "tmdb"

	StateSetupFailed   = "setup_failed"
	StateUnreachable   = "unreachable"
	StateUnusable      = "unusable"
	StateRefreshFailed = "refresh_failed"
)

// Codes is subflux's closed list of condition codes: its own, then every code
// httpserver.ConditionCodes declares.
var Codes = slices.Concat(health.Codes{
	{
		Name: string(CodeConfig), Level: health.LevelWarning,
		Meaning: "config.yaml may not match the live settings after a failed restore. A save that succeeds clears it; a refused save's error says whether to make the file readable and save again, or to check it and restart.",
	},
	{
		Name: string(CodeStore), Level: health.LevelProblem, Urgent: true,
		Facts: []health.FactSpec{
			{Name: FactFailedCount, Kind: health.FactNumber, Reading: true, Meaning: "Writes to the state store that failed since start."},
			{Name: FactLastOKAt, Kind: health.FactInstant, Optional: true, Reading: true, Meaning: "The newest write that succeeded; absent when none has since start."},
		},
		Meaning: "The latest write to the state store failed and none has succeeded since.",
	},
	{
		Name: string(CodeJobRecords), Level: health.LevelWarning,
		Meaning: "Finished jobs are not yet stored; subflux keeps retrying.",
	},
	{
		Name: string(CodeBackup), Level: health.LevelProblem,
		Meaning: "The latest scheduled backup failed.",
	},
	{
		Name: string(CodeAuthDisabled), Level: health.LevelWarning, Urgent: true,
		Meaning: "auth.disable_auth turns authentication off, so every request acts as the admin.",
	},
	{
		Name: string(CodeAdminSocket), Level: health.LevelWarning,
		Meaning: "The admin socket could not be set up, so the local admin commands are unavailable.",
	},
	{
		Name: string(CodeRestartPending), Level: health.LevelWarning,
		Facts: []health.FactSpec{
			{Name: FactLogFormat, Kind: health.FactText, Values: []string{"json", "text"}, Optional: true, Meaning: "The log format the next restart applies."},
			{Name: FactAuth, Kind: health.FactText, Values: []string{AuthDisabled}, Optional: true, Meaning: "Set when the next restart turns authentication off."},
		},
		Meaning: "A saved setting takes effect only at the next restart.",
	},
	{
		Name: string(CodePendingWrites), Level: health.LevelWarning,
		Facts: []health.FactSpec{
			{Name: FactWaitingCount, Kind: health.FactNumber, Reading: true, Meaning: "Subtitle writes that wait for their media folders."},
			{Name: FactRemovedRootCount, Kind: health.FactNumber, Reading: true, Meaning: "Of those, the writes under a removed media root."},
			{Name: FactUnreadableCount, Kind: health.FactNumber, Reading: true, Meaning: "Of those, the writes whose video cannot be looked up."},
		},
		Meaning: "Subtitle writes wait for media folders that cannot be written now.",
	},
	{
		Name: string(CodeProvider), Subject: string(SubjectProvider), Level: health.LevelProblem,
		Facts: []health.FactSpec{
			{
				Name: FactReason, Kind: health.FactText,
				Values:  []string{ReasonRefused, ReasonRefused401, ReasonRefused403, ReasonDNS, ReasonRefusedTCP, ReasonTLS},
				Meaning: "Why the subtitle site is unusable: its credential was refused, with the HTTP status when 401 or 403, or its host failed to resolve, refused the connection or failed the TLS handshake.",
			},
		},
		Meaning: "A subtitle site's credential is disabled, or the site cannot be reached for a cooldown.",
	},
	{
		Name: string(CodeProviderData), Subject: string(SubjectProvider), Level: health.LevelWarning,
		Facts: []health.FactSpec{
			{Name: FactRefreshedAt, Kind: health.FactInstant, Optional: true, Reading: true, Meaning: "The newest refresh that succeeded; absent when none has since start."},
		},
		Meaning: "Data a subtitle site needs, such as AnimeTosho's anime map, could not be refreshed.",
	},
	{
		Name: string(CodeSource), Subject: string(SubjectSource), Level: health.LevelProblem,
		Facts: []health.FactSpec{
			{
				Name: FactCause, Kind: health.FactText,
				Values:  []string{CauseCredentials, CauseFailed, CauseUnserved, CauseCatalogue, CauseConflict, CausePreserved},
				Meaning: "The first of the source's conditions: its credential was refused, it failed, it no longer serves a setting, a catalogue refused its token, two of its items claim one id, or a root waits for an order its catalogue cannot place.",
			},
			{Name: FactOtherCount, Kind: health.FactNumber, Reading: true, Meaning: "The source's further conditions beyond cause."},
			{
				Name: FactCatalogue, Kind: health.FactText, Values: []string{CatalogueTVDB, CatalogueTMDB}, Optional: true,
				Meaning: "The catalogue of the root cause names, when cause is catalogue_refused or root_preserved: the one whose token was refused or that cannot place the order.",
			},
			{
				Name: FactSeries, Kind: health.FactText, Optional: true,
				Meaning: "The title of the series cause names, when it is catalogue_refused or root_preserved, as its source lists it: one line of at most 512 bytes.",
			},
		},
		Meaning: "A media source cannot be reached or needs attention.",
	},
	{
		Name: string(CodeSourceOverlap), Subject: string(SubjectSource), Level: health.LevelWarning,
		Facts: []health.FactSpec{
			{Name: FactOwner, Kind: health.FactText, Meaning: "The id of the first other source that already owns the videos or episodes."},
			{Name: FactOwnerCount, Kind: health.FactNumber, Reading: true, Meaning: "The other sources that already own them."},
		},
		Meaning: "A media source reports videos or episodes another source already owns, so nothing is attached for them.",
	},
	{
		Name: string(CodeMediaServer), Subject: string(SubjectMediaServer), Level: health.LevelProblem,
		Facts: []health.FactSpec{
			{
				Name: FactState, Kind: health.FactText,
				Values:  []string{StateSetupFailed, StateUnreachable, StateUnusable, StateRefreshFailed},
				Meaning: "The media server could not be set up, cannot be reached, cannot be used with subflux's folders, or failed a refresh.",
			},
		},
		Meaning: "A media server cannot be reached or refuses subflux.",
	},
	{
		Name: string(CodeMediaRoot), Subject: string(SubjectMediaRoot), Level: health.LevelProblem,
		Meaning: "A media root cannot be read, so the share is likely unmounted or hung.",
	},
}, httpserver.ConditionCodes())

// Values lists every code, in Codes' order.
func (ConditionCode) Values() []string { return Codes.Names() }

type condKey struct {
	code ConditionCode
	id   string
}

// Report sets the condition code holds for id when active, keeping Since
// while it stays active, and clears it otherwise. id is "" for a code with
// no subject and a configured id for one with a subject; a raise outside
// the subject's Configure set is dropped. An unknown code, or an id that
// does not fit the code, is a programming fault: logged at ERROR, and
// nothing changes.
func (s *Store) Report(code ConditionCode, id string, active bool, facts health.Facts) {
	spec := codeOf(code)
	if spec == nil || (spec.Subject == "") != (id == "") {
		slog.Error("a condition that does not fit its code was dropped", "code", string(code))
		return
	}
	k := condKey{code, id}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, exists := s.conds[k]
	if !active {
		if exists {
			delete(s.conds, k)
			s.bump()
		}
		return
	}
	if live, ok := s.configured[Subject(spec.Subject)]; ok && !slices.Contains(live, id) {
		return
	}
	if exists && maps.EqualFunc(cur.Facts, facts, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
		return
	}
	since := time.Now().UTC().Truncate(time.Second)
	if exists {
		since = cur.Since
	}
	s.conds[k] = health.Condition{Code: string(code), ID: id, Level: spec.Level, Since: since, Facts: maps.Clone(facts)}
	s.bump()
}

// Configure sets subject's configured ids, clears every condition of that
// subject outside them, and from then on Report drops a raise outside them;
// a subject never configured accepts every id. An unknown subject is a
// programming fault: logged at ERROR, and nothing changes.
func (s *Store) Configure(subject Subject, ids []string) {
	if !slices.ContainsFunc(Codes, func(c health.Code) bool { return c.Subject == string(subject) && subject != "" }) {
		slog.Error("conditions of an unknown subject were configured", "subject", string(subject))
		return
	}
	ids = slices.Sorted(slices.Values(ids))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.configured[subject] = slices.Compact(ids)
	cleared := false
	for k := range s.conds {
		if codeOf(k.code).Subject == string(subject) && !slices.Contains(ids, k.id) {
			delete(s.conds, k)
			cleared = true
		}
	}
	if cleared {
		s.bump()
	}
}

// Conditions derives the active conditions, sorted by code then id, and
// each configured subject's ids, the read the condition family serves.
func (s *Store) Conditions() (active []health.Condition, configured map[string][]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	configured = make(map[string][]string, len(s.configured))
	for sub, ids := range s.configured {
		configured[string(sub)] = slices.Clone(ids)
	}
	return s.conditionsLocked(), configured
}

func (s *Store) conditionsLocked() []health.Condition {
	out := make([]health.Condition, 0, len(s.conds))
	for _, c := range s.conds {
		c.Facts = maps.Clone(c.Facts)
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b health.Condition) int {
		return cmp.Or(cmp.Compare(a.Code, b.Code), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func codeOf(code ConditionCode) *health.Code {
	i := slices.IndexFunc(Codes, func(c health.Code) bool { return c.Name == string(code) })
	if i < 0 {
		return nil
	}
	return &Codes[i]
}
