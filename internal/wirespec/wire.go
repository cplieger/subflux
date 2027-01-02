// Package wirespec holds subflux's wire types and their bounds. A bounded
// type declares its bound by method (Range, Bytes, Count).
package wirespec

import (
	"encoding/hex"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/enumtext"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
)

// Hex16 is a 16-byte identity (a store epoch, a boot id, a run id) on the wire
// as 32 lowercase hex characters.
type Hex16 [16]byte

// MarshalText answers 32 lowercase hex characters.
func (h Hex16) MarshalText() ([]byte, error) { return hexText(h[:]), nil }

// UnmarshalText refuses anything but 32 lowercase hex characters.
func (h *Hex16) UnmarshalText(b []byte) error { return unhexText(h[:], "Hex16", b) }

func hexText(b []byte) []byte { return hex.AppendEncode(nil, b) }

// unhexText fills dst from b, leaving dst unchanged on error. hex.Decode
// alone admits uppercase, which would give one value two spellings.
func unhexText(dst []byte, typ string, b []byte) error {
	if len(b) != 2*len(dst) {
		return errtext.Errorf("the %s is %d characters, want %d", errtext.Own(typ), len(b), 2*len(dst))
	}
	for _, c := range b {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return errtext.Errorf("the %s of %d characters is not lowercase hex", errtext.Own(typ), len(b))
		}
	}
	_, err := hex.Decode(dst, b)
	return err
}

// RootParams is the {root} path parameter. In every *Params type each
// field's json name is its {wildcard}, decoded only through
// encoding.TextUnmarshaler or as a bounded string.
type RootParams struct {
	Root media.RootKey `json:"root"`
}

// ItemParams is the {key} path parameter.
type ItemParams struct {
	Key media.Key `json:"key"`
}

// ItemQuery names one of the item's files; without it the first one is meant.
type ItemQuery struct {
	Instance *statedb.InstanceID `json:"instance,omitempty"`
}

// LockParams names one pair of one instance: a lock is set
// for every item of the instance at once.
type LockParams struct {
	Target   language.Tag       `json:"target"`
	Instance statedb.InstanceID `json:"instance"`
	Variant  language.Variant   `json:"variant"`
}

// InstanceParams is the {instance} path parameter.
type InstanceParams struct {
	Instance statedb.InstanceID `json:"instance"`
}

// FileParams names one file beside one instance's video.
type FileParams struct {
	Name     FileName           `json:"name"`
	Instance statedb.InstanceID `json:"instance"`
}

// BarredParams names one entry of an item's never_again.
type BarredParams struct {
	Key media.Key `json:"key"`
	ID  Count     `json:"id"`
}

// JobParams is the {id} path parameter.
type JobParams struct {
	ID status.JobID `json:"id"`
}

// SourceParams is the {source} path parameter.
type SourceParams struct {
	Source media.SourceID `json:"source"`
}

// PosterQuery asks for the wide picture in the place of the poster.
type PosterQuery struct {
	Wide bool `json:"wide,omitempty"`
}

// PreviewQuery starts a preview FromMs into the video.
type PreviewQuery struct {
	FromMs AtMs `json:"from_ms,omitempty"`
}

// SpeechQuery names a piece of a video, LengthMs 0 for two minutes.
type SpeechQuery struct {
	FromMs   AtMs    `json:"from_ms,omitempty"`
	LengthMs PieceMs `json:"length_ms,omitempty"`
}

// SpeechDoc is when somebody speaks in a piece of a video, in milliseconds of the video.
type SpeechDoc struct {
	Spans []SpokenDoc `json:"spans"`
}

// SpokenDoc is one stretch of speech.
type SpokenDoc struct {
	StartMs AtMs `json:"start_ms"`
	EndMs   AtMs `json:"end_ms"`
}

// RescanQuery names the scanning source; with one owning source it may
// be absent.
type RescanQuery struct {
	Source *media.SourceID `json:"source,omitempty"`
}

// LockRequest sets or clears an instance's lock.
type LockRequest struct {
	Locked bool `json:"locked"`
}

// CandidatesRequest searches for subtitles in Target.
type CandidatesRequest struct {
	Target language.Tag `json:"target"`
}

// DownloadRequest takes one held candidate as Variant, with KeepLooking as if a scan had
// found it.
type DownloadRequest struct {
	Handle      search.Handle    `json:"handle"`
	Variant     language.Variant `json:"variant"`
	KeepLooking bool             `json:"keep_looking,omitempty"`
}

