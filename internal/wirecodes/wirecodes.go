// Package wirecodes holds subflux's one error catalog: every code any of its
// listeners answers, httpwire's, httpserver's and access's included. It imports no
// subflux package, so the host policy and the app's listeners reach
// it without importing internal/wirespec, which imports them.
package wirecodes

import (
	"net/http"
	"reflect"
	"time"

	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpserver/v3/imagecache"
	"github.com/cplieger/go/httpwire"
)

// AllowedHostsSetting names the setting both listeners' host policies parse,
// which host_not_allowed's remediation names.
const AllowedHostsSetting = "reach.names"

// Catalog is the catalog every listener and the API answer through.
var Catalog = mustCatalog()

// Refuse writes the refusals of what stands in front of the API, and of the
// ops listener.
func Refuse() httpserver.ErrorResponder { return httpwire.ListenerResponder(Catalog) }

func refused(status int, remediation string) httpwire.Spec {
	return httpwire.Spec{Status: status, Remediation: remediation, NoEffect: true}
}

// SourceChoice is source_ambiguous's detail: the sources to choose from.
type SourceChoice struct {
	Sources []string `json:"sources"`
}

// full is a refusal at a bound, with the wait after which some of it is likely free.
func full(wait time.Duration, remediation string) httpwire.Spec {
	return passing(http.StatusTooManyRequests, wait, remediation)
}

// passing is a refusal that ends by itself, likely within wait. The same call
// may then be sent again under its key.
func passing(status int, wait time.Duration, remediation string) httpwire.Spec {
	s := refused(status, remediation)
	s.RetryAfter = wait
	return s
}

// jobUnrecordedDelay is job_unrecorded's Retry-After: a short pause before
// retrying a job record the store failed to write.
const jobUnrecordedDelay = 5 * time.Second

