package search_test

import (
	"slices"
	"testing"
	"time"

	"github.com/cplieger/go/keyenc"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/search/searchtest"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
)

func TestManualPackNeverRefusedByCount(t *testing.T) {
	t.Parallel()
	const rel = "Futurama.S02.1080p.WEB-DL.DDP5.1.H.264-FLUX"
	pack := addic7ed()
	for _, c := range []struct {
		align   searchtest.Result
		name    string
		cause   string
		outcome status.Outcome
	}{
		{name: "the own order's member is delivered", align: alignedAs(t, timing.Verified), outcome: status.Succeeded},
		{name: "its timing refusal is another episode", align: refusedCut, outcome: status.Failed, cause: search.RefusalDifferentEpisode},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				r.provider("p", "en").answer(nil, packCand(rel)).serve(rel, nil, zipOf(t, pack...))
				inst := r.seedFuturama(5)
				e := r.engine()
				h := handleOf(t, r.candidates(e, inst, "en"))
				rec := r.script(c.align)
				j := r.downloaded(e, h, language.Standard)
				if j.Outcome != c.outcome || j.Cause.String() != c.cause {
					t.Errorf("job %v %q, want %v %q", j.Outcome, j.Cause, c.outcome, c.cause)
				}
				if got := alignedMembers(rec, pack); !slices.Equal(got, []string{pack[4]}) {
					t.Errorf("aligned %q, want the member the series' own order names, 2x05", got)
				}
			})
		})
	}
}

func TestProviderAnswerCredit(t *testing.T) {
	t.Parallel()
	credit := provider.Credit{Text: "Results from Subs (subs.example.test)", URL: "https://subs.example.test"}
	slow := &provider.Failure{Kind: provider.RateLimited, Msg: errtext.Say("slow down"), RetryAfter: time.Hour}
	cases := []struct {
		add  func(r *rig, id provider.ProviderID)
		name string
		want search.Answer
	}{
		{name: "answered", want: search.Answered, add: func(r *rig, id provider.ProviderID) { r.provider(id, "en").answer(nil, cand(1, "en")) }},
		{name: "paused", want: search.Paused, add: func(r *rig, id provider.ProviderID) { r.provider(id, "en").answer(slow) }},
		{name: "disabled", want: search.Disabled, add: func(r *rig, id provider.ProviderID) {
			r.credentialed(id, "old-key", "en")
			if err := r.db.PutCredentialDisable(r.t.Context(), statedb.CredentialDisable{At: time.Now(), Provider: string(id), Fingerprint: keyenc.Join("old-key"), Reason: "refused"}); err != nil {
				r.t.Fatal(err)
			}
		}},
		{name: "failed", want: search.Failed, add: func(r *rig, id provider.ProviderID) {
			r.provider(id, "en").answer(&provider.Failure{Kind: provider.Transient, Status: 503, Msg: errtext.Say("busy")})
		}},
		{name: "skipped", want: search.NotAsked, add: func(r *rig, id provider.ProviderID) {
			r.provider(id, "en").answer(&provider.Skipped{Cause: errtext.Say("no IMDb id")})
		}},
		{name: "unmapped", want: search.NotAsked, add: func(r *rig, id provider.ProviderID) { r.provider(id, "fr") }},
		{name: "undeclared", want: search.NotAsked, add: func(r *rig, id provider.ProviderID) {
			r.provider(id, "en")
			r.entries[len(r.entries)-1].Kinds = []media.Kind{media.Movie}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				c.add(r, "credited")
				r.entries[len(r.entries)-1].Credit = credit
				c.add(r, "plain")
				inst := r.seed(show, nil, ep1)[0]
				e := r.engine()
				got := r.candidates(e, inst, "en")
				if c.want == search.Paused {
					got = r.candidates(e, inst, "en")
				}
				for id, want := range map[provider.ProviderID]provider.Credit{"credited": credit, "plain": {}} {
					if a := answerOf(t, got, id); a.Answer != c.want || a.Credit != want {
						t.Errorf("%s answered %v with Credit %+v, want %v with %+v", id, a.Answer, a.Credit, c.want, want)
					}
				}
			})
		})
	}
}