// UploadRequest is files.upload's body: Bytes is the file or archive in
// base64 and Name one line, each within its type's bound. Either refused is
// invalid_body at its field.
type UploadRequest struct {
	Name    UploadName       `json:"name"`
	Target  language.Tag     `json:"target"`
	Bytes   UploadBytes      `json:"bytes"`
	Item    media.Key        `json:"item"`
	Variant language.Variant `json:"variant"`
}

// TimingRequest is a timing a person chose.
type TimingRequest struct {
	Timing TimingWire `json:"timing"`
}

// RenderRequest asks for a file's cues under a timing, from FromMs on, which is
// that of the preview they lie over.
type RenderRequest struct {
	Version Version    `json:"version"`
	Timing  TimingWire `json:"timing"`
	FromMs  AtMs       `json:"from_ms,omitempty"`
}

// RenderDoc is ten minutes of a file's cues as WebVTT, which begins at 0 where
// the asked window begins.
type RenderDoc struct {
	VTT string `json:"vtt"`
}

// SyncMethod is what a sync times a file against. The zero value is none.
type SyncMethod uint8

// The methods: another subtitle inside the video, or its sound.
const (
	SyncReference SyncMethod = iota + 1
	SyncAudio
)

var syncMethodNames = []string{SyncReference: "reference", SyncAudio: "audio"}

// MarshalText is reference or audio.
func (m SyncMethod) MarshalText() ([]byte, error) {
	return enumtext.Marshal(syncMethodNames, "sync method", m)
}

// UnmarshalText reads MarshalText's words and refuses every other text.
func (m *SyncMethod) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(syncMethodNames, "sync method", b, m)
}

// Values lists the words MarshalText writes.
func (SyncMethod) Values() []string { return enumtext.Values(syncMethodNames) }

// Timing is m as the aligner knows it.
func (m SyncMethod) Timing() timing.Method {
	if m == SyncAudio {
		return timing.Audio
	}
	return timing.MethodReference
}

// SyncRequest asks for a timing for one file by Method.
type SyncRequest struct {
	Version Version    `json:"version"`
	Method  SyncMethod `json:"method"`
}

// FileAt is one of many files, in the version its caller saw.
type FileAt struct {
	Tag Version    `json:"tag"`
	ID  FileRefDoc `json:"id"`
}

// ResyncRequest syncs many files by Method.
type ResyncRequest struct {
	Items  FilesAt    `json:"items"`
	Method SyncMethod `json:"method"`
}

// JobFilesDoc are the files of a sync of many, in its order.
type JobFilesDoc struct {
	Files []JobFileDoc `json:"files"`
}

// JobFileDoc is how a sync ended for one file: synced, stopped before it was its turn,
// continued when the job was cut off and another goes on with it, or the code of what kept it from being saved, such as unverified; waiting while it is
// to be done. OffsetMs and Confidence are what was measured, absent when nothing was.
type JobFileDoc struct {
	Result     string     `json:"result"`
	File       FileRefDoc `json:"file"`
	OffsetMs   ShiftMs    `json:"offset_ms,omitempty"`
	Confidence float64    `json:"confidence,omitempty"`
}

// ChooseFileRequest names the file that is subflux's own, or says that none is.
type ChooseFileRequest struct {
	File FileName `json:"file,omitempty"`
	None bool     `json:"none,omitempty"`
}

// DeleteFilesRequest names the files to delete.
type DeleteFilesRequest struct {
	Items FilesAt `json:"items"`
}

// DeletedFilesDoc says of each file asked for whether it was deleted, in their order.
type DeletedFilesDoc struct {
	Items []DeletedFileDoc `json:"items"`
}

// DeletedFileDoc is a file, and why it was not deleted when it was not.
type DeletedFileDoc struct {
	Error *RefusalDoc `json:"error"`
	ID    FileRefDoc  `json:"id"`
}

// RefusalDoc is what the call for one of many would have been refused with.
type RefusalDoc struct {
	Code    errcode.Code `json:"code"`
	Message string       `json:"message"`
}

// ItemFilesDoc are the subtitles of one video of a title: Files beside it, and
// Embedded the tracks in it, null while nobody has looked. Unread is why Files is null.
type ItemFilesDoc struct {
	Key      media.Key          `json:"key"`
	Files    []FileDoc          `json:"files"`
	Embedded []TrackDoc         `json:"embedded"`
	Instance statedb.InstanceID `json:"instance"`
	Unread   Unread             `json:"unread,omitempty"`
}

// SeasonQuery chooses one season of a title.
type SeasonQuery struct {
	Season *Count `json:"season,omitempty"`
}

