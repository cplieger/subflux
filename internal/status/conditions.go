package status

import (
	"bytes"
	"cmp"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/backup"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire/settingsapi"
)

// ConditionCode names one kind of condition; its values are Codes' names.
type ConditionCode string

// The condition codes, each declared once in Codes.
const (
	CodeStore          ConditionCode = "store"
	CodeJobRecords     ConditionCode = "job_records"
	CodeAdminSocket    ConditionCode = "admin_socket"
	CodeRestartPending ConditionCode = "restart_pending"
	CodeSearchesPaused ConditionCode = "searches_paused"
	CodePendingWrites  ConditionCode = "pending_writes"
	CodeProvider       ConditionCode = "site"
	CodeProviderData   ConditionCode = "site_data"
	CodeSource         ConditionCode = "source"
	CodeSeriesOrder    ConditionCode = "series_order"
	CodeMediaServer    ConditionCode = "media_server"
	CodeMediaRoot      ConditionCode = "media_root"
	CodeMediaFolder    ConditionCode = "media_folder"
	CodeUnconfirmed    ConditionCode = settingsapi.CondUnconfirmed
	CodeKeyFileMissing ConditionCode = "key_file_missing"
	CodeKeyFileForeign ConditionCode = "key_file_foreign"

	CodeKeyFileUnusable ConditionCode = "key_file_unusable"
	CodeKeyFileOlder    ConditionCode = "key_file_older"
	CodeDataReachWide   ConditionCode = "data_reach_wide"

	CodeTrustedProxiesUnverifiable ConditionCode = "trusted_proxies_unverifiable"
	CodeTLSRootExpiring            ConditionCode = "tls_root_expiring"
	CodeTLSReissueFailed           ConditionCode = "tls_reissue_failed"
	CodeTLSLeafFileUnwritten       ConditionCode = "tls_leaf_file_unwritten"
	CodeTLSCandidateRootInvalid    ConditionCode = "tls_candidate_root_invalid"
)

// Subject is what a condition's id names.
type Subject string

// The subjects, each the Subject of its codes in Codes.
const (
	SubjectProvider    Subject = "site"
	SubjectSource      Subject = "source"
	SubjectMediaServer Subject = "media_server"
	SubjectMediaRoot   Subject = "media_root"
	// The libraries' own.
	SubjectStoreFile Subject = "store_file"
	SubjectSection   Subject = "settings_section"
	SubjectPath      Subject = "path"
)

// Fact names and closed text values the reporters set.
const (
	FactLogFormat        = "log_format"
	FactWaitingCount     = "waiting_count"
	FactRemovedRootCount = "removed_root_count"
	FactNotAfterAt       = "not_after_at"
	FactRootFingerprint  = "root_fingerprint"
	FactReason           = "reason"
	FactRefreshedAt      = "refreshed_at"
	FactCause            = "cause"
	FactOtherCount       = "other_count"
	FactCatalogue        = "catalogue"
	FactSeries           = "series"
	FactRetryAt          = "retry_at"
	FactFolder           = "folder"
	FactPath             = "path"
	FactLaterKeyAt       = "later_key_at"
	FactState            = "state"

	ReasonIncomplete = "login_incomplete"
	ReasonRefused    = "credential_refused"
	ReasonRefused401 = "credential_refused_401"
	ReasonRefused403 = "credential_refused_403"
	ReasonDNS        = "dns"
	ReasonRefusedTCP = "connection_refused"
	ReasonTLS        = "tls"

	ReasonNotMounted = "not_mounted"
	ReasonMissing    = "missing"
	ReasonEmpty      = "empty"
	ReasonFull       = "full"
	ReasonDenied     = "denied"
	ReasonSilent     = "silent"
	ReasonFailed     = "failed"

	CauseKeyAgain    = "key_again"
	CauseSetting     = "setting_refused"
	CauseCredentials = "credentials_refused"
	CauseFailed      = "failed"
	CauseUnserved    = "setting_unserved"
	CauseCatalogue   = "catalogue_refused"
	CauseConflict    = "id_conflict"

	CatalogueTVDB = "tvdb"
	CatalogueTMDB = "tmdb"

	StateSetupFailed   = "setup_failed"
	StateUnreachable   = "unreachable"
	StateKeyRefused    = CauseCredentials
	StateUnusable      = "unusable"
	StateRefreshFailed = "refresh_failed"
)

// Values are the names of Codes.
func (ConditionCode) Values() []string { return Codes.Names() }

// Open says that an older page meets codes it does not know.
func (ConditionCode) Open() bool { return true }

// Bytes is how long a code is.
func (ConditionCode) Bytes() (lo, hi int) { return 1, 64 }

