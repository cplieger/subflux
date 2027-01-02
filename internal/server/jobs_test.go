package server_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

// begin starts a job of owner that stop ends, nil for one nobody can stop.
func (r *rig) begin(owner int64, stop func()) status.JobID {
	r.t.Helper()
	j, err := r.status.Begin(r.t.Context(), status.Job{Kind: status.Scan, Owner: owner, Scope: "series/1", Source: sonarr}, stop)
	r.must(err)
	return j.ID
}

func (r *rig) end(id status.JobID, o status.Outcome) {
	r.status.Update(id, func(j *status.Job) { j.State, j.Outcome, j.Cause = status.Done, o, errtext.Code("store_unavailable") })
}

func TestStatus(t *testing.T) {
	r := newRig(t)
	ended, running := r.begin(7, nil), r.begin(status.SystemOwner, func() {})
	r.end(ended, status.Failed)
	r.status.Update(running, func(j *status.Job) { j.State, j.Phase, j.Done, j.Total = status.Running, "reading", 3, 9 })
	r.status.SetProvider(status.ProviderState{ID: "hdbits", Health: status.Degraded, Reason: "a rate limit"})
	r.status.Report(status.CodeMediaFolder, "", true, nil)
	got := get[wirespec.StatusDoc](r, "status.get", "/api/status")
	if len(got.Jobs) != 2 || got.Unfinished != 1 || got.Boot == (wirespec.Hex16{}) || got.TimeZone != "UTC" {
		t.Errorf("the status: %+v", got)
	}
	if c := got.Conditions.Conditions; len(c) != 1 || c[0].Code != status.CodeMediaFolder || c[0].Level != health.LevelProblem || c[0].Since.IsZero() {
		t.Errorf("what is wrong: %+v, want the folder alone", c)
	}
	for _, j := range got.Jobs {
		switch j.ID {
		case ended:
			if j.State != status.Done || j.Outcome != status.Failed || j.Cause != "store_unavailable" || j.OwnerID != 7 || j.Ended.IsZero() || j.Source != sonarr {
				t.Errorf("the job that failed: %+v", j)
			}
		case running:
			if j.State != status.Running || j.Phase != "reading" || j.Done != 3 || j.Total != 9 || !j.Cancellable || !j.Ended.IsZero() {
				t.Errorf("the job that runs: %+v", j)
			}
		}
	}
	if want := []wirespec.ProviderDoc{{ID: "hdbits", Health: status.Degraded, Reason: "a rate limit"}}; !slices.Equal(got.Providers, want) {
		t.Errorf("the sites: %+v, want %+v", got.Providers, want)
	}
	if codes := get[health.Codes](r, "status.codes.all", "/api/status/codes/all"); len(codes) != len(status.Codes) {
		t.Errorf("%d condition codes, want %d", len(codes), len(status.Codes))
	}
}

func TestJobsKeepTheirPlaceWhileSomeEnd(t *testing.T) {
	r := newRig(t)
	for range 7 {
		r.begin(7, nil)
	}
	var want []status.JobID
	for _, j := range r.status.Unfinished() {
		want = append(want, j.ID)
	}
	at := func(cursor string) wirespec.JobPage {
		return get[wirespec.JobPage](r, "jobs.list", "/api/jobs?limit=3&cursor="+url.QueryEscape(cursor))
	}
	ids := func(p wirespec.JobPage) (out []status.JobID) {
		for _, j := range p.Items {
			out = append(out, j.ID)
		}
		return out
	}
	first := get[wirespec.JobPage](r, "jobs.list", "/api/jobs?limit=3")
	r.end(want[2], status.Succeeded) // the last of the first page
	r.end(want[4], status.Succeeded) // one of the second
	second := at(first.NextCursor)
	if !slices.Equal(ids(first), want[:3]) || first.Total != 7 || !slices.Equal(ids(second), []status.JobID{want[3], want[5], want[6]}) || second.Total != 5 || second.Offset != 2 || second.NextCursor != "" {
		t.Errorf("%v then %+v; want the first three, then the rest without the ended", ids(first), second)
	}
	if back := at(second.PrevCursor); !slices.Equal(ids(back), []status.JobID{want[0], want[1], want[3]}) || back.Offset != 0 {
		t.Errorf("back from there: %v at %d, want a full first page", ids(back), back.Offset)
	}
}