// LackingDoc is how many videos lack a subtitle that no person has locked.
type LackingDoc struct {
	Videos Count `json:"videos"`
}

// ExternalIDsDoc is media.ExternalIDs; a zero id is absent.
type ExternalIDsDoc struct {
	TVDB Serial `json:"tvdb,omitempty"`
	TMDB Serial `json:"tmdb,omitempty"`
	IMDb Serial `json:"imdb,omitempty"`
}

// NumberingDoc is media.Numbering.
type NumberingDoc struct {
	Scheme  media.Scheme `json:"scheme"`
	Season  Count        `json:"season"`
	Episode Count        `json:"episode"`
}

// FlagsDoc is language.Flags.
type FlagsDoc struct {
	HI     bool `json:"hi"`
	Forced bool `json:"forced"`
}

// RootDoc is one library root: a series or a movie.
type RootDoc struct {
	Source     media.SourceID     `json:"source"`
	Title      string             `json:"title"`
	Link       string             `json:"link,omitempty"` // the source's page for the root
	AltTitles  []string           `json:"alt_titles"`
	Counts     []CoverageCountDoc `json:"counts"`
	External   ExternalIDsDoc     `json:"external"`
	Key        media.RootKey      `json:"key"`
	Year       Count              `json:"year,omitempty"`
	Kind       media.Kind         `json:"kind"`
	HasHistory bool               `json:"has_history"`
	Excluded   bool               `json:"excluded"` // by a tag of its source, so nothing is searched for it
	// OriginalLang is the language it was made in, which the rules for the audio try
	// first; absent when no source says it.
	OriginalLang language.Tag `json:"original_lang,omitzero"`
	// OwnLanguages are those a person wants for this title alone; null while the
	// rules decide.
	OwnLanguages []language.Wanted `json:"own_languages"`
	// TagLabels are the labels of its tags in every source that lists it, in lower
	// case.
	TagLabels []string `json:"tag_labels"`
	// Order is the one its source lists a series' episodes in; absent for a movie.
	Order *OrderDoc `json:"order,omitempty"`
}

// OrderDoc is an order of episodes. ID and Label are the source's own, empty when it names
// none. Default is the order that every key goes by.
type OrderDoc struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Default bool   `json:"default"`
}

// TitleLanguagesRequest is what one title wants in place of the rules.
type TitleLanguagesRequest struct {
	Languages []language.Wanted `json:"languages"`
}

// CoverageCountDoc is statedb.CoverageCount with the target's English
// name, as CoverageDoc carries it. Unknown counts those of Missing that no
// look at the video has settled yet.
type CoverageCountDoc struct {
	TargetName string           `json:"target_name"`
	Target     language.Tag     `json:"target"`
	Items      Count            `json:"items"`
	Exact      Count            `json:"exact"`
	Substitute Count            `json:"substitute"`
	Missing    Count            `json:"missing"`
	Unknown    Count            `json:"unknown"`
	Locked     Count            `json:"locked"`
	Variant    language.Variant `json:"variant"`
}

// CoverageDoc is an item's coverage of one target and variant.
type CoverageDoc struct {
	TargetName string           `json:"target_name"`
	Target     language.Tag     `json:"target"`
	Variant    language.Variant `json:"variant"`
	Coverage   statedb.Coverage `json:"coverage"`
	Locked     bool             `json:"locked"`
	// LastRefusal is the last automatic run's refusal of a Missing pair,
	// empty after a delivery and whenever Coverage is not Missing.
	LastRefusal search.WhyNot `json:"last_refusal,omitempty"`
}

// ItemRowDoc is one episode or movie in a list.
type ItemRowDoc struct {
	Title     string        `json:"title"`
	Coverage  []CoverageDoc `json:"coverage"`
	Key       media.Key     `json:"key"`
	Numbering *NumberingDoc `json:"numbering"` // null: only another order has the episode
	// SourceNumbering is how the source shows it, absent when that is the same.
	SourceNumbering *NumberingDoc      `json:"source_numbering,omitempty"`
	AirDate         string             `json:"air_date,omitempty"` // as the source lists it, YYYY-MM-DD
	Absolute        Count              `json:"absolute,omitempty"`
	Instance        statedb.InstanceID `json:"instance,omitempty"` // 0: no video
	Excluded        bool               `json:"excluded"`
	HasHistory      bool               `json:"has_history"`
}

// FileRefDoc names one file beside one instance's video.
type FileRefDoc struct {
	Name       FileName           `json:"name"`
	InstanceID statedb.InstanceID `json:"instance_id"`
}