// Codes is subflux's closed list of condition codes: its own, then those of the
// libraries.
var Codes = slices.Concat(health.Codes{
	{
		Name: string(CodeStore), Level: health.LevelProblem, Urgent: true,
		Meaning: "One of the two databases does not open.",
	},
	{
		Name: string(CodeJobRecords), Level: health.LevelWarning,
		Meaning: "Finished jobs are not yet stored; subflux keeps retrying.",
	},
	{
		Name: string(CodeAdminSocket), Level: health.LevelWarning,
		Meaning: "The admin socket could not be set up, so the local admin commands are unavailable.",
	},
	{
		Name: string(CodeRestartPending), Level: health.LevelWarning,
		Facts: []health.FactSpec{
			{Name: FactLogFormat, Kind: health.FactText, Values: []string{"json", "text"}, Optional: true, Meaning: "The requested log format, which only a start applies."},
		},
		Meaning: "A requested setting differs from the one in force, and only a start applies it.",
	},
	{
		Name: string(CodeSearchesPaused), Level: health.LevelWarning,
		Meaning: "Somebody has halted the searches for more than a day, so new downloads get no subtitles until somebody lets them go on.",
	},
	{
		Name: string(CodePendingWrites), Level: health.LevelWarning,
		Facts: []health.FactSpec{
			{Name: FactWaitingCount, Kind: health.FactNumber, Reading: true, Meaning: "Subtitle writes that wait for their media folders."},
			{Name: FactRemovedRootCount, Kind: health.FactNumber, Reading: true, Meaning: "Of those, the writes under a removed media root."},
		},
		Meaning: "Subtitle writes wait for media folders that cannot be written now.",
	},
	{
		Name: string(CodeProvider), Subject: string(SubjectProvider), Level: health.LevelProblem,
		Facts: []health.FactSpec{
			{
				Name: FactReason, Kind: health.FactText,
				Values:  []string{ReasonIncomplete, ReasonRefused, ReasonRefused401, ReasonRefused403, ReasonDNS, ReasonRefusedTCP, ReasonTLS},
				Meaning: "Why the subtitle site is unusable: it is on and lacks its user name, password or key, its credential was refused, with the HTTP status when 401 or 403, or its host failed to resolve, refused the connection or failed the TLS handshake.",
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
				Values:  []string{CauseKeyAgain, CauseSetting, CauseCredentials, CauseFailed, CauseUnserved, CauseCatalogue, CauseConflict},
				Meaning: "The first of the source's conditions: its key has to be given again, this version refuses its settings, its credential was refused, it failed, it no longer serves a setting, a catalogue refused its token, or two of its items claim one id.",
			},
			{Name: FactOtherCount, Kind: health.FactNumber, Reading: true, Meaning: "The source's further conditions beyond cause."},
			{
				Name: FactCatalogue, Kind: health.FactText, Values: []string{CatalogueTVDB, CatalogueTMDB}, Optional: true,
				Meaning: "The catalogue whose token was refused, when cause is catalogue_refused.",
			},
			{
				Name: FactSeries, Kind: health.FactText, Optional: true,
				Meaning: "The title of a series that waits for it, when cause is catalogue_refused, as its source lists it: one line of at most 512 bytes.",
			},
			{
				Name: FactRetryAt, Kind: health.FactInstant, Optional: true,
				Meaning: "When a refused key is sent again. Absent once it was refused three times, since somebody has to save or test the source then, and where a call was denied although the key is good.",
			},
		},
		Meaning: "A media source cannot be reached or needs attention.",
	},
	{
		Name: string(CodeSeriesOrder), Subject: string(SubjectSource), Level: health.LevelWarning,
		Facts: []health.FactSpec{
			{
				Name: FactSeries, Kind: health.FactText, Optional: true,
				Meaning: "The title of the first such series, as its source lists it: one line of at most 512 bytes.",
			},
			{Name: FactOtherCount, Kind: health.FactNumber, Reading: true, Meaning: "How many more series of this source are in the same state."},
		},
		Meaning: "The episode list of a series cannot be read. Its known episodes are searched as before. Its new and renumbered ones wait.",
	},
	{
		Name: string(CodeMediaServer), Subject: string(SubjectMediaServer), Level: health.LevelProblem,
		Facts: []health.FactSpec{
			{
				Name: FactState, Kind: health.FactText,
				Values:  []string{StateSetupFailed, StateUnreachable, StateKeyRefused, StateUnusable, StateRefreshFailed},
				Meaning: "The media server could not be set up, cannot be reached, has refused the key, cannot be used with subflux's folders, or failed a refresh.",
			},
			{
				Name: FactRetryAt, Kind: health.FactInstant, Optional: true,
				Meaning: "When a refused key is sent again. Absent once it was refused three times: then somebody has to save or test the media server.",
			},
		},
		Meaning: "A media server cannot be reached or refuses subflux.",
	},
	{
		Name: string(CodeMediaRoot), Subject: string(SubjectMediaRoot), Level: health.LevelProblem,
		Facts: []health.FactSpec{{
			Name: FactReason, Kind: health.FactText, Values: []string{ReasonNotMounted, ReasonMissing, ReasonEmpty, ReasonFull, ReasonDenied, ReasonSilent, ReasonFailed},
			Meaning: "Why: nobody has mounted it, or a path mapping is wrong, it is missing in the share that is mounted, it is empty although videos are known in it, its disk is full, it may not be read or written, it gives no answer, or something else, which the log has.",
		}},
		Meaning: "A media root cannot be read or written, so the share is likely unmounted, full or hung.",
	},
	{
		Name: string(CodeMediaFolder), Level: health.LevelProblem,
		Facts: []health.FactSpec{
			{Name: FactReason, Kind: health.FactText, Values: []string{ReasonFull, ReasonDenied}, Meaning: "Why: its disk has no room for a subtitle, or subflux may not write there."},
			{Name: FactFolder, Kind: health.FactText, Meaning: "The first such folder by its path, as subflux sees it: one line of at most 512 bytes."},
			{Name: FactOtherCount, Kind: health.FactNumber, Reading: true, Meaning: "How many more folders are in the same state."},
		},
		Meaning: "A folder with videos lets subflux save no subtitle. Nothing is searched for its videos by itself. subflux tries it again every 5 minutes.",
	},
}, health.Codes{health.KeyFileMissing(), health.KeyFileForeign(), health.KeyFileUnusable(), health.KeyFileOlder(), health.DataReachWide()}, sqlitestore.ConditionCodes(), backup.ConditionCodes(), settings.ConditionCodes(), settingsapi.ConditionCodes(), httpserver.ConditionCodes(), accesswire.ConditionCodes())

