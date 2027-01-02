package wirespec

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/storewire"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirecodes"
)

// The codes several rows answer themselves.
const (
	notConfigured  errcode.Code = "not_configured"
	rootUnknown    errcode.Code = "root_unknown"
	noInstance     errcode.Code = "instance_unknown"
	fileMissing    errcode.Code = "file_missing"
	fileUnreadable errcode.Code = "file_unreadable"
)

// Body caps beyond the table's 64 KiB default.
const (
	timingBody = 256 << 10
	// 500 resync files with 255-byte names reach about 817 KB under
	// encoding/json's HTML escaping, so 512 KiB would refuse a valid batch.
	documentBody = 1 << 20
	// uploadBody holds uploadMax in base64 plus the default for the other
	// fields.
	uploadBody = uploadBase64Max + 64<<10
)

// The owner chains a row lists, each owner before the owners whose
// sentinels it passes on, in the order the answer mapping tries them.
func storeOwners() []*httpwire.Owner  { return []*httpwire.Owner{statedb.Owner} }
func statusOwners() []*httpwire.Owner { return []*httpwire.Owner{status.Owner} }
func writeOwners() []*httpwire.Owner  { return []*httpwire.Owner{mediawrite.Owner, timing.Owner} }
func searchOwners() []*httpwire.Owner { return []*httpwire.Owner{search.Owner, status.Owner} }
func scanOwners() []*httpwire.Owner   { return []*httpwire.Owner{scan.Owner, status.Owner} }

func syncOwners() []*httpwire.Owner {
	return []*httpwire.Owner{syncsched.Owner, status.Owner, mediawrite.Owner, timing.Owner}
}

// A *mediasource.SourceError is typed, not a sentinel: the handler answers
// it as its own *httpwire.Error, so a row reaching a source lists its codes.
var (
	sourceCodes     = []errcode.Code{"source_failed", "source_unknown", "source_unsupported"}
	scanSourceCodes = []errcode.Code{"source_unknown", "source_unsupported"}
)

// schemes are the ones access's guard admits by: the browser's session cookie and
// an API key sent as a bearer token.
var schemes = []httpwire.Scheme{
	{Name: accesswire.SchemeSession, Kind: httpwire.SchemeAPIKeyCookie, Param: accounts.SessionCookie()},
	{Name: accesswire.SchemeKey, Kind: httpwire.SchemeBearer},
}

// Right is a call for a person and an API key that have it.
func Right(name string) httpwire.Access {
	return httpwire.Access{Class: httpwire.Scoped, Scope: name, Schemes: []string{accesswire.SchemeSession, accesswire.SchemeKey}}
}

// Admin is a call for a person who manages the others, and for no key.
var Admin = httpwire.Access{Class: httpwire.Session, Scope: access.RightUsers, PersonOnly: true, Schemes: []string{accesswire.SchemeSession}}

// jobStart is a Keyed POST answering the started job, as it was recorded. The
// errors of the store come first: nothing started, and a resend may.
func jobStart(ep *httpwire.Endpoint) httpwire.Endpoint {
	ep.Method, ep.Keyed, ep.Status = http.MethodPost, true, http.StatusAccepted
	ep.Owners = append([]*httpwire.Owner{storewire.Owner()}, ep.Owners...)
	ep.Response = reflect.TypeFor[JobDoc]()
	return *ep
}

// Prefix is where the calls lie.
const Prefix = "/api"

// What q looks into.
var (
	titleFields   = []string{"title", "alt_titles"}
	historyFields = append(slices.Clone(titleFields), "release")
)

// The lists of the live line, by what changes them.
const (
	ListLibrary  = "library" // what the sources report, and the subtitles beside it
	ListHistory  = "history"
	ListSearches = "searches" // what is searched from the line, and by which site
	ListSetup    = "setup"    // what a person has set up, in force
	ListStatus   = "status"   // jobs, conditions, and how sources, servers and sites do
	ListBackups  = "backups"
)

// Table answers a fresh copy of subflux's API table with the calls for the
// accounts, which are access's own, and those of the settings and the backups.
// Derive fills each row's error union.
func Table(accountCalls, settingsCalls, backupCalls *httpwire.Adapter) *httpwire.Table {
	description := httpwire.DescriptionAdapter()
	return &httpwire.Table{
		Catalog:   wirecodes.Catalog,
		Prefix:    Prefix,
		Version:   httpwire.APIVersion{Major: 1},
		Schemes:   schemes,
		Window:    24 * time.Hour,
		Lists:     Right(access.RightView),
		Areas:     areas,
		Endpoints: slices.Concat(setupRows(), libraryRows(), fileRows(), jobRows(), configRows(), connectionRows()),
		Adapters: []httpwire.AdapterUse{{
			Adapter: &description, Mount: []string{httpwire.DocumentRow, httpwire.VersionRow, httpwire.ReferenceRow, httpwire.APICatalogRow},
		}, {
			Adapter: accountCalls, Mount: accountRows, Skip: accountRowsLeftOut, Admits: true,
		}, {
			Adapter: settingsCalls, Mount: slices.DeleteFunc(rowsOf(settingsCalls), func(name string) bool { return name == signInImportCheck }), Skip: []string{signInImportCheck},
		}, {
			Adapter: backupCalls, Mount: rowsOf(backupCalls),
		}},
	}
}