// FactsDoc is rank.Facts.
type FactsDoc struct {
	Hash       bool     `json:"hash"`
	Source     rank.Tri `json:"source"`
	Group      rank.Tri `json:"group"`
	Service    rank.Tri `json:"service"`
	Cut        rank.Tri `json:"cut"`
	Rate       rank.Tri `json:"rate"`
	PreRelease bool     `json:"pre_release"`
	SeasonPack bool     `json:"season_pack"`
	// EpisodeByNumber: a pack member chosen by its number alone, so its
	// timing ran as the guard.
	EpisodeByNumber bool `json:"episode_by_number"`
}

// DecisionDoc is timing.Decision.
type DecisionDoc struct {
	Action timing.Action     `json:"action"`
	Skip   timing.SkipReason `json:"skip"`
}

// OutcomeDoc is timing.Outcome. Decision is absent for a file subflux did not
// download, for which it decided nothing.
type OutcomeDoc struct {
	Confidence float64        `json:"confidence"`
	OffsetMs   ShiftMs        `json:"offset_ms"`
	Decision   *DecisionDoc   `json:"decision,omitempty"`
	Method     timing.Method  `json:"method"`
	Verdict    timing.Verdict `json:"verdict"`
}

// ProvenanceDoc is statedb.Provenance: where a downloaded file came from.
// MatchedBy and Fit are absent for an upload, which nothing matched or graded,
// and Timing when no timing ran.
type ProvenanceDoc struct {
	Site              string         `json:"site"`
	Release           string         `json:"release"`
	Manual            bool           `json:"manual"`
	Uploaded          bool           `json:"uploaded"`
	MachineTranslated bool           `json:"machine_translated"`
	MatchedBy         rank.MatchedBy `json:"matched_by,omitempty"`
	Facts             FactsDoc       `json:"facts"`
	Fit               rank.Fit       `json:"fit,omitempty"`
	Timing            *OutcomeDoc    `json:"timing,omitempty"`
}

// FileDoc is one subtitle file beside a video. An Unreadable one, for lack of
// rights or over 16 MiB, has no Version and cannot be changed.
type FileDoc struct {
	Provenance *ProvenanceDoc `json:"provenance"` // null: not downloaded by subflux
	Timing     *TimingWire    `json:"timing,omitempty"`
	Version    Version        `json:"version,omitempty"`
	Ref        FileRefDoc     `json:"ref"`
	TagName    string         `json:"tag_name"`
	Tag        language.Tag   `json:"tag"`
	Ordinal    Count          `json:"ordinal,omitempty"`
	Flags      FlagsDoc       `json:"flags"`
	Managed    bool           `json:"managed"`
	Locked     bool           `json:"locked"`
	Unreadable bool           `json:"unreadable,omitempty"`
	// BetterName is what files.correct_name would call the file, absent when every
	// media server reads its name.
	BetterName string `json:"better_name,omitempty"`
	SizeBytes  Serial `json:"size_bytes,omitempty"`
}

// TrackDoc is one subtitle track embedded in a video.
type TrackDoc struct {
	Codec   string       `json:"codec"`
	Title   string       `json:"title"`
	Tag     language.Tag `json:"tag"`
	Index   Count        `json:"index"`
	Flags   FlagsDoc     `json:"flags"`
	Ignored bool         `json:"ignored"`
}

// LabelDoc is one subtitle as a media server labels it.
type LabelDoc struct {
	File        string   `json:"file"`
	LanguageTag string   `json:"language_tag"`
	Display     string   `json:"display"`
	Flags       FlagsDoc `json:"flags"`
}

// ServerLabelsDoc is one media server's labels for a video, or its Error.
// NotHeld: the server has no item at the video's path.
type ServerLabelsDoc struct {
	Server  string     `json:"server"`
	Error   string     `json:"error,omitempty"`
	Labels  []LabelDoc `json:"labels"`
	NotHeld bool       `json:"not_held,omitempty"`
}

// LabelsDoc is what each media server makes of the subtitles beside one video.
type LabelsDoc struct {
	Servers []ServerLabelsDoc `json:"servers"`
}

// CopyDoc is one file of an item. Path is where subflux sees it, since copies in
// two libraries often share their name.
type CopyDoc struct {
	VideoName string             `json:"video_name"`
	Path      string             `json:"path"`
	Instance  statedb.InstanceID `json:"instance"`
}

// UnclearDoc is a subtitle that subflux wrote and somebody has renamed and copied since:
// each of CouldBe, which are in files or unparsed too, has its text. File is how subflux
// knew it.
type UnclearDoc struct {
	CouldBe []string `json:"could_be"`
	File    FileDoc  `json:"file"`
}

