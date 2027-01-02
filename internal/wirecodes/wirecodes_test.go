package wirecodes_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/wirecodes"
	"github.com/cplieger/subflux/internal/wirespec/accountcalls"
)

// subfluxCodes is each code subflux answers beyond httpwire's and
// httpserver's, with its status and remediation.
var subfluxCodes = map[errcode.Code]struct {
	status      int
	remediation string
}{
	"not_configured":         {http.StatusServiceUnavailable, "Finish setup in Settings, then retry."},
	"job_unrecorded":         {http.StatusServiceUnavailable, "Retry after the Retry-After delay; the job record could not be stored, so nothing started."},
	"job_capacity":           {http.StatusTooManyRequests, "Wait for running jobs to finish: every stored job record in your bound is unfinished."},
	"job_unknown":            {http.StatusNotFound, "List jobs at /api/jobs and /api/ended-jobs; a job is kept for 30 days after it ends, or until you have 1,000 newer ones."},
	"job_not_cancellable":    {http.StatusConflict, "The job has ended or cannot stop; read its outcome instead."},
	"job_not_owned":          {http.StatusForbidden, "Only the job's starter or an admin can cancel it."},
	"root_unknown":           {http.StatusNotFound, "List roots at /api/library/roots."},
	"item_unknown":           {http.StatusNotFound, "List a root's items at /api/library/roots/{root}/items."},
	"instance_unknown":       {http.StatusNotFound, "Read the item document for its current instance id."},
	"write_pending":          {http.StatusServiceUnavailable, "Retry in a few seconds; a write to this file is finishing."},
	"media_root_unavailable": {http.StatusServiceUnavailable, "Retry once the media root is mounted again; the media_root condition names it."},
	"video_gone":             {http.StatusConflict, "Rescan the title: its source still lists a video that is no longer there."},
	"video_unreadable":       {http.StatusUnprocessableEntity, "Check that the video plays: ffmpeg could not read it."},
	"file_missing":           {http.StatusNotFound, "List the item again: no subtitle of this name lies beside the video."},
	"file_unreadable":        {http.StatusUnprocessableEntity, "Give subflux the right to read the file, or make it smaller than 16 MiB."},
	"media_denied":           {http.StatusConflict, "Give the user subflux runs as the right to read and write the media folder, then retry."},
	"outside_root":           {http.StatusUnprocessableEntity, "Map the video's folder into a media root in the source's path mappings."},
	"name_taken":             {http.StatusConflict, "Look at both files and delete the one you do not want: another file has the better name already."},
	"name_fine":              {http.StatusConflict, "Nothing to do: every media server reads this name."},
	"rename_unsafe":          {http.StatusConflict, "Rename the file yourself: this share cannot do it without the danger of replacing another file."},
	"not_barred":             {http.StatusNotFound, "Read the item document: never_again lists what is barred and its ids."},
	"not_fetched":            {http.StatusConflict, "Delete the file instead: subflux did not fetch it from a site, so there is nothing to bar."},
	"not_lockable":           {http.StatusConflict, "Lock a configured target and variant that a file of this item serves."},
	"timing_invalid":         {http.StatusBadRequest, "Keep offsets within six hours, scale within 0.9 to 1.1, and segments contiguous from 0."},
	"format_unsupported":     {http.StatusUnprocessableEntity, "subflux reads SRT, ASS, SSA and WebVTT only."},
	"proposal_unknown":       {http.StatusNotFound, "Propose the sync again: a proposal is kept 15 minutes after its job ends, for its starter."},
	"sync_capacity":          {http.StatusTooManyRequests, "Wait for queued sync jobs to finish, then retry."},
	"preview_capacity":       {http.StatusTooManyRequests, "Close another preview, then retry."},
	"preview_range":          {http.StatusBadRequest, "Seek within 0 to 24 hours."},
	"preview_replaced":       {http.StatusConflict, "Nothing to do: a newer preview from the same user replaced this one."},
	"target_unconfigured":    {http.StatusUnprocessableEntity, "Pick a target listed at /api/languages."},
	"variant_unserved":       {http.StatusUnprocessableEntity, "Pick a variant the target lists and the candidate's flags serve."},
	"candidate_unknown":      {http.StatusNotFound, "Search again: a candidate handle lives 15 minutes and starts one download."},
	"search_capacity":        {http.StatusTooManyRequests, "Retry once an earlier search's candidates expire, 15 minutes after it; too many candidate searches are held."},
	"order_unavailable":      {http.StatusServiceUnavailable, "Retry after the next scan: the episode order cannot be placed until then, because its series' episode list cannot be read now or the item names two series."},
	"source_unknown":         {http.StatusNotFound, "List sources at /api/sources."},
	"source_ambiguous":       {http.StatusConflict, "Name one of the sources its detail lists in the source query parameter."},
	"source_failed":          {http.StatusBadGateway, "Check the source's address and credentials; reason names the cause."},
	"source_unsupported":     {http.StatusBadRequest, "This source does not serve that kind of root."},
	"scan_capacity":          {http.StatusTooManyRequests, "Wait for this source's queued scans to start, then retry."},
	"source_reloading":       {http.StatusServiceUnavailable, "Retry in a few seconds; new settings are being applied to this source."},
	"media_server_unknown":   {http.StatusNotFound, "List media servers at /api/media-servers."},
	"not_automatic":          {http.StatusUnprocessableEntity, "Take it to stay, without keep_looking: subflux would not take this subtitle by itself, or its language is locked."},
	"round_unknown":          {http.StatusNotFound, "List the rounds at /api/rounds."},
	"try_unknown":            {http.StatusNotFound, "Name a line of /api/history that is delivered and not uploaded."},
	"sound_unreadable":       {http.StatusUnprocessableEntity, "Time the subtitle by the picture: this video has no sound, or ffmpeg cannot read it in time."},
	"site_off":               {http.StatusConflict, "Switch this site on first, or pick another subtitle with instances.candidates."},
	"site_unknown":           {http.StatusNotFound, "List the subtitle sites at /api/sites."},
	"single_sign_on_in_use":  {http.StatusUnprocessableEntity, "Let the people who are linked to the login service use their passwords and passkeys again first: send the mode alongside to /api/auth/sso/apply."},
	"address_missing":        {http.StatusUnprocessableEntity, "Save the address of subflux first: the login service sends people back to it."},
	"name_in_use":            {http.StatusUnprocessableEntity, "Open subflux by a name that stays, then save this again: you are using one that would go."},
	"proxy_in_use":           {http.StatusUnprocessableEntity, "Open port 29310 of subflux without the proxy, and save this there: you came through a proxy it would no longer trust."},
	"proxy_is_gateway":       {http.StatusUnprocessableEntity, "Keep port 29312 out of everybody's reach, or let that proxy call port 29310 over HTTPS and leave it out here: strangers can come from this address too, and could then claim to be any visitor."},
	"people_stranded":        {http.StatusUnprocessableEntity, "Tell the people it concerns first: some of them sign in only in a way that would end."},
	"address_first":          {http.StatusUnprocessableEntity, "Save the new address first, and the path mappings once the source has been read whole."},
	"connections_full":       {http.StatusConflict, "Delete one first: there can be 16 sources and 8 media servers."},
}