// Detail is what code means, for the log.
func Detail(code string) string {
	if c := codeOf(ConditionCode(code)); c != nil {
		return c.Meaning
	}
	return ""
}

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
		slog.Error("condition.facts.unfit", "detail", "a condition that does not fit its code was dropped", "code", string(code))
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
	if s.keyFileAwayLocked() && lacksKey(code, facts) {
		return
	}
	if exists && maps.EqualFunc(cur.Facts, facts, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
		return
	}
	since := time.Now().UTC().Truncate(time.Second)
	if exists {
		since = cur.Since
	}
	s.conds[k] = health.Condition{Code: string(code), ID: id, Level: spec.Level, Since: since, Facts: maps.Clone(facts), Unhealthy: unhealthy(code, facts)}
	s.bump()
}

// unhealthy reports whether code turns the container red: a folder that somebody has mounted
// takes nothing, or what is stored does not open. A folder nobody has mounted is a setting.
func unhealthy(code ConditionCode, facts health.Facts) bool {
	why, _ := facts.Text(FactReason)
	return code == CodeStore || code == CodeMediaFolder || code == CodeMediaRoot && why != ReasonNotMounted
}

// Take puts active, all that a library says of its codes, in the place of what it said
// before.
func (s *Store) Take(codes health.Codes, active []health.Condition) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for k := range s.conds {
		if name := string(k.code); slices.Contains(codes.Names(), name) &&
			!slices.ContainsFunc(active, func(c health.Condition) bool { return c.Code == name && c.ID == k.id }) {
			delete(s.conds, k)
			changed = true
		}
	}
	for _, c := range active {
		k := condKey{ConditionCode(c.Code), c.ID}
		cur, stands := s.conds[k]
		c.Facts = maps.Clone(c.Facts)
		s.conds[k] = c
		changed = changed || !stands || cur.Unhealthy != c.Unhealthy || !sameState(codeOf(k.code), cur.Facts, c.Facts)
	}
	if changed {
		s.bump()
	}
}

// sameState reports whether a and b differ at most in readings, which move while a
// condition stands.
func sameState(code *health.Code, a, b health.Facts) bool {
	for _, f := range code.Facts {
		if !f.Reading && !bytes.Equal(a[f.Name], b[f.Name]) {
			return false
		}
	}
	return true
}

func (s *Store) keyFileAwayLocked() bool {
	return slices.ContainsFunc([]ConditionCode{CodeKeyFileMissing, CodeKeyFileForeign, CodeKeyFileUnusable, CodeKeyFileOlder}, func(c ConditionCode) bool {
		_, stands := s.conds[condKey{code: c}]
		return stands
	})
}

// lacksKey reports whether a condition asks for a key to be given again, which nobody has
// to while only the key file is away.
func lacksKey(code ConditionCode, facts health.Facts) bool {
	why, _ := facts.Text(map[ConditionCode]string{CodeSource: FactCause, CodeProvider: FactReason, CodeMediaServer: FactState}[code])
	switch why {
	case CauseKeyAgain, ReasonIncomplete, StateSetupFailed:
		return true
	}
	return false
}

// Configure sets subject's configured ids, clears every condition of that
// subject outside them, and from then on Report drops a raise outside them;
// a subject never configured accepts every id. An unknown subject is a
// programming fault: logged at ERROR, and nothing changes.
func (s *Store) Configure(subject Subject, ids []string) {
	if !slices.ContainsFunc(Codes, func(c health.Code) bool { return c.Subject == string(subject) && subject != "" }) {
		slog.Error("condition.subject.unknown", "subject", string(subject))
		return
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := !slices.Equal(s.configured[subject], ids)
	s.configured[subject] = ids
	for k := range s.conds {
		if codeOf(k.code).Subject == string(subject) && !slices.Contains(ids, k.id) {
			delete(s.conds, k)
			changed = true
		}
	}
	if changed {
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