// ItemDoc is the item page's read, for one file of the item. Files, Unclear, Unparsed
// and Writing are null outside Active, for an item with no video (Live false)
// and with an Unread. Embedded is null then too, and until somebody has looked
// into the video.
type ItemDoc struct {
	VideoName    string            `json:"video_name,omitempty"` // the base name only
	Copies       []CopyDoc         `json:"copies"`               // every file of the item, this one included
	Root         RootDoc           `json:"root"`
	OriginalLang language.Tag      `json:"original_lang"`
	AudioLangs   []language.Tag    `json:"audio_langs"`
	Files        []FileDoc         `json:"files"`
	Unclear      []UnclearDoc      `json:"unclear"`
	Unparsed     []string          `json:"unparsed"`
	Writing      []string          `json:"writing"` // names whose last write has not ended; they are in no other list
	Embedded     []TrackDoc        `json:"embedded"`
	NeverAgain   []BarredDoc       `json:"never_again"` // the newest first
	Waits        []WaitDoc         `json:"waits"`
	Item         ItemRowDoc        `json:"item"`
	WantedBy     language.WantedBy `json:"wanted_by"`           // what decides the languages in item.coverage
	LengthMs     LengthMs          `json:"length_ms,omitempty"` // the video's; absent until it was read or when it does not say
	// Unwritable: the writer last failed to create a file in the
	// video's folder while its root accepted writes.
	Unwritable bool `json:"unwritable"`
	Live       bool `json:"live"`
	// Unread is why Files and Unparsed are null although Live.
	Unread Unread `json:"unread,omitempty"`
}

// BarredDoc is a subtitle that no search takes again for the item.
type BarredDoc struct {
	Since   time.Time    `json:"since"`
	Site    string       `json:"site"`
	Release string       `json:"release"`
	Target  language.Tag `json:"target"`
	ID      Count        `json:"id"`
}

// WaitDoc is a site that had nothing for the item in Target the last Times times it
// was asked, so that a search by itself asks it again from NextAt on.
type WaitDoc struct {
	NextAt time.Time    `json:"next_at"`
	Site   SiteID       `json:"site"`
	Target language.Tag `json:"target"`
	Times  Count        `json:"times"`
}

// Unread is why the files beside a video could not be read.
type Unread uint8

// The reasons: the video is not where its source says; its media folder is not
// mounted, or not yet looked at; no media folder contains it; subflux may not
// read it.
const (
	UnreadVideoGone Unread = iota + 1
	UnreadRootUnavailable
	UnreadOutsideRoot
	UnreadDenied
)

var unreadNames = []string{UnreadVideoGone: "video_gone", UnreadRootUnavailable: "media_root_unavailable", UnreadOutsideRoot: "outside_root", UnreadDenied: "media_denied"}

// MarshalText is the reason's word.
func (u Unread) MarshalText() ([]byte, error) { return enumtext.Marshal(unreadNames, "reason", u) }

// UnmarshalText reads MarshalText's words and refuses every other text.
func (u *Unread) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(unreadNames, "reason", b, u)
}

// Values lists the words MarshalText writes.
func (Unread) Values() []string { return enumtext.Values(unreadNames) }

// ProposalDoc is a finished sync job's proposed timing for one file.
type ProposalDoc struct {
	Version Version      `json:"version"`
	File    FileRefDoc   `json:"file"`
	Job     status.JobID `json:"job"`
	Timing  TimingWire   `json:"timing"`
	Outcome OutcomeDoc   `json:"outcome"`
}

// CandidateDoc is one subtitle a manual search found.
type CandidateDoc struct {
	Site              string             `json:"site"`
	LangName          string             `json:"lang_name"`
	Handle            search.Handle      `json:"handle"`
	Reason            string             `json:"reason"`
	Release           string             `json:"release"`
	Lang              language.Tag       `json:"lang"`
	Covers            []NumberingDoc     `json:"covers"`
	Facts             FactsDoc           `json:"facts"`
	Flags             FlagsDoc           `json:"flags"`
	Closeness         language.Closeness `json:"closeness"`
	MatchedBy         rank.MatchedBy     `json:"matched_by,omitempty"`
	Class             language.Class     `json:"class"`
	Fit               rank.Fit           `json:"fit"`
	Automatic         bool               `json:"automatic"`
	WhyNot            search.WhyNot      `json:"why_not"`
	MachineTranslated bool               `json:"machine_translated"`
}