// BesideTheLibrary answers the part of Table that needs no library: signing in, how
// subflux is, and the backups but for bringing settings alone into the library.
func BesideTheLibrary(accountCalls, backupCalls *httpwire.Adapter) *httpwire.Table {
	const area, intoLibrary = "status", "backups.settings"
	t := Table(accountCalls, &httpwire.Adapter{}, backupCalls)
	t.Endpoints = slices.DeleteFunc(t.Endpoints, func(e httpwire.Endpoint) bool { return !strings.HasPrefix(e.Name, area+".") })
	t.Areas = slices.DeleteFunc(slices.Clone(t.Areas), func(a httpwire.Area) bool { return a.Name != area })
	t.Adapters = slices.DeleteFunc(t.Adapters, func(a httpwire.AdapterUse) bool { return len(a.Adapter.Endpoints) == 0 })
	backups := &t.Adapters[len(t.Adapters)-1]
	backups.Mount, backups.Skip = slices.DeleteFunc(backups.Mount, func(name string) bool { return name == intoLibrary }), []string{intoLibrary}
	return t
}

// signInImportCheck says what a file of settings changes of the sign-in, which is nothing.
const signInImportCheck = "signin.import.check"

func rowsOf(a *httpwire.Adapter) []string {
	out := make([]string, len(a.Endpoints))
	for i := range a.Endpoints {
		out[i] = a.Endpoints[i].Name
	}
	return out
}

var areas = []httpwire.Area{
	{Name: "readiness", Description: "What subflux still needs before it finds subtitles."},
	{Name: "reach", Description: "How subflux is reached from other machines."},
	{Name: "library", Description: "The series and movies the sources report, their items and coverage."},
	{Name: "instances", Description: "One video file: its searches, candidates, preview, manual locks and notices to the media servers."},
	{Name: "history", Description: "The record of subtitle deliveries and refusals."},
	{Name: "searches", Description: "What subflux searches now and next, and halting that."},
	{Name: "rounds", Description: "The searches each full scan of a source brought, and what came of them."},
	{Name: "releases", Description: "Release names, as a search reads them."},
	{Name: "candidates", Description: "Subtitles a manual search found, downloaded by handle."},
	{Name: "files", Description: "Subtitle files beside a video: upload, timing, sync and deletion."},
	{Name: "status", Description: "The published state: jobs, conditions and the health of the sites."},
	{Name: "jobs", Description: "Background jobs: their progress, results and cancellation."},
	{Name: "ended_jobs", Description: "The background jobs that have ended, and how."},
	{Name: "languages", Description: "The configured target languages and their variants."},
	{Name: "sources", Description: "The media sources subflux reads its library from."},
	{Name: "sites", Description: "The subtitle sites subflux searches, each with its login."},
	{Name: "media_servers", Description: "The media servers subflux asks to refresh after a write."},
}

func setupRows() []httpwire.Endpoint {
	return []httpwire.Endpoint{
		{
			Name: "readiness.get", Method: http.MethodGet, Path: "/readiness", Access: Right(access.RightView), Changes: []string{ListSetup, ListStatus}, Response: reflect.TypeFor[ReadinessDoc](),
			Summary: "What is still missing", Description: "Says of each part of the setup, in the order they are needed, whether it is there and works: the languages, a media source, a folder of it in which subflux can save, a subtitle site, and the address subflux is reached by. Without a source nothing is read, and without languages only the titles that have languages of their own are searched. Without a site you can still upload subtitles, and without an address subflux is reached by its number alone, with no passkeys and no single sign-on.",
		},
		{
			Name: "reach.exposure", Method: http.MethodGet, Path: "/reach/exposure", Access: Right(access.RightConnections), Response: reflect.TypeFor[ExposureDoc](),
			Summary: "Whether strangers reach subflux unprotected", Description: "Why requests from public addresses count as a danger, and since when: they came over plain HTTP, or through a proxy nobody has listed as trusted. No reason means that none was seen.",
		},
	}
}