func TestJobsAfterTheRestEnded(t *testing.T) {
	r := newRig(t)
	for range 6 {
		r.begin(7, nil)
	}
	first := get[wirespec.JobPage](r, "jobs.list", "/api/jobs?limit=4")
	for _, j := range r.status.Unfinished()[4:] {
		r.end(j.ID, status.Succeeded)
	}
	next := get[wirespec.JobPage](r, "jobs.list", "/api/jobs?limit=4&cursor="+url.QueryEscape(first.NextCursor))
	if len(next.Items) != 4 || next.Offset != 0 || next.Total != 4 || next.NextCursor != "" || next.PrevCursor != "" {
		t.Errorf("the page after all that is left: %+v, want the last page there is", next)
	}
}

// TestEndedJobs: what has ended leaves the one list and is in the other.
func TestEndedJobs(t *testing.T) {
	r := newRig(t)
	ended, failed, running := r.begin(7, nil), r.begin(7, nil), r.begin(7, nil)
	r.end(ended, status.Succeeded)
	r.end(failed, status.Failed)
	kind := ""
	for query, want := range map[string][]status.JobID{"": {failed, ended}, "&outcome=failed": {failed}, "&kind=backup": nil, "&kind=backup&kind=%s": {failed, ended}, "&source=sonarr": {failed, ended}, "&source=radarr": nil, "&outcome=none": nil} {
		if kind == "" {
			j, _, err := r.status.Get(t.Context(), ended)
			if err != nil {
				t.Fatal(err)
			}
			kind = j.Kind.String()
		}
		var got []status.JobID
		for _, j := range get[httpwire.List[wirespec.JobDoc]](r, "ended_jobs.list", "/api/ended-jobs?limit=10"+strings.ReplaceAll(query, "%s", kind)).Items {
			got = append(got, j.ID)
		}
		slices.Sort(got) // both may have ended within one millisecond
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", query, got, want)
		}
	}
	if got := get[wirespec.JobPage](r, "jobs.list", "/api/jobs?kind="+kind).Items; len(got) != 1 || got[0].ID != running {
		t.Errorf("unfinished of its kind: %+v, want the one that runs", got)
	}
	if got := get[wirespec.JobPage](r, "jobs.list", "/api/jobs?kind=backup").Items; len(got) != 0 {
		t.Errorf("unfinished backups: %+v, want none", got)
	}
}

func TestCancelIsForTheStarterAndAdmins(t *testing.T) {
	r := newRig(t)
	stopped := 0
	mine, theirs, system, fixed := r.begin(7, func() { stopped++ }), r.begin(8, func() { stopped++ }), r.begin(status.SystemOwner, func() { stopped++ }), r.begin(7, nil)
	cancel := func(id status.JobID) (int, string) {
		status, e := r.call("jobs.cancel", http.MethodPost, "/api/jobs/"+string(id)+"/cancel", "", nil)
		return status, string(e.Code)
	}
	for _, c := range []struct {
		what   string
		id     status.JobID
		admin  bool
		status int
		code   string
	}{
		{"one's own", mine, false, http.StatusOK, ""},
		{"somebody else's", theirs, false, http.StatusForbidden, "job_not_owned"},
		{"the system's", system, false, http.StatusForbidden, "job_not_owned"},
		{"somebody else's, as an admin", theirs, true, http.StatusOK, ""},
		{"one that cannot be stopped", fixed, false, http.StatusConflict, "job_not_cancellable"},
		{"one that is not there", "0123456789abcdef0123456789abcdef", false, http.StatusNotFound, "job_unknown"},
	} {
		r.caller = status.Caller{Owner: 7, Admin: c.admin}
		before := stopped
		status, code := cancel(c.id)
		if status != c.status || code != c.code || (stopped > before) != (c.status == http.StatusOK) {
			t.Errorf("%s: %d %s, stopped %v; want %d %s", c.what, status, code, stopped > before, c.status, c.code)
		}
	}
}

func TestJobAndProposalThatAreNotThere(t *testing.T) {
	r := newRig(t)
	id := r.begin(7, nil)
	if got := get[wirespec.JobDoc](r, "jobs.get", "/api/jobs/"+string(id)); got.ID != id || got.State != status.Queued {
		t.Errorf("the job: %+v", got)
	}
	for row, c := range map[string][2]string{
		"jobs.get": {"/api/jobs/0123456789abcdef0123456789abcdef", "job_unknown"}, "jobs.proposal": {"/api/jobs/" + string(id) + "/proposal", "proposal_unknown"},
	} {
		if status, e := r.call(row, http.MethodGet, c[0], "", nil); status != http.StatusNotFound || string(e.Code) != c[1] {
			t.Errorf("%s = %d %s, want 404 %s", c[0], status, e.Code, c[1])
		}
	}
}