// SiteAnswerDoc is one enabled provider's outcome in a manual search:
// count when answered, until when paused, cause when failed or
// not_asked. Credit is what the provider's terms ask to be shown beside it.
type SiteAnswerDoc struct {
	Until  *time.Time    `json:"until,omitempty"`
	Credit *CreditDoc    `json:"credit,omitempty"`
	Site   string        `json:"site"`
	Cause  string        `json:"cause,omitempty"`
	Count  Count         `json:"count,omitempty"`
	Answer search.Answer `json:"answer"`
	More   bool          `json:"more,omitempty"` // the site has more than the count, or its answer was as long as it can be: subflux reads so many results of one site and no more
}

// CreditDoc is a provider's credit line and where it links to.
type CreditDoc struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// JobDoc is status.Job.
type JobDoc struct {
	Ended       time.Time      `json:"ended,omitzero"`
	Started     time.Time      `json:"started"`
	Phase       string         `json:"phase"`
	Source      media.SourceID `json:"source,omitempty"`
	Scope       string         `json:"scope"`
	Cause       string         `json:"cause,omitempty"`
	ID          status.JobID   `json:"id"`
	Done        Count          `json:"done"`
	Total       Count          `json:"total"`
	Found       Count          `json:"found"` // subtitles a search has saved
	OwnerID     Owner          `json:"owner_id"`
	Rev         Serial         `json:"rev"`
	Cancellable bool           `json:"cancellable"`
	Outcome     status.Outcome `json:"outcome"`
	State       status.State   `json:"state"`
	Kind        status.Kind    `json:"kind"`
}

// SiteHealthDoc is one provider's health.
type SiteHealthDoc struct {
	Until  time.Time     `json:"until,omitzero"`
	ID     string        `json:"id"`
	Reason string        `json:"reason,omitempty"`
	Health status.Health `json:"health"`
}

// Condition is one thing that is wrong.
type Condition = httpwire.Condition[status.ConditionCode]

// StatusDoc is the published status. Seq counts snapshots published since
// Boot. Jobs is a window of the newest 50, newest started first.
type StatusDoc struct {
	httpwire.Conditions[status.ConditionCode]
	Jobs       []JobDoc        `json:"jobs"`
	Sites      []SiteHealthDoc `json:"sites"`
	Seq        Serial          `json:"seq"`
	Unfinished Count           `json:"unfinished"` // every unfinished job, every owner
	Boot       Hex16           `json:"boot"`
	TimeZone   string          `json:"time_zone,omitempty"` // the zone subflux goes by, such as Europe/Paris
}

// TryParams names a line of the history.
type TryParams struct {
	Try Serial `json:"try"`
}

// HistoryDoc is one download attempt.
type HistoryDoc struct {
	ID         Serial             `json:"id"`
	At         time.Time          `json:"at"`
	Refusal    AttemptRefusal     `json:"refusal"`
	Target     language.Tag       `json:"target"`
	Items      []media.Key        `json:"items"`
	Provenance ProvenanceDoc      `json:"provenance"`
	Attempt    Count              `json:"attempt"`
	Instance   statedb.InstanceID `json:"instance,omitempty"` // absent once the video is gone
	Run        Hex16              `json:"run"`
	Variant    language.Variant   `json:"variant"`
	Delivered  bool               `json:"delivered"`
	// Retimed: no try, the time of a saved subtitle was corrected.
	Retimed bool `json:"retimed"`
	// Title and Year are those of today, or the last ones once no source lists it.
	Title string `json:"title,omitempty"`
	Year  Count  `json:"year,omitempty"`
	// OwnerID is who picked it or set its time, 0 for subflux itself.
	OwnerID Owner `json:"owner_id"`
	// Replaced is what it took the place of, and for a corrected time what the subtitle
	// was before.
	Replaced *ProvenanceDoc `json:"replaced,omitempty"`
	// ReplacedID is the line that had brought what it took the place of.
	ReplacedID Serial `json:"replaced_id,omitempty"`
	Round      Serial `json:"round,omitempty"`
}

// HistoryDaysDoc is how many tries the query chooses for each day, the oldest first, and
// for each site, the one that brought the most first.
type HistoryDaysDoc struct {
	Days  []DayTallyDoc  `json:"days"`
	Sites []SiteTallyDoc `json:"sites"`
}

// DayTallyDoc is one day in subflux's own time zone.
type DayTallyDoc struct {
	Day string `json:"day"` // YYYY-MM-DD
	TallyDoc
}