func libraryRows() []httpwire.Endpoint {
	return []httpwire.Endpoint{
		{
			Name: "library.roots", Method: http.MethodGet, Path: "/library/roots", Access: Right(access.RightView), Changes: []string{ListLibrary, ListSetup, ListHistory}, List: true, Searches: titleFields,
			Query: reflect.TypeFor[RootsQuery](), Response: reflect.TypeFor[RootPage](), Owners: storeOwners(),
			Summary: "Find library roots", Description: "Series and movies by title, one page per call. Every condition narrows the list: kind is episode or movie; status is missing, substitute or locked, in target when that is given, else in any wanted language. sort=missing is by how many subtitles a title lacks, so sort=-missing lists those that lack most first. sort=first_shown is by the day a series was first shown or a movie came out in cinemas, online or on disc, and by the year where the source knows no day, so sort=-first_shown lists the newest first. A title whose place in that order changes between two pages can be left out or come twice. With counts=true, missing_subtitles is how many subtitles lack in all the titles these conditions leave.",
		},
		{
			Name: "library.root.get", Method: http.MethodGet, Path: "/library/roots/{root}", Access: Right(access.RightView), Changes: []string{ListLibrary, ListSetup, ListHistory},
			Params: reflect.TypeFor[RootParams](), Response: reflect.TypeFor[RootDoc](), Codes: []errcode.Code{rootUnknown}, Owners: storeOwners(),
			Summary: "One library root", Description: "A series or movie by key, as library.roots lists it.",
		},
		{
			Name: "library.set_languages", Method: http.MethodPost, Path: "/library/roots/{root}/set-languages", Access: Right(access.RightSettings),
			Params: reflect.TypeFor[RootParams](), Request: reflect.TypeFor[TitleLanguagesRequest](), Response: reflect.TypeFor[RootDoc](),
			Codes: []errcode.Code{httpwire.CodeInvalidBody, rootUnknown}, Owners: storeOwners(),
			Summary: "Give a title its own languages", Description: "The series or movie wants these subtitle languages alone, whatever the rules in settings.languages say of it, and an empty list wants none. Its videos are searched for them at once. The choice stays with the title when its number changes, and while no source lists it. own_languages of the title shows it.",
		},
		{
			Name: "library.reset_languages", Method: http.MethodPost, Path: "/library/roots/{root}/reset-languages", Access: Right(access.RightSettings),
			Params: reflect.TypeFor[RootParams](), Codes: []errcode.Code{rootUnknown}, Owners: storeOwners(),
			Summary: "Give a title back to the rules", Description: "The rules in settings.languages decide again which subtitle languages the title wants. The subtitles that are there stay.",
		},
		{
			Name: "library.take_again", Method: http.MethodPost, Path: "/library/items/{key}/never-again/{id}/take-again", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[BarredParams](), Owners: storeOwners(),
			Summary: "Let a search take a subtitle again", Description: "Takes back one bar of files.never_again. The id is that of an entry of never_again in library.item.get. The item is searched at once.",
		},
		{
			Name: "library.poster", Method: http.MethodGet, Path: "/library/roots/{root}/poster", Access: Right(access.RightView), Kind: httpwire.Raw, Conditional: true,
			ContentTypes: []string{"image/jpeg", "image/png", "image/gif", "image/webp"},
			Params:       reflect.TypeFor[RootParams](), Query: reflect.TypeFor[PosterQuery](), Codes: []errcode.Code{rootUnknown, "image_not_found", "image_unavailable"}, Owners: storeOwners(),
			Summary: "A root's poster", Description: "The picture its media source has of a series or movie: the upright one, or with wide the one for a background. subflux keeps a copy and looks for a newer one after a week. An unchanged picture is not sent again to who sends the ETag of the last answer as If-None-Match.",
		},
		{
			Name: "library.items", Method: http.MethodGet, Path: "/library/roots/{root}/items", Access: Right(access.RightView), Changes: []string{ListLibrary, ListSetup, ListHistory}, List: true,
			Params: reflect.TypeFor[RootParams](), Query: reflect.TypeFor[ItemsQuery](), Response: reflect.TypeFor[httpwire.List[ItemRowDoc]](),
			Codes: []errcode.Code{rootUnknown}, Owners: storeOwners(),
			Summary: "List a root's items", Description: "The episodes or the movie of one root, or of one season of it, with coverage per configured target, one page per call.",
		},
		{
			Name: "library.files", Method: http.MethodGet, Path: "/library/roots/{root}/files", Access: Right(access.RightView), Changes: []string{ListLibrary, ListSetup, ListHistory}, List: true,
			Params: reflect.TypeFor[RootParams](), Query: reflect.TypeFor[ItemsQuery](), Response: reflect.TypeFor[httpwire.List[ItemFilesDoc]](),
			Codes: []errcode.Code{rootUnknown}, Owners: slices.Concat(storeOwners(), writeOwners()),
			Summary: "List a root's subtitle files", Description: "The subtitle files beside each video of one root, or of one season of it, and the tracks inside it, as library.item.get lists them, one page of videos per call. It reads the folders, so a page takes longer than one of library.items. When the files of a video cannot be read, unread says why and the rest is answered.",
		},
		{
			Name: "library.lacking", Method: http.MethodGet, Path: "/library/roots/{root}/lacking", Access: Right(access.RightView), Changes: []string{ListLibrary, ListSetup, ListHistory},
			Params: reflect.TypeFor[RootParams](), Query: reflect.TypeFor[SeasonQuery](), Response: reflect.TypeFor[LackingDoc](), Codes: []errcode.Code{rootUnknown}, Owners: storeOwners(),
			Summary: "Count the videos a search would ask for", Description: "How many videos of this root, or of one season of it, lack a subtitle that no person has locked: those that library.search searches.",
		},
		jobStart(&httpwire.Endpoint{
			Name: "library.search", Path: "/library/roots/{root}/search", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[RootParams](), Query: reflect.TypeFor[SeasonQuery](), Codes: []errcode.Code{rootUnknown, notConfigured}, Owners: slices.Concat(storeOwners(), searchOwners()),
			Summary: "Search a season's or a title's missing subtitles now", Description: "Starts one job that searches every video of this root, or of one season of it, that lacks a subtitle, one after the other. It goes on without a page, jobs.cancel stops it, and done and total say how far it is. library.lacking counts the videos before. A site may have a daily limit, which a long series can use up. When nothing is missing, the job ends at once.",
		}),
		{
			Name: "library.item.get", Method: http.MethodGet, Path: "/library/items/{key}", Access: Right(access.RightView), Changes: []string{ListLibrary, ListSetup, ListHistory},
			Params: reflect.TypeFor[ItemParams](), Query: reflect.TypeFor[ItemQuery](), Response: reflect.TypeFor[ItemDoc](),
			Codes:   []errcode.Code{"item_unknown", noInstance},
			Owners:  slices.Concat(storeOwners(), writeOwners()),
			Summary: "One item with its files", Description: "The root, the item, its languages, every subtitle file with provenance, timing, lock and If-Match version, and the embedded tracks. An item in several files answers one of them, the first unless instance names another, and lists them all. Before there is a source that can be read, the files and tracks are null. When the files cannot be read, unread says why and the rest is answered. waits names each site that had nothing the last time and from when on a search by itself asks it again; a search by hand asks it at any time.",
		},
		{
			Name: "library.unidentified", Method: http.MethodGet, Path: "/library/unidentified", Access: Right(access.RightView), Changes: []string{ListLibrary, ListSetup, ListHistory}, List: true,
			Query: reflect.TypeFor[ListQuery](), Response: reflect.TypeFor[httpwire.List[UnidentifiedDoc]](), Owners: storeOwners(),
			Summary: "List unidentified items", Description: "Items a source reports without an external id, which no search can serve, one page per call.",
		},
		jobStart(&httpwire.Endpoint{
			Name: "library.rescan", Path: "/library/roots/{root}/rescan", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[RootParams](), Query: reflect.TypeFor[RescanQuery](),
			Codes:   slices.Concat([]errcode.Code{rootUnknown, "source_ambiguous", notConfigured}, scanSourceCodes),
			Owners:  slices.Concat(storeOwners(), scanOwners()),
			Summary: "Refetch this root from its source", Description: "Starts a scan job for this root. What its videos lack is searched after that, as for a download the source has just told of. A root with one owning source needs no source parameter; one owned by several needs source, else 409 source_ambiguous lists them in its detail.",
		}),
		{
			Name: "instances.labels", Method: http.MethodGet, Path: "/instances/{instance}/labels", Access: Right(access.RightView),
			Params: reflect.TypeFor[InstanceParams](), Response: reflect.TypeFor[LabelsDoc](), Codes: []errcode.Code{noInstance, notConfigured}, Owners: storeOwners(),
			Summary: "How the media servers label a video's subtitles", Description: "Asks every configured media server which subtitles it lists beside this video and under which names. A server has 5 seconds, and one that fails answers its error beside the others' labels.",
		},
		{
			Name: "instances.notify", Method: http.MethodPost, Path: "/instances/{instance}/notify", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[InstanceParams](), Codes: []errcode.Code{noInstance}, Owners: storeOwners(),
			Summary: "Tell the media servers again", Description: "Tells each media server and the source of this video once more that its subtitles changed, as every write does: for a server that still shows the old ones, that failed for this video too often, or that was down when subflux restarted. It answers before they are asked. A server that does not answer is asked again until it is back, unless subflux restarts before; media_servers.list and sources.list say what is wrong with one.",
		},
		{
			Name: "instances.set_lock", Method: http.MethodPost, Path: "/instances/{instance}/locks/{target}/{variant}/set-lock", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[LockParams](), Request: reflect.TypeFor[LockRequest](), Codes: []errcode.Code{noInstance, notConfigured}, Owners: storeOwners(),
			Summary: "Lock or unlock a target", Description: "Sets the manual lock on one target and variant of every item of a video file at once; a locked target is never searched or replaced. Setting the same value twice changes nothing.",
		},
		{
			Name: "releases.compare", Method: http.MethodGet, Path: "/releases/compare", Access: Right(access.RightView),
			Query: reflect.TypeFor[CompareQuery](), Response: reflect.TypeFor[CompareDoc](),
			Summary: "Compare two release names", Description: "How well a subtitle's release name fits a video's, as a search grades it, with each fact it goes by. It asks no site and needs no video. A search can know more than the names: a file hash that matches makes any of them exact, and the frame rate counts when a site gives it.",
		},
		{
			Name: "history.list", Method: http.MethodGet, Path: "/history", Access: Right(access.RightView), Changes: []string{ListHistory, ListLibrary}, List: true, Searches: historyFields,
			Query: reflect.TypeFor[HistoryQuery](), Response: reflect.TypeFor[httpwire.List[HistoryDoc]](), Owners: storeOwners(),
			Summary: "Download history", Description: "Delivery and refusal attempts, newest first, for the whole library, one root or one item, one page per call. Every further condition narrows the list: kind is episode or movie; target is a language, site a subtitle site; round one of rounds.list; result, once or more often, is delivered, refused or retimed, or of what was delivered added where there was none or replaced; season is one season, best with root. total counts what the conditions leave. An item of another root than the one named has no rows, and a title that no source lists any more is found by its release alone.",
		},
		jobStart(&httpwire.Endpoint{
			Name: "history.fetch_again", Path: "/history/{try}/fetch-again", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[TryParams](), Codes: []errcode.Code{notConfigured}, Owners: searchOwners(),
			Summary: "Fetch a subtitle of the history again", Description: "Starts a download job for the subtitle that this line of the history brought, also when a better one has taken its place since: a line that replaced one names it in replaced_id. Its site sends it once more, which costs one of the downloads it gives in a day, unless subflux still has the file from a moment ago. It is saved as a pick of yours that stays, beside the one that is there, and timed anew. When the site has it no more, the job fails and nothing changes.",
		}),
		{
			Name: "history.days", Method: http.MethodGet, Path: "/history/days", Access: Right(access.RightView), Changes: []string{ListHistory}, Searches: historyFields,
			Query: reflect.TypeFor[HistoryDaysQuery](), Response: reflect.TypeFor[HistoryDaysDoc](), Owners: storeOwners(),
			Summary: "Download history by day", Description: "How many subtitles were added where there was none, replaced by a better one, refused, or had their time corrected, on each of the last days and from each site. The conditions are those of history.list. days is 30 without it. A day begins at midnight in subflux's own time zone, and today is the last one.",
		},
		{
			Name: "searches.get", Method: http.MethodGet, Path: "/searches", Access: Right(access.RightView), Changes: []string{ListSearches, ListLibrary, ListSetup},
			Response: reflect.TypeFor[SearchesDoc](), Owners: storeOwners(),
			Summary: "The searches from the line", Description: "What is searched now, with the sites that are asked for it, what comes next, how many videos are left, and the rounds they belong to. It holds what subflux searches by itself and what people asked for; a manual search and a download are jobs alone.",
		},
		{
			Name: "searches.pause", Method: http.MethodPost, Path: "/searches/pause", Access: Right(access.RightSettings), Owners: storeOwners(),
			Summary: "Halt the searches", Description: "subflux searches nothing by itself any more until searches.resume, also after a restart. What is being searched ends first. A search that a person starts runs all the same. What comes by itself waits, a new download first of all, and so does what library.rescan or other languages for a title bring. The sources are still read. searches_paused stands in status.get once it has lasted for a day.",
		},
		{
			Name: "searches.resume", Method: http.MethodPost, Path: "/searches/resume", Access: Right(access.RightSettings), Owners: storeOwners(),
			Summary: "Let the searches go on", Description: "Ends searches.pause.",
		},
		{
			Name: "rounds.list", Method: http.MethodGet, Path: "/rounds", Access: Right(access.RightView), Changes: []string{ListSearches, ListHistory, ListLibrary, ListSetup}, List: true,
			Query: reflect.TypeFor[ListQuery](), Response: reflect.TypeFor[httpwire.List[RoundDoc]](), Owners: storeOwners(),
			Summary: "List the rounds of searches", Description: "A round is the searches that one full scan of one source brought, the newest first, with what came of them. Settings that have everything searched anew, such as a new site, make one for each source too. A video whose search a person starts leaves its round. history.list with round lists the tries of one.",
		},
		{
			Name: "rounds.drop", Method: http.MethodPost, Path: "/rounds/{round}/drop", Access: Right(access.RightSettings),
			Params: reflect.TypeFor[RoundParams](), Owners: storeOwners(),
			Summary: "Drop the rest of a round", Description: "Takes the videos of the round that are not searched yet out of the line. The next full scan brings them again. Sent once more it does nothing.",
		},
	}
}