// codes are subflux's own codes; httpwire.NewCatalog holds the rest.
var codes = map[errcode.Code]httpwire.Spec{
	"not_configured": refused(http.StatusServiceUnavailable, "Finish setup in Settings, then retry."),
	// Jobs.
	"job_unrecorded": {
		Status: http.StatusServiceUnavailable, NoEffect: true, RetryAfter: jobUnrecordedDelay,
		Remediation: "Retry after the Retry-After delay; the job record could not be stored, so nothing started.",
	},
	"job_capacity":        full(30*time.Second, "Wait for running jobs to finish: every stored job record in your bound is unfinished."),
	"job_unknown":         refused(http.StatusNotFound, "List jobs at /api/jobs and /api/ended-jobs; a job is kept for 30 days after it ends, or until you have 1,000 newer ones."),
	"job_not_cancellable": refused(http.StatusConflict, "The job has ended or cannot stop; read its outcome instead."),
	"job_not_owned":       refused(http.StatusForbidden, "Only the job's starter or an admin can cancel it."),
	// Library and files.
	"root_unknown":           refused(http.StatusNotFound, "List roots at /api/library/roots."),
	"item_unknown":           refused(http.StatusNotFound, "List a root's items at /api/library/roots/{root}/items."),
	"instance_unknown":       refused(http.StatusNotFound, "Read the item document for its current instance id."),
	"write_pending":          passing(http.StatusServiceUnavailable, 5*time.Second, "Retry in a few seconds; a write to this file is finishing."),
	"media_root_unavailable": passing(http.StatusServiceUnavailable, time.Minute, "Retry once the media root is mounted again; the media_root condition names it."),
	"video_gone":             refused(http.StatusConflict, "Rescan the title: its source still lists a video that is no longer there."),
	"video_unreadable":       refused(http.StatusUnprocessableEntity, "Check that the video plays: ffmpeg could not read it."),
	"file_missing":           refused(http.StatusNotFound, "List the item again: no subtitle of this name lies beside the video."),
	"file_unreadable":        refused(http.StatusUnprocessableEntity, "Give subflux the right to read the file, or make it smaller than 16 MiB."),
	"media_denied":           refused(http.StatusConflict, "Give the user subflux runs as the right to read and write the media folder, then retry."),
	"outside_root":           refused(http.StatusUnprocessableEntity, "Map the video's folder into a media root in the source's path mappings."),
	"not_lockable":           refused(http.StatusConflict, "Lock a configured target and variant that a file of this item serves."),
	"name_taken":             refused(http.StatusConflict, "Look at both files and delete the one you do not want: another file has the better name already."),
	"name_fine":              refused(http.StatusConflict, "Nothing to do: every media server reads this name."),
	"rename_unsafe":          refused(http.StatusConflict, "Rename the file yourself: this share cannot do it without the danger of replacing another file."),
	"not_barred":             refused(http.StatusNotFound, "Read the item document: never_again lists what is barred and its ids."),
	"not_fetched":            refused(http.StatusConflict, "Delete the file instead: subflux did not fetch it from a site, so there is nothing to bar."),
	"timing_invalid":         refused(http.StatusBadRequest, "Keep offsets within six hours, scale within 0.9 to 1.1, and segments contiguous from 0."),
	"format_unsupported":     refused(http.StatusUnprocessableEntity, "subflux reads SRT, ASS, SSA and WebVTT only."),
	"proposal_unknown":       refused(http.StatusNotFound, "Propose the sync again: a proposal is kept 15 minutes after its job ends, for its starter."),
	"sync_capacity":          full(30*time.Second, "Wait for queued sync jobs to finish, then retry."),
	"preview_capacity":       full(5*time.Second, "Close another preview, then retry."),
	"preview_range":          refused(http.StatusBadRequest, "Seek within 0 to 24 hours."),
	"preview_replaced":       refused(http.StatusConflict, "Nothing to do: a newer preview from the same user replaced this one."),
	// Search.
	"target_unconfigured": refused(http.StatusUnprocessableEntity, "Pick a target listed at /api/languages."),
	"variant_unserved":    refused(http.StatusUnprocessableEntity, "Pick a variant the target lists and the candidate's flags serve."),
	"not_automatic":       refused(http.StatusUnprocessableEntity, "Take it to stay, without keep_looking: subflux would not take this subtitle by itself, or its language is locked."),
	"candidate_unknown":   refused(http.StatusNotFound, "Search again: a candidate handle lives 15 minutes and starts one download."),
	"search_capacity":     full(time.Minute, "Retry once an earlier search's candidates expire, 15 minutes after it; too many candidate searches are held."),
	"order_unavailable":   passing(http.StatusServiceUnavailable, 5*time.Minute, "Retry after the next scan: the episode order cannot be placed until then, because its series' episode list cannot be read now or the item names two series."),
	// Sources and settings.
	"source_unknown":        refused(http.StatusNotFound, "List sources at /api/sources."),
	"media_server_unknown":  refused(http.StatusNotFound, "List media servers at /api/media-servers."),
	"round_unknown":         refused(http.StatusNotFound, "List the rounds at /api/rounds."),
	"try_unknown":           refused(http.StatusNotFound, "Name a line of /api/history that is delivered and not uploaded."),
	"sound_unreadable":      refused(http.StatusUnprocessableEntity, "Time the subtitle by the picture: this video has no sound, or ffmpeg cannot read it in time."),
	"site_off":              refused(http.StatusConflict, "Switch this site on first, or pick another subtitle with instances.candidates."),
	"site_unknown":          refused(http.StatusNotFound, "List the subtitle sites at /api/sites."),
	"single_sign_on_in_use": refused(http.StatusUnprocessableEntity, "Let the people who are linked to the login service use their passwords and passkeys again first: send the mode alongside to /api/auth/sso/apply."),
	"address_missing":       refused(http.StatusUnprocessableEntity, "Save the address of subflux first: the login service sends people back to it."),
	"name_in_use":           refused(http.StatusUnprocessableEntity, "Open subflux by a name that stays, then save this again: you are using one that would go."),
	"proxy_in_use":          refused(http.StatusUnprocessableEntity, "Open port 29310 of subflux without the proxy, and save this there: you came through a proxy it would no longer trust."),
	"proxy_is_gateway":      refused(http.StatusUnprocessableEntity, "Keep port 29312 out of everybody's reach, or let that proxy call port 29310 over HTTPS and leave it out here: strangers can come from this address too, and could then claim to be any visitor."),
	"people_stranded":       refused(http.StatusUnprocessableEntity, "Tell the people it concerns first: some of them sign in only in a way that would end."),
	"address_first":         refused(http.StatusUnprocessableEntity, "Save the new address first, and the path mappings once the source has been read whole."),
	"source_ambiguous": {
		Status: http.StatusConflict, NoEffect: true, Detail: reflect.TypeFor[SourceChoice](),
		Remediation: "Name one of the sources its detail lists in the source query parameter.",
	},
	"source_failed":      refused(http.StatusBadGateway, "Check the source's address and credentials; reason names the cause."),
	"source_unsupported": refused(http.StatusBadRequest, "This source does not serve that kind of root."),
	"scan_capacity":      full(30*time.Second, "Wait for this source's queued scans to start, then retry."),
	"source_reloading":   passing(http.StatusServiceUnavailable, 5*time.Second, "Retry in a few seconds; new settings are being applied to this source."),
	"connections_full":   refused(http.StatusConflict, "Delete one first: there can be 16 sources and 8 media servers."),
}

// mustCatalog panics on a refusal: its input is constant, so a refusal is a
// build bug every test run reports.
func mustCatalog() *httpwire.Catalog {
	c, err := httpwire.NewCatalog(codes, httpwire.PlainSpecs(httpserver.HostRefusalSpecs(AllowedHostsSetting)), httpwire.PlainSpecs(imagecache.CodeSpecs()), accesswire.Specs(), accesswire.RouteSpecs())
	if err != nil {
		panic(err)
	}
	return c
}