// SiteTallyDoc is one site over all the days; Site is absent for what people uploaded
// and for files of their own whose time was corrected.
type SiteTallyDoc struct {
	Site string `json:"site,omitempty"`
	TallyDoc
}

// TallyDoc counts tries by their result.
type TallyDoc struct {
	Added    Count `json:"added"`
	Replaced Count `json:"replaced"`
	Refused  Count `json:"refused"`
	Retimed  Count `json:"retimed"`
}

// SearchesDoc is how the searches from the line stand. PausedSince is absent while they
// are not halted. Left is how many videos are due, without those of Now, and Next the
// first three of them.
type SearchesDoc struct {
	PausedSince time.Time      `json:"paused_since,omitzero"`
	Now         []SearchingDoc `json:"now"`
	Next        []WaitingDoc   `json:"next"`
	Rounds      []RoundDoc     `json:"rounds"`
	Left        Count          `json:"left"`
}

// WaitingDoc is a video in the line. ByPerson: somebody asked for its search.
type WaitingDoc struct {
	Title    string             `json:"title"`
	Item     media.Key          `json:"item"`
	Instance statedb.InstanceID `json:"instance"`
	Year     Count              `json:"year,omitempty"`
	ByPerson bool               `json:"by_person"`
}

// SearchingDoc is a video being searched. It has no Sites until they are asked.
type SearchingDoc struct {
	Since time.Time      `json:"since"`
	Sites []SiteAskedDoc `json:"sites"`
	WaitingDoc
}

// SiteAskedDoc is a site that is asked for a video.
type SiteAskedDoc struct {
	Site  string          `json:"site"`
	State search.AskState `json:"state"`
}

// RoundDoc is the searches one full scan of a source brought. Asked is how many videos
// it has: Searched, Later for those put off because a
// site rests or a folder is away, Dropped by a person, or Left. Found, Refused and Unsaved are its tries. Last is when its last video
// left the line.
type RoundDoc struct {
	Began    time.Time      `json:"began"`
	Last     time.Time      `json:"last"`
	Source   media.SourceID `json:"source"`
	ID       Serial         `json:"id"`
	Asked    Count          `json:"asked"`
	Searched Count          `json:"searched"`
	Later    Count          `json:"later"`
	Dropped  Count          `json:"dropped"`
	Left     Count          `json:"left"`
	Found    Count          `json:"found"`
	Refused  Count          `json:"refused"`
	Unsaved  Count          `json:"unsaved"`
	Runs     bool           `json:"runs"`
}

// RoundParams is the {round} path parameter.
type RoundParams struct {
	Round Serial `json:"round"`
}

// ClaimantDoc is a title that has a number, or a file, that another has too.
type ClaimantDoc struct {
	Source media.SourceID `json:"source"`
	Title  string         `json:"title"`
}

// UnidentifiedDoc is one entry of a source that subflux cannot place, so no
// search serves it, and why.
type UnidentifiedDoc struct {
	Source    media.SourceID     `json:"source"`
	Title     string             `json:"title"`          // the series' or the movie's
	Link      string             `json:"link,omitempty"` // the source's page for it
	ItemTitle string             `json:"item_title"`
	Others    []ClaimantDoc      `json:"others"`              // the titles that contradict it, for conflict and sources_disagree
	Numbering *NumberingDoc      `json:"numbering,omitempty"` // as the source numbers the episode
	Year      Count              `json:"year,omitempty"`
	Kind      media.Kind         `json:"kind"`
	Reason    mediasource.Reason `json:"reason"`
}

// CandidateList is a manual search's candidates and each enabled
// provider's outcome. Until is when the handles end.
type CandidateList struct {
	Until time.Time       `json:"until"`
	Items []CandidateDoc  `json:"items"`
	Sites []SiteAnswerDoc `json:"sites"`
	Total Count           `json:"total"` // of what was found; items are the best 50 of it
}

// AttemptRefusal is why a try was not saved, "" for one that was, and for one that was
// fetched and not chosen.
type AttemptRefusal string

// Values lists the words of search's tries.
func (AttemptRefusal) Values() []string { return append([]string{""}, search.Refusals()...) }

// CompareQuery names a video's release and a subtitle's.
type CompareQuery struct {
	Kind     *media.Kind `json:"kind,omitempty"` // an episode without it
	Video    UploadName  `json:"video"`
	Subtitle UploadName  `json:"subtitle"`
}

// CompareDoc is how the two fit, and the facts that say so.
type CompareDoc struct {
	Facts FactsDoc `json:"facts"`
	Fit   rank.Fit `json:"fit"`
}