func fileRows() []httpwire.Endpoint {
	return []httpwire.Endpoint{
		jobStart(&httpwire.Endpoint{
			Name: "instances.search", Path: "/instances/{instance}/search", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[InstanceParams](), Codes: []errcode.Code{notConfigured}, Owners: searchOwners(),
			Summary: "Search this video's missing subtitles now", Description: "Starts a search job for every configured target this video lacks.",
		}),
		{
			Name: "instances.candidates", Method: http.MethodPost, Path: "/instances/{instance}/candidates", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[InstanceParams](), Request: reflect.TypeFor[CandidatesRequest](), Response: reflect.TypeFor[CandidateList](),
			Codes: []errcode.Code{notConfigured}, Owners: searchOwners(),
			Summary: "Manual search for one target", Description: "Asks the subtitle sites for one target and answers up to 50 ranked candidates, each with a handle that candidates.download takes within 15 minutes. A POST because it counts against the daily limits of the sites.",
		},
		{
			Name: "instances.preview", Method: http.MethodGet, Path: "/instances/{instance}/preview", Access: Right(accounts.RightWatch), Kind: httpwire.Raw, ContentTypes: []string{"video/mp4"},
			Params: reflect.TypeFor[InstanceParams](), Query: reflect.TypeFor[PreviewQuery](),
			Codes: []errcode.Code{noInstance, "preview_replaced", "video_unreadable", notConfigured}, Owners: syncOwners(),
			Summary: "Video preview", Description: "Ten minutes of the video as fragmented MP4 from from_ms, its timestamps starting at 0; ask again with a later from_ms for what follows. For the timing editor: send the same from_ms to files.render. Each user streams one preview at a time: opening another ends the previous one. A stream not read for 30 s ends: reopen it at the playback position.",
		},
		{
			Name: "instances.speech", Method: http.MethodGet, Path: "/instances/{instance}/speech", Access: Right(accounts.RightWatch),
			Params: reflect.TypeFor[InstanceParams](), Query: reflect.TypeFor[SpeechQuery](), Response: reflect.TypeFor[SpeechDoc](),
			Codes: []errcode.Code{noInstance}, Owners: syncOwners(),
			Summary: "When somebody speaks", Description: "Listens to a piece of the video's first audio track, two minutes at most, and answers each stretch in which somebody speaks. For the timing editor, which draws it beside the lines of files.render. It takes some seconds for a large film on a slow disk, and nothing of it is kept.",
		},
		jobStart(&httpwire.Endpoint{
			Name: "candidates.download", Path: "/candidates/download", Access: Right(accounts.RightGetSubtitles),
			Request: reflect.TypeFor[DownloadRequest](), Codes: []errcode.Code{notConfigured}, Owners: searchOwners(),
			Summary: "Download a candidate", Description: "Starts a download job for a handle from instances.candidates; a handle starts one download. What you pick is saved also when the timing check calls it another cut of the video; its verdict is then different_cut. It stays until you say otherwise: its language and variant are locked. With keep_looking it counts as found by subflux itself: it takes the place of the automatic file, has to pass the checks of a scan, and is replaced once a better one is there. That is for a candidate with automatic true whose language is not locked. A resend with the same Idempotency-Key and body answers the same job.",
		}),
		jobStart(&httpwire.Endpoint{
			Name: "files.upload", Path: "/instances/{instance}/files/upload", Access: Right(accounts.RightGetSubtitles), MaxBody: uploadBody,
			Params: reflect.TypeFor[InstanceParams](), Request: reflect.TypeFor[UploadRequest](), Codes: []errcode.Code{notConfigured}, Owners: searchOwners(),
			Summary: "Upload a subtitle", Description: "Starts a download job that delivers a subtitle file or archive you send for one item, target and variant, through the archive caps, parsing and the timing match, numbered and pinned, labelled Uploaded by you. It is saved also when the timing check calls it another cut of the video; its verdict is then different_cut. bytes is the file in base64, at most 10,000,000 bytes decoded; the body is at most 13,398,872 bytes. A resend with the same Idempotency-Key and body answers the same job.",
		}),
		{
			Name: "files.get", Method: http.MethodGet, Path: "/instances/{instance}/files/{name}", Access: Right(access.RightView), Changes: []string{ListLibrary, ListSetup, ListHistory},
			Params: reflect.TypeFor[FileParams](), Response: reflect.TypeFor[FileDoc](), Codes: []errcode.Code{fileMissing}, Owners: writeOwners(),
			Summary: "One subtitle file", Description: "A file beside a video as library.item.get lists it, with the version a change of it sends as If-Match.",
		},
		{
			Name: "files.content", Method: http.MethodGet, Path: "/instances/{instance}/files/{name}/content", Access: Right(access.RightView), Kind: httpwire.Raw,
			ContentTypes: []string{"application/octet-stream"},
			Params:       reflect.TypeFor[FileParams](), Codes: []errcode.Code{fileMissing, fileUnreadable}, Owners: writeOwners(),
			Summary: "A subtitle file itself", Description: "The file byte for byte as it lies beside the video, to be saved under its name. files.render has the same subtitle in a form that a video in a browser can show.",
		},
		{
			Name: "files.timing.save", Method: http.MethodPut, Path: "/instances/{instance}/files/{name}/timing", Access: Right(accounts.RightGetSubtitles), IfMatch: true, MaxBody: timingBody,
			Params: reflect.TypeFor[FileParams](), Request: reflect.TypeFor[TimingRequest](), Response: reflect.TypeFor[FileDoc](),
			Codes: []errcode.Code{fileMissing, fileUnreadable}, Owners: writeOwners(),
			Summary: "Save a file's timing", Description: "Moves the cues of one subtitle file as you say, sending the file's version as If-Match. The original cues are kept, so a later timing starts from them and identity brings them back. A file subflux did not download becomes one it manages. The body is at most 256 KiB.",
		},
		{
			Name: "files.render", Method: http.MethodPost, Path: "/instances/{instance}/files/{name}/render", Access: Right(access.RightView), MaxBody: timingBody,
			Params: reflect.TypeFor[FileParams](), Request: reflect.TypeFor[RenderRequest](), Response: reflect.TypeFor[RenderDoc](),
			Codes: []errcode.Code{fileMissing, fileUnreadable}, Owners: writeOwners(),
			Summary: "Preview a timing as WebVTT", Description: "The file's cues under a proposed timing, as WebVTT for the 10-minute preview window starting at from_ms, shifted so the window starts at 0; send the from_ms of the instances.preview stream it overlays. Writes nothing. A POST because a piecewise timing does not fit a URL. The body is at most 256 KiB.",
		},
		jobStart(&httpwire.Endpoint{
			Name: "files.sync", Path: "/instances/{instance}/files/{name}/sync", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[FileParams](), Request: reflect.TypeFor[SyncRequest](), Codes: []errcode.Code{notConfigured, fileMissing, fileUnreadable}, Owners: syncOwners(),
			Summary: "Propose a sync", Description: "Starts, or returns, a sync job that tries to find a timing for the file and leaves the subtitle file untouched; jobs.proposal reads the result it retains.",
		}),
		{
			Name: "files.delete", Method: http.MethodDelete, Path: "/instances/{instance}/files/{name}", Access: Right(accounts.RightDeleteSubtitles), IfMatch: true, Gone: fileMissing,
			Params: reflect.TypeFor[FileParams](),
			Codes:  []errcode.Code{fileMissing, fileUnreadable}, Owners: writeOwners(),
			Summary: "Delete a subtitle file", Description: "Removes the file while the version sent as If-Match still names it, else 412 stale_version. A VobSub .sub is listed but never deleted (422 format_unsupported), since its .idx would be orphaned. A retry after a lost success answers 404 file_missing.",
		},
		{
			Name: "files.delete_many", Method: http.MethodPost, Path: "/files/delete-many", Access: Right(accounts.RightDeleteSubtitles), MaxBody: documentBody,
			Request: reflect.TypeFor[DeleteFilesRequest](), Response: reflect.TypeFor[DeletedFilesDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody}, Owners: writeOwners(),
			Summary: "Delete up to 500 subtitle files", Description: "Deletes each listed file whose tag is still the version its caller saw, and says of each in its order what happened: no error for a deleted one, else the code and the message files.delete refuses it with, such as stale_version or file_missing, or internal_error when something went wrong that the log names. One that is refused stops no other.",
		},
		{
			Name: "files.correct_name", Method: http.MethodPost, Path: "/instances/{instance}/files/{name}/correct-name", Access: Right(accounts.RightGetSubtitles), IfMatch: true,
			Params: reflect.TypeFor[FileParams](), Response: reflect.TypeFor[FileDoc](), Codes: []errcode.Code{fileMissing, fileUnreadable}, Owners: writeOwners(),
			Summary: "Correct a file's name", Description: "Some programs write a language in a way that a media server reads as another one or as none, such as pob for Brazilian Portuguese. This gives the file the name in its better_name, such as Movie.pt-BR.srt for Movie.pob.srt, and changes nothing in it. It never replaces another file: 409 name_taken, or rename_unsafe on a share that cannot promise that. A file without a better_name answers 409 name_fine. The program that wrote the file may not find it under the new name and fetch it again.",
		},
		{
			Name: "files.choose", Method: http.MethodPost, Path: "/instances/{instance}/files/{name}/choose", Access: Right(accounts.RightGetSubtitles), IfMatch: true,
			Params: reflect.TypeFor[FileParams](), Request: reflect.TypeFor[ChooseFileRequest](), Codes: []errcode.Code{fileMissing, httpwire.CodeInvalidBody}, Owners: writeOwners(),
			Summary: "Say which file is subflux's own", Description: "When somebody renames a subtitle that subflux wrote and copies it too, subflux cannot tell which file is its own. It then looks after none of them: library.item.get lists the subtitle in unclear, under its last name, with the files that hold its text in could_be. This call says which one it is, with that last name in the path and its version as If-Match: file names one of could_be, which subflux keeps in time and replaces by a better one from then on. none says that all of them are yours, and subflux leaves them alone. No file changes. One that is not in unclear any more answers 404 file_missing.",
		},
		{
			Name: "files.never_again", Method: http.MethodPost, Path: "/instances/{instance}/files/{name}/never-again", Access: Right(accounts.RightDeleteSubtitles), IfMatch: true,
			Params: reflect.TypeFor[FileParams](), Codes: []errcode.Code{fileMissing, fileUnreadable}, Owners: append(writeOwners(), storeOwners()...),
			Summary: "Delete a file for good", Description: "Deletes a subtitle that subflux fetched from a site, as files.delete does, and has no search take it again for the episodes or the movie in this video. subflux looks for another one at once. The bar stays when the video is replaced. A person can still pick the subtitle from the candidates, where why_not says never_again. library.item.get lists the bars in never_again, and library.take_again takes one back.",
		},
		jobStart(&httpwire.Endpoint{
			Name: "files.resync", Path: "/files/resync", Access: Right(accounts.RightGetSubtitles), MaxBody: documentBody,
			Request: reflect.TypeFor[ResyncRequest](), Codes: []errcode.Code{httpwire.CodeInvalidBody, notConfigured}, Owners: syncOwners(),
			Summary: "Sync up to 500 files", Description: "Starts one job that syncs each listed file and writes only verified results. A file that changed since is left alone. After a restart of subflux, or once a media folder that was away is back, a new job goes on with the files left: the first one ends interrupted, and the new one has its id as scope. More than 500 files is invalid_body with field code range at items. The body is at most 1 MiB, which holds 500 files with 255-byte names however the client escapes them.",
		}),
	}
}