func TestCatalog(t *testing.T) {
	own := wirecodes.Own()
	if len(own) != len(subfluxCodes) {
		t.Errorf("subflux adds %d codes, want %d", len(own), len(subfluxCodes))
	}
	for code, want := range subfluxCodes {
		t.Run(string(code), func(t *testing.T) {
			if !slices.Contains(own, code) {
				t.Errorf("Own lacks %s", code)
			}
			spec, ok := wirecodes.Catalog.Lookup(code)
			switch {
			case !ok:
				t.Fatal("not in the catalog")
			case spec.Status != want.status:
				t.Errorf("status %d, want %d", spec.Status, want.status)
			case !spec.NoEffect:
				t.Error("NoEffect false: a refused request changed something")
			case spec.Remediation != want.remediation:
				t.Errorf("remediation %q, want %q", spec.Remediation, want.remediation)
			}
		})
	}
	host, ok := wirecodes.Catalog.Lookup(httpwire.CodeHostNotAllowed)
	if want := "Add this request's host name to reach.names, or use a host name it lists."; !ok || host.Remediation != want || host.Status != http.StatusForbidden {
		t.Errorf("host_not_allowed = %+v, %v; want 403 with %q", host, ok, want)
	}
}

// TestJobUnrecordedRetryAfter: job_unrecorded's remediation names the
// Retry-After delay, so every answer of it carries one.
func TestJobUnrecordedRetryAfter(t *testing.T) {
	rec := httptest.NewRecorder()
	wirecodes.Catalog.WriteError(rec, httptest.NewRequest(http.MethodPost, "/api/jobs", nil), &httpwire.Error{Code: "job_unrecorded", Message: "the job record could not be stored"})
	if got := rec.Header().Get("Retry-After"); got != "5" {
		t.Errorf("Retry-After %q, want 5", got)
	}
}

// TestCatalogCodesUsed: every code subflux adds is in some row's union, or a
// warning of one.
func TestCatalogCodesUsed(t *testing.T) {
	tbl, err := httpwire.Derive(table(t), func(httpwire.Access) []errcode.Code { return nil })
	if err != nil {
		t.Fatalf("Derive: %v", err)
	}
	var used []errcode.Code
	for _, ep := range tbl.Endpoints {
		used = append(append(used, ep.Errors...), ep.Warns...)
	}
	for _, code := range wirecodes.Own() {
		if !slices.Contains(used, code) {
			t.Errorf("no row's union holds %s", code)
		}
	}
}

// table is subflux's table with the calls for the accounts.
func table(t testing.TB) *httpwire.Table {
	t.Helper()
	tbl, stop, err := accountcalls.Table(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return tbl
}