// ExposureDoc is why public clients' requests count as exposure, and since
// when.
type ExposureDoc struct {
	Since    time.Time           `json:"since,omitzero"`
	LastSeen time.Time           `json:"last_seen,omitzero"`
	Reasons  []clientaddr.Reason `json:"reasons"` // plain_http | no_trusted_proxies
}

// Readiness is how far one part of the setup is.
type Readiness uint8

// The states, the better one later. A part of which there can be several has the
// state of its best.
const (
	// Missing: nobody has set it up.
	Missing Readiness = iota + 1
	// Off: it is there and switched off.
	Off
	// Waiting: it has not been asked yet.
	Waiting
	// Refused: it is not reached, refuses subflux, or lacks its key.
	Refused
	// Ready: it works.
	Ready
)

var readinessNames = []string{Missing: "missing", Off: "off", Waiting: "waiting", Refused: "refused", Ready: "ready"}

// MarshalText is missing, off, waiting, refused or ready.
func (r Readiness) MarshalText() ([]byte, error) {
	return enumtext.Marshal(readinessNames, "readiness", r)
}

// UnmarshalText reads MarshalText's words and leaves r on error.
func (r *Readiness) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(readinessNames, "readiness", b, r)
}

// Values lists the words MarshalText writes.
func (Readiness) Values() []string { return enumtext.Values(readinessNames) }

// ReadinessDoc is what there is of the setup, in the order it is needed.
type ReadinessDoc struct {
	Languages Readiness `json:"languages"`
	Sources   Readiness `json:"sources"`
	Folders   Readiness `json:"folders"`
	Sites     Readiness `json:"sites"`
	Address   Readiness `json:"address"`
}

// TargetDoc is one configured subtitle target and its variants.
type TargetDoc struct {
	Tag      language.Tag       `json:"tag"`
	Name     string             `json:"name"`
	Variants []language.Variant `json:"variants"`
}

// CloseNameDoc is a language close to another, and how close.
type CloseNameDoc struct {
	Name      string             `json:"name"`
	Tag       language.Tag       `json:"tag"`
	Closeness language.Closeness `json:"closeness"`
	Class     language.Class     `json:"class"`
}

// NameDoc is one language's English name and its close languages.
type NameDoc struct {
	Tag   language.Tag   `json:"tag"`
	Name  string         `json:"name"`
	Close []CloseNameDoc `json:"close"`
}

// LanguagesDoc is the language settings and names a client shows.
type LanguagesDoc struct {
	Targets        []TargetDoc `json:"targets"`
	Names          []NameDoc   `json:"names"`
	CloseVarieties bool        `json:"close_varieties"`
}

// SourceKindDoc is what a source can do for one kind of title it serves.
type SourceKindDoc struct {
	Kind    media.Kind `json:"kind"`
	Changes bool       `json:"changes"` // subflux can ask what changed
	Rescan  bool       `json:"rescan"`
	Posters bool       `json:"posters"`
}

// SourceDoc is one configured media source and its source condition, null
// when none is active.
type SourceDoc struct {
	Condition *Condition      `json:"condition"`
	ID        media.SourceID  `json:"id"`
	Type      SourceType      `json:"type"`
	Kinds     []SourceKindDoc `json:"kinds"`
	Enabled   bool            `json:"enabled"`
	Events    bool            `json:"events"` // it pushes its changes
	Tags      bool            `json:"tags"`
	Probed    bool            `json:"probed"` // false until it answered once, with nothing known of the rest
	// Held are the titles, 100 at most, of the series whose episode order nobody
	// can tell now, and HeldCount how many there are: only their new and renumbered
	// episodes wait.
	Held      []string `json:"held"`
	HeldCount Count    `json:"held_count"`
	// NextScanAt is when its next full scan begins by itself, absent while one is due
	// or running, and for a source that is off.
	NextScanAt time.Time `json:"next_scan_at,omitzero"`
}

// RootFoldersDoc is the folders a media source reports.
type RootFoldersDoc struct {
	Folders []RootFolderDoc `json:"folders"`
}

// RootFolderDoc is one folder a source reports: Local from
// the source's path mappings, State from mediawrite's FolderState.
type RootFolderDoc struct {
	Remote string                 `json:"remote"`
	Local  string                 `json:"local"`
	State  mediawrite.FolderState `json:"state"`
}

// MediaServerDoc is one configured media server and its media_server
// condition, null when none is active.
type MediaServerDoc struct {
	Condition *Condition `json:"condition"`
	ID        ServerID   `json:"id"`
	Type      ServerType `json:"type"`
	Enabled   bool       `json:"enabled"`
}