func jobRows() []httpwire.Endpoint {
	return []httpwire.Endpoint{
		{
			Name: "status.get", Method: http.MethodGet, Path: "/status", Access: Right(access.RightView), Changes: []string{ListStatus}, Response: reflect.TypeFor[StatusDoc](),
			Summary: "Jobs, conditions and sites", Description: "The newest 50 jobs, newest started first, with the count of all that have not ended, the active conditions and each site's health, at the boot id and seq they were read at.",
		},
		{
			Name: "status.codes.all", Method: http.MethodGet, Path: "/status/codes/all", Access: Right(access.RightView), Response: reflect.TypeFor[health.Codes](),
			Summary: "Condition codes", Description: "Every condition code status.get may name, with its subject, level, urgency, facts and meaning, so a client meeting a code it does not know still learns how to rank and show it.",
		},
		{
			Name: "jobs.list", Method: http.MethodGet, Path: "/jobs", Access: Right(access.RightView), Changes: []string{ListStatus}, List: true,
			Query: reflect.TypeFor[JobsQuery](), Response: reflect.TypeFor[JobPage](),
			Summary: "List unfinished jobs", Description: "Every unfinished job, or those of each kind named, newest started first, a page at a time, at the published boot id and seq; status.get's unfinished counts them. A job that ends between pages drops out without shifting the rest; when nothing is left after a cursor, it answers the last page again.",
		},
		{
			Name: "jobs.get", Method: http.MethodGet, Path: "/jobs/{id}", Access: Right(access.RightView), Changes: []string{ListStatus},
			Params: reflect.TypeFor[JobParams](), Response: reflect.TypeFor[JobDoc](), Owners: statusOwners(),
			Summary: "One job", Description: "A job's state, progress and outcome, live or from its record, kept as ended_jobs.list says.",
		},
		{
			Name: "ended_jobs.list", Method: http.MethodGet, Path: "/ended-jobs", Access: Right(access.RightView), Changes: []string{ListStatus}, List: true,
			Query: reflect.TypeFor[EndedJobsQuery](), Response: reflect.TypeFor[httpwire.List[JobDoc]](), Owners: storeOwners(),
			Summary: "List ended jobs", Description: "The jobs that have ended, the last one first: each with its cause where it failed. kind, once or more often, source and outcome narrow the list, so kind=scan with a source are the last scans of that source. A job is kept for 30 days, and at most the last 1,000 of each person and of subflux itself, and 10,000 of all people together.",
		},
		{
			Name: "jobs.files", Method: http.MethodGet, Path: "/jobs/{id}/files", Access: Right(access.RightView), Changes: []string{ListStatus},
			Params: reflect.TypeFor[JobParams](), Response: reflect.TypeFor[JobFilesDoc](), Owners: slices.Concat(statusOwners(), storeOwners()),
			Summary: "The files of a sync of many", Description: "What a files.resync job did with each of its files, in their order, while it runs and for as long as its record is kept, though a backup does not have it: synced with the offset it moved the subtitle by, unverified with the offset it did not trust, stopped, waiting, continued when a new job has gone on with it, or the code of what went wrong. Any other job has no files.",
		},
		{
			Name: "jobs.proposal", Method: http.MethodGet, Path: "/jobs/{id}/proposal", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[JobParams](), Response: reflect.TypeFor[ProposalDoc](), Codes: []errcode.Code{"proposal_unknown"}, Owners: statusOwners(),
			Summary: "A sync job's proposal", Description: "The timing and outcome a finished files.sync job proposes, for its starter, kept 15 minutes.",
		},
		{
			Name: "jobs.apply_proposal", Method: http.MethodPost, Path: "/jobs/{id}/apply-proposal", Access: Right(accounts.RightGetSubtitles), IfMatch: true,
			Params: reflect.TypeFor[JobParams](), Response: reflect.TypeFor[FileDoc](), Codes: []errcode.Code{"proposal_unknown"}, Owners: writeOwners(),
			Summary: "Take a sync job's proposal", Description: "Writes the timing jobs.proposal shows into its file, for the job's starter, sending the version it shows as If-Match, while the file and its video are the ones the job looked at, else 412 stale_version. A retry after a lost success answers 412 too: reload the item.",
		},
		{
			Name: "jobs.cancel", Method: http.MethodPost, Path: "/jobs/{id}/cancel", Access: Right(accounts.RightGetSubtitles),
			Params: reflect.TypeFor[JobParams](), Response: reflect.TypeFor[JobDoc](), Owners: []*httpwire.Owner{status.Owner, status.CancelOwner},
			Summary: "Cancel a job", Description: "Asks a running job to stop; its starter or an admin may. Answers 200 with the job; status.get reports when it is Done.",
		},
	}
}

func configRows() []httpwire.Endpoint {
	return []httpwire.Endpoint{
		{
			Name: "languages.get", Method: http.MethodGet, Path: "/languages", Access: Right(access.RightView), Changes: []string{ListSetup}, Response: reflect.TypeFor[LanguagesDoc](),
			Summary: "Configured languages", Description: "The targets with their variants and English names, and the close-variety switch.",
		},
		{
			Name: "sources.list", Method: http.MethodGet, Path: "/sources", Access: Right(access.RightView), Changes: []string{ListSetup, ListStatus}, List: true,
			Query: reflect.TypeFor[ListQuery](), Response: reflect.TypeFor[httpwire.List[SourceDoc]](), Owners: connectionOwners(),
			Summary: "Media sources", Description: "Each configured source with its type, what it can do for each kind of title, and its condition if it has one. A source nobody has asked yet, or one that is switched off, has probed false and no kinds.",
		},
		{
			Name: "sources.root_folders", Method: http.MethodGet, Path: "/sources/{source}/root-folders", Access: Right(access.RightConnections),
			Params: reflect.TypeFor[SourceParams](), Response: reflect.TypeFor[RootFoldersDoc](), Codes: sourceCodes,
			Summary: "A source's root folders", Description: "The folders the source keeps its titles in, what each is called here, and whether it is there and takes a file, for its path mappings. Nothing is written to find that out. A source that is switched off, or was added a moment ago and is not read yet, answers source_unknown.",
		},
		jobStart(&httpwire.Endpoint{
			Name: "sources.scan", Path: "/sources/{source}/scan", Access: Right(access.RightSettings),
			Params: reflect.TypeFor[SourceParams](), Codes: slices.Concat([]errcode.Code{notConfigured}, scanSourceCodes), Owners: scanOwners(),
			Summary: "Scan a source", Description: "Starts a full scan job of one source. Its videos are then looked at one after the other, and what they lack is searched.",
		}),
		{
			Name: "media_servers.list", Method: http.MethodGet, Path: "/media-servers", Access: Right(access.RightView), Changes: []string{ListSetup, ListStatus}, List: true,
			Query: reflect.TypeFor[ListQuery](), Response: reflect.TypeFor[httpwire.List[MediaServerDoc]](), Owners: connectionOwners(),
			Summary: "Media servers", Description: "Each configured media server with its type and its media_server condition.",
		},
	}
}
