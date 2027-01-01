package search_test

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/keyenc"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/archive"
	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/search/searchtest"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
)

const srt = "1\n00:00:01,000 --> 00:00:02,000\nHello\n"

var srtBytes = []byte(srt)

// alignedAs is an Align answer delivering srt at identity timing under v.
func alignedAs(t *testing.T, v timing.Verdict) searchtest.Result {
	t.Helper()
	cues, err := timing.ParseCues(srtBytes)
	if err != nil {
		t.Fatal(err)
	}
	return searchtest.Result{Aligned: syncsched.Aligned{
		Timing: timing.Identity{}, Cues: cues,
		Outcome: timing.Outcome{Verdict: v, Method: timing.MethodReference, Decision: timing.Decision{Action: timing.ActionReference}},
	}}
}

// forAnotherCut is an Align answer that says so of srt, with the best timing it found.
func forAnotherCut(t *testing.T, confidence float64) searchtest.Result {
	t.Helper()
	r := alignedAs(t, timing.DifferentCut)
	r.Aligned.Timing, r.Aligned.Outcome.OffsetMs, r.Aligned.Outcome.Confidence, r.Err = timing.Shift{Ms: 2000}, 2000, confidence, syncsched.ErrDifferentCut
	return r
}

var (
	refusedCut  = searchtest.Result{Err: syncsched.ErrDifferentCut}
	unreadable  = searchtest.Result{Err: timing.ErrFormatUnsupported}
	ep1         = episode(1)
	closedSpell = []string{
		"", "different_cut", "format_unsupported", "different_episode", "episode_count", "order_undetermined",
		"fetch_gone", "fetch_failed", "write_failed", "reference_unread",
	}
)

// script sets the aligner's answers, first call first, and returns it to
// script members and read the calls it was asked.
func (r *rig) script(results ...searchtest.Result) *searchtest.Aligner {
	al := searchtest.NewAligner(results...)
	r.alignerMu.Lock()
	r.aligner = al
	r.alignerMu.Unlock()
	return al
}

// run runs inst's work of cause through its deliveries on a fresh engine,
// the clock moved past every provider's scan delay first.
func (r *rig) run(inst statedb.InstanceID, cause statedb.WorkCause) error {
	r.t.Helper()
	return r.runCtx(r.t.Context(), inst, cause)
}

func (r *rig) runCtx(ctx context.Context, inst statedb.InstanceID, cause statedb.WorkCause) error {
	r.t.Helper()
	time.Sleep(time.Hour)
	return search.RunFor(ctx, r.engine(), statedb.Work{Inst: inst, Gen: 1, Cause: cause})
}

// mustRun is run, failing the test on an error.
func (r *rig) mustRun(inst statedb.InstanceID, cause statedb.WorkCause) {
	r.t.Helper()
	if err := r.run(inst, cause); err != nil {
		r.t.Fatalf("run: %v", err)
	}
}

// history is k's download log, newest first.
func (r *rig) history(k media.Key) []statedb.Download {
	r.t.Helper()
	rowsPage, err := r.db.History(r.t.Context(), statedb.ItemHistory(k), statedb.From{}, 100)
	rows := rowsPage.Rows
	if err != nil {
		r.t.Fatal(err)
	}
	return rows
}

// lastRefusal is the refusal noted on k's pair of target and v.
func (r *rig) lastRefusal(k media.Key, target string, v language.Variant) string {
	r.t.Helper()
	item, _, err := statedbtest.ItemRow(r.t.Context(), r.db, k)
	if err != nil {
		r.t.Fatal(err)
	}
	rows := item.Coverage
	for _, row := range rows {
		if row.Target == mustTag(target) && row.Variant == v {
			return row.LastRefusal
		}
	}
	r.t.Fatalf("no %s pair of %d in %+v", target, v, rows)
	return ""
}

// subtitles are the subtitle names beside inst's video.
func (r *rig) subtitles(inst statedb.InstanceID) []string {
	r.t.Helper()
	in, _, err := r.db.Instance(r.t.Context(), inst)
	if err != nil {
		r.t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(in.VideoPath))
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".srt") {
			out = append(out, e.Name())
		}
	}
	return out
}

// record is inst's one file record; it fails the test unless there is
// exactly one.
func (r *rig) record(inst statedb.InstanceID) statedb.FileRecord {
	r.t.Helper()
	recs, err := r.db.Files(r.t.Context(), inst)
	if err != nil {
		r.t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Provenance == nil {
		r.t.Fatalf("records %+v, want one delivered", recs)
	}
	return recs[0]
}

// inOrder is rows by when each attempt was fetched: by time, then attempt.
// A delivery writes its row before its run's other attempts, so the log's
// own order is not the attempts'.
func inOrder(rows []statedb.Download) []statedb.Download {
	out := slices.Clone(rows)
	slices.SortStableFunc(out, func(a, b statedb.Download) int {
		if c := a.At.Compare(b.At); c != 0 && a.Run != b.Run {
			return c
		}
		return a.Attempt - b.Attempt
	})
	return out
}

// spellings are rows' refusals in attempt order.
func spellings(rows []statedb.Download) []string {
	out := make([]string, 0, len(rows))
	for _, d := range inOrder(rows) {
		out = append(out, d.Refusal)
	}
	return out
}

// rowOf is the row of the candidate token of provider id; it fails the test
// when there is none.
func rowOf(t *testing.T, rows []statedb.Download, id, token string) statedb.Download {
	t.Helper()
	i := slices.IndexFunc(rows, func(d statedb.Download) bool { return d.Candidate == keyFor(id, token) })
	if i < 0 {
		t.Fatalf("history %+v holds no row of %s's %s", rows, id, token)
	}
	return rows[i]
}

// keyFor is the attempt key 8.3 defines: the SHA-256 of the keyenc join of
// the provider id and the Ref's token.
func keyFor(id, token string) [32]byte { return sha256.Sum256([]byte(keyenc.Join(id, token))) }

func TestEndedFetchRecordsFailed(t *testing.T) {
	t.Parallel()
	t.Run("recorded", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			p := r.provider("p", "en").answer(nil, cand(1, "en")).serve("ref-en-01", nil, srtBytes)
			inst := r.seed(show, nil, ep1)[0]
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p.onFetch = func(fctx context.Context) error {
				cancel()
				<-fctx.Done()
				return fctx.Err()
			}
			if err := r.runCtx(ctx, inst, statedb.Scan); !errors.Is(err, context.Canceled) {
				t.Fatalf("run = %v, want context.Canceled", err)
			}
			rows := r.history(keyOf(t, show, ep1))
			if len(rows) != 1 || rows[0].Refusal != "fetch_failed" || rows[0].Delivered || rows[0].Candidate != keyFor("p", "ref-en-01") {
				t.Errorf("history %+v, want one undelivered fetch_failed row keyed by the candidate", rows)
			}
		})
	})
	t.Run("store failing", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			p := r.provider("p", "en").answer(nil, cand(1, "en")).serve("ref-en-01", nil, srtBytes)
			inst := r.seed(show, nil, ep1)[0]
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p.onFetch = func(fctx context.Context) error {
				if err := r.db.Close(context.Background()); err != nil {
					t.Error(err)
				}
				cancel()
				<-fctx.Done()
				return fctx.Err()
			}
			err := r.runCtx(ctx, inst, statedb.Scan)
			if err == nil || errors.Is(err, context.Canceled) {
				t.Errorf("run = %v, want the store's error, so the run fails", err)
			}
		})
	})
}

func TestAllAttemptsRefusedNotesDifferentCut(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en").answer(nil, cand(1, "en", withRef("a")), cand(1, "en", withRef("b"))).
			serve("a", nil, srtBytes).serve("b", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.script(refusedCut, refusedCut)
		r.mustRun(inst, statedb.Scan)
		k := keyOf(t, show, ep1)
		if got := spellings(r.history(k)); !slices.Equal(got, []string{"different_cut", "different_cut"}) {
			t.Errorf("rows %q, want two different_cut", got)
		}
		if got := r.lastRefusal(k, "en", language.Standard); got != "different_cut" {
			t.Errorf("last refusal %q, want different_cut", got)
		}
	})
}

func TestNothingRankedNotesSkip(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil).answer(nil, cand(1, "en")).
			serve("ref-en-01", provider.Fail(provider.Transient, errtext.Say("busy")), nil)
		inst := r.seed(show, nil, ep1)[0]
		k := keyOf(t, show, ep1)
		r.mustRun(inst, statedb.Item)
		if got := r.lastRefusal(k, "en", language.Standard); got != "no_candidate" {
			t.Errorf("after an empty answer the last refusal is %q, want no_candidate", got)
		}
		r.mustRun(inst, statedb.Item)
		if got := p.fetches(); !slices.Equal(got, []string{"ref-en-01"}) {
			t.Fatalf("fetches %q, want the one candidate", got)
		}
		if got := r.lastRefusal(k, "en", language.Standard); got != "no_candidate" {
			t.Errorf("a fetch failure noted %q, want the earlier no_candidate kept", got)
		}
	})
}

func TestDeliveryRecordsMachineTranslated(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		machine := func(c *provider.Candidate) { c.MachineTranslated = true }
		r.provider("p", "en").answer(nil, cand(1, "en", machine)).serve("ref-en-01", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if rec := r.record(inst); !rec.Provenance.MachineTranslated {
			t.Errorf("file record %+v, want MachineTranslated", rec.Provenance)
		}
		rows := r.history(keyOf(t, show, ep1))
		if len(rows) != 1 || !rows[0].Delivered || !rows[0].Provenance.MachineTranslated {
			t.Errorf("history %+v, want one delivered machine-translated row", rows)
		}
	})
}

func TestNoRefetchWithinAttemptMemory(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en", withRef("a"))).
			answer(nil, cand(1, "en", withRef("a")), cand(1, "en", withRef("b"))).
			serve("a", nil, srtBytes).serve("b", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.script(refusedCut)
		r.mustRun(inst, statedb.Scan)
		r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := p.fetches(); !slices.Equal(got, []string{"a", "b"}) {
			t.Errorf("fetches %q, want a once, then only b, its release name equal", got)
		}
	})
}

func TestDeliveredAttemptKeyedByCandidate(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en", withRef("a"))).serve("a", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		k := keyOf(t, show, ep1)
		rows := r.history(k)
		if len(rows) != 1 || !rows[0].Delivered || rows[0].Candidate != keyFor("p", "a") {
			t.Fatalf("history %+v, want one delivered row keyed by the candidate", rows)
		}
		in, _, err := r.db.Instance(t.Context(), inst)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(filepath.Dir(in.VideoPath), r.record(inst).Name)); err != nil {
			t.Fatal(err)
		}
		r.mustRun(inst, statedb.Scan)
		if p.calls() != 2 {
			t.Fatalf("searches %d, want the pair searched again once its file went", p.calls())
		}
		if got := p.fetches(); !slices.Equal(got, []string{"a"}) {
			t.Errorf("fetches %q, want the delivered candidate never fetched again", got)
		}
	})
}

func TestFetchGoneRemembered(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en")).serve("ref-en-01", provider.Fail(provider.NotFound, errtext.Say("gone")), nil)
		inst := r.seed(show, nil, ep1)[0]
		r.mustRun(inst, statedb.Scan)
		r.mustRun(inst, statedb.Item)
		if got := p.fetches(); !slices.Equal(got, []string{"ref-en-01"}) {
			t.Errorf("fetches %q, want a 404 never fetched again", got)
		}
		if got := spellings(r.history(keyOf(t, show, ep1))); !slices.Equal(got, []string{"fetch_gone"}) {
			t.Errorf("rows %q, want one fetch_gone", got)
		}
	})
}

func TestFetchTransientRetried(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en")).serve("ref-en-01", provider.Fail(provider.Transient, errtext.Say("status 503")), nil)
		inst := r.seed(show, nil, ep1)[0]
		r.mustRun(inst, statedb.Scan)
		r.mustRun(inst, statedb.Scan)
		if got := p.fetches(); !slices.Equal(got, []string{"ref-en-01", "ref-en-01"}) {
			t.Errorf("fetches %q, want a 503 fetched again next scan", got)
		}
		if got := spellings(r.history(keyOf(t, show, ep1))); !slices.Equal(got, []string{"fetch_failed", "fetch_failed"}) {
			t.Errorf("rows %q, want two fetch_failed", got)
		}
	})
}

func TestFetchOverCapRetried(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en")).serve("ref-en-01", nil, srtBytes)
		r.entries[0].Exception = true
		var fetches atomic.Int32
		p.onFetch = func(ctx context.Context) error {
			if fetches.Add(1) > 1 {
				return nil
			}
			for {
				if err := p.get(ctx, "https://api.example.test/sub"); err != nil {
					return err
				}
			}
		}
		ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), "api.example.test")
		inst := r.seed(show, nil, ep1)[0]
		r.script(alignedAs(t, timing.Verified))
		for range 2 {
			if err := r.runCtx(ctx, inst, statedb.Scan); err != nil {
				t.Fatal(err)
			}
		}
		if got := spellings(r.history(keyOf(t, show, ep1))); !slices.Equal(got, []string{"fetch_failed", ""}) {
			t.Errorf("rows %q, want the fetch the cap cut short retried and delivered", got)
		}
	})
}

// TestFetchAnswerTurnsNextScan: a refusal of what a redirect chain or the
// resolver answered is fetch_failed, and the next scan fetches again.
func TestFetchAnswerTurnsNextScan(t *testing.T) {
	t.Parallel()
	const site = "api.example.test"
	for name, first := range map[string]func(t *testing.T) context.Context{
		"a redirect loop": func(t *testing.T) context.Context {
			return providertest.Serve(t, t.Context(), redirectLoop{}, site)
		},
		"a failed lookup": func(t *testing.T) context.Context { return providertest.Unresolvable(t.Context(), site) },
	} {
		t.Run(name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				p := r.provider("p", "en").answer(nil, cand(1, "en")).serve("ref-en-01", nil, srtBytes)
				p.onFetch = func(ctx context.Context) error { return p.get(ctx, "https://"+site+"/sub") }
				inst := r.seed(show, nil, ep1)[0]
				r.script(alignedAs(t, timing.Verified))
				if err := r.runCtx(first(t), inst, statedb.Scan); err != nil {
					t.Fatal(err)
				}
				ok := providertest.Serve(t, t.Context(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), site)
				if err := r.runCtx(ok, inst, statedb.Scan); err != nil {
					t.Fatal(err)
				}
				if got := spellings(r.history(keyOf(t, show, ep1))); !slices.Equal(got, []string{"fetch_failed", ""}) {
					t.Errorf("rows %q, want fetch_failed, then the next scan's delivery", got)
				}
			})
		})
	}
}

// redirectLoop redirects every request to itself.
type redirectLoop struct{}

func (redirectLoop) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, r.URL.Path, http.StatusFound)
}

func TestFetchFailureLogsNoLink(t *testing.T) {
	t.Parallel()
	const token = "dl-TOKEN-9876543210"
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en")).serve("ref-en-01", nil, srtBytes)
		p.onFetch = func(ctx context.Context) error {
			return p.get(ctx, "https://api.example.test/download/"+token+"/file.srt")
		}
		inst := r.seed(show, nil, ep1)[0]
		if err := r.runCtx(providertest.Unresolvable(t.Context(), "api.example.test"), inst, statedb.Scan); err != nil {
			t.Fatal(err)
		}
		const logged = "search.fetch.failed"
		if !r.logs.AttrContains(logged, "error", "The server's name leads to no address") || r.logs.AttrContains(logged, "error", token) {
			t.Errorf("logs %v, want the failure logged without the link's token", r.logs.Records())
		}
	})
}

func TestRefusalSpellingsClosed(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]string{
		"different cut": search.RefusalDifferentCut, "format unsupported": search.RefusalFormatUnsupported,
		"fetch gone": search.RefusalFetchGone, "fetch failed": search.RefusalFetchFailed,
		"write failed": search.RefusalWriteFailed, "different episode": search.RefusalDifferentEpisode,
		"episode count": search.RefusalEpisodeCount, "order undetermined": search.RefusalOrderUndetermined,
	} {
		if !slices.Contains(closedSpell, s) {
			t.Errorf("%s is spelled %q, outside the closed set", name, s)
		}
	}
	fail := func(k provider.FailureKind) func(*scripted) {
		return func(s *scripted) {
			s.serve("ref-en-01", &provider.Failure{Kind: k, Msg: errtext.Say("scripted"), RetryAfter: time.Minute}, nil)
		}
	}
	served := func(body []byte) func(*scripted) {
		return func(s *scripted) { s.serve("ref-en-01", nil, body) }
	}
	servedZip := func(members ...string) func(*scripted) {
		return func(s *scripted) { s.serve("ref-en-01", nil, zipOf(t, members...)) }
	}
	syncFailed := func(t *testing.T) searchtest.Result {
		res := alignedAs(t, timing.Unverified)
		res.Err = syncsched.ErrSyncFailed
		return res
	}
	cases := []struct {
		name      string
		serve     func(*scripted)
		align     func(*testing.T) []searchtest.Result
		held      bool
		firefly   bool
		want      string
		delivered bool
	}{
		{name: "not found", serve: fail(provider.NotFound), want: "fetch_gone"},
		{name: "permanent", serve: fail(provider.Permanent), want: "fetch_gone"},
		{name: "transient", serve: fail(provider.Transient), want: "fetch_failed"},
		{name: "rate limited", serve: fail(provider.RateLimited), want: "fetch_failed"},
		{name: "auth", serve: fail(provider.Auth), want: "fetch_failed"},
		{name: "different cut", serve: served(srtBytes), align: func(*testing.T) []searchtest.Result { return []searchtest.Result{refusedCut} }, want: "different_cut"},
		{name: "unreadable", serve: served(srtBytes), align: func(*testing.T) []searchtest.Result { return []searchtest.Result{unreadable} }, want: "format_unsupported"},
		{name: "archive refused", serve: served([]byte("PK\x03\x04 not a zip")), want: "format_unsupported"},
		{
			name: "a member chosen by number refused", serve: servedZip("Show.S01E01.WEB.srt", "Show.S01E01.HDTV.srt"), want: "different_episode",
			align: func(*testing.T) []searchtest.Result { return []searchtest.Result{refusedCut} },
		},
		{
			name: "a one-member archive refused as a single name", serve: servedZip("Show.S01E01.srt"), want: "different_cut",
			align: func(*testing.T) []searchtest.Result { return []searchtest.Result{refusedCut} },
		},
		{
			name: "a one-member archive placed by number refused", serve: servedZip("Firefly.S01E01.srt"), firefly: true, want: "different_cut",
			align: func(*testing.T) []searchtest.Result { return []searchtest.Result{refusedCut} },
		},
		{name: "a pack short of the season", serve: servedZip("Show.S01E01.srt", "Show.S01E02.srt"), want: "episode_count"},
		{name: "sync failed delivered", serve: served(srtBytes), align: func(t *testing.T) []searchtest.Result { return []searchtest.Result{syncFailed(t)} }, want: "", delivered: true},
		{
			name: "staged, not chosen", serve: served(srtBytes), held: true, want: "",
			align: func(t *testing.T) []searchtest.Result { return []searchtest.Result{alignedAs(t, timing.Unverified)} },
		},
		{
			name: "no better known, since the video was not read", serve: served(srtBytes), held: true, want: "reference_unread",
			align: func(t *testing.T) []searchtest.Result { return []searchtest.Result{syncFailed(t)} },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				p := r.provider("p", "en").answer(nil, cand(1, "en", sameRelease, withRef("ref-en-01")))
				c.serve(p)
				var inst statedb.InstanceID
				key := keyOf(t, show, ep1)
				switch {
				case c.held:
					inst = r.seedHeld(textTrack, unverified(rank.Other, false), time.Now())
				case c.firefly:
					s := firefly14(true)
					inst = r.seedSeries(&s, fireflySerenity)
					key = keyOf(t, firefly, mediasource.Item{Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: fireflySerenity}})
				default:
					inst = r.seed(show, nil, ep1)[0]
				}
				if c.align != nil {
					r.script(c.align(t)...)
				}
				r.mustRun(inst, statedb.Scan)
				if got := rowOf(t, r.history(key), "p", "ref-en-01"); got.Refusal != c.want || got.Delivered != c.delivered || !slices.Contains(closedSpell, got.Refusal) {
					t.Errorf("row %q delivered %v, want %q delivered %v", got.Refusal, got.Delivered, c.want, c.delivered)
				}
			})
		})
	}
}

func TestOneDeliveryPerPair(t *testing.T) {
	t.Parallel()
	inRig(t, "en fr", func(t *testing.T, r *rig) {
		p := r.provider("p", "en", "fr")
		var cands []provider.Candidate
		for _, ref := range []string{"en1", "en2", "en3"} {
			cands = append(cands, cand(1, "en", withRef(ref)))
			p.serve(ref, nil, srtBytes)
		}
		for _, ref := range []string{"fr1", "fr2"} {
			cands = append(cands, cand(1, "fr", withRef(ref)))
			p.serve(ref, nil, srtBytes)
		}
		p.answer(nil, cands...)
		inst := r.seed(show, nil, ep1)[0]
		r.script(alignedAs(t, timing.Verified), alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		got := p.fetches()
		slices.Sort(got)
		if !slices.Equal(got, []string{"en1", "fr1"}) {
			t.Errorf("fetches %q, want each pair's first candidate only", got)
		}
		if subs := r.subtitles(inst); len(subs) != 2 {
			t.Errorf("subtitles %q, want one per pair", subs)
		}
	})
}

// unsure is an alignment with the video's text track that confirms nothing, at confidence c.
func unsure(t *testing.T, c float64) searchtest.Result {
	t.Helper()
	r := alignedAs(t, timing.Unverified)
	r.Aligned.Outcome.Confidence = c
	return r
}

// TestFurtherTries: when the first subtitle does not fit for sure, up to two more are tried
// in their order. The first that fits is saved, and when none does the first of them all.
func TestFurtherTries(t *testing.T) {
	t.Parallel()
	short := unsure(t, 0) // of too few lines to be compared with anything
	short.Aligned.Outcome.Method = timing.MethodNone
	none := short
	long, err := timing.ParseCues([]byte(strings.Repeat(srt+"\n", 6)))
	if err != nil {
		t.Fatal(err)
	}
	none.Aligned.Cues = long
	failed := short
	failed.Err = syncsched.ErrSyncFailed
	half := unsure(t, 0.3) // one of two tracks could be read
	half.Err = syncsched.ErrSyncFailed
	for name, c := range map[string]struct {
		answers []searchtest.Result
		fetched []string
		saved   string
		verdict timing.Verdict
	}{
		"the second fits":         {[]searchtest.Result{unsure(t, 0.3), alignedAs(t, timing.Verified)}, []string{"a", "b"}, "b", timing.Verified},
		"none fits":               {[]searchtest.Result{unsure(t, 0.3), unsure(t, 0.5), unsure(t, 0.4)}, []string{"a", "b", "c"}, "a", timing.Unverified},
		"the first is too short":  {[]searchtest.Result{short, alignedAs(t, timing.Verified)}, []string{"a", "b"}, "b", timing.Verified},
		"nothing to compare with": {[]searchtest.Result{none}, []string{"a"}, "a", timing.Unverified},
		"the comparison fails":    {[]searchtest.Result{failed}, []string{"a"}, "a", timing.Unverified},
		"one track fails":         {[]searchtest.Result{half, alignedAs(t, timing.Verified)}, []string{"a", "b"}, "b", timing.Verified},
		"the first is refused":    {[]searchtest.Result{refusedCut, unsure(t, 0.2), unsure(t, 0.1)}, []string{"a", "b", "c"}, "b", timing.Unverified},
		"the first fits":          {[]searchtest.Result{alignedAs(t, timing.Verified)}, []string{"a"}, "a", timing.Verified},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inRig(t, "en", func(t *testing.T, r *rig) {
				p := r.provider("p", "en")
				var cands []provider.Candidate
				for _, ref := range []string{"a", "b", "c", "d"} {
					cands = append(cands, cand(1, "en", otherFit, withRef(ref)))
					p.serve(ref, nil, srtBytes)
				}
				p.answer(nil, cands...)
				inst := r.seed(show, textTrack, ep1)[0]
				r.timing = timing.Config{Sync: true}
				r.script(c.answers...)
				r.mustRun(inst, statedb.Scan)
				if got := p.fetches(); !slices.Equal(got, c.fetched) {
					t.Errorf("fetched %q, want %q", got, c.fetched)
				}
				if got := r.record(inst).Provenance.Timing.Verdict; got != c.verdict {
					t.Errorf("saved with the verdict %v, want %v", got, c.verdict)
				}
				for _, ref := range c.fetched {
					if row := rowOf(t, r.history(keyOf(t, show, ep1)), "p", ref); row.Delivered != (ref == c.saved) {
						t.Errorf("%s delivered %v, want %s alone", ref, row.Delivered, c.saved)
					}
				}
			})
		})
	}
}

// TestAudioForTheOneSaved: with the audio on, each try is held against the text track alone,
// and only the one to be saved against the audio. When that refuses it, the next has its turn.
func TestAudioForTheOneSaved(t *testing.T) {
	t.Parallel()
	heard := alignedAs(t, timing.Verified)
	heard.Aligned.Outcome.Method = timing.Audio
	for name, c := range map[string]struct {
		audio []searchtest.Result
		saved string
	}{
		"the first is confirmed": {[]searchtest.Result{heard}, "a"},
		"nothing is confirmed":   {[]searchtest.Result{unsure(t, 0.4)}, "a"},
		"the first is refused":   {[]searchtest.Result{refusedCut, heard}, "b"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inRig(t, "en", func(t *testing.T, r *rig) {
				r.provider("p", "en").answer(nil, cand(1, "en", otherFit, withRef("a")), cand(1, "en", otherFit, withRef("b"))).
					serve("a", nil, srtBytes).serve("b", nil, srtBytes)
				inst := r.seed(show, textTrack, ep1)[0]
				r.timing = timing.Config{Sync: true, AudioFallback: true}
				al := r.script(append([]searchtest.Result{unsure(t, 0.3), unsure(t, 0.4)}, c.audio...)...)
				r.mustRun(inst, statedb.Scan)
				var asked []timing.Action
				for _, d := range al.Decisions() {
					asked = append(asked, d.Action)
				}
				want := append([]timing.Action{timing.ActionReference, timing.ActionReference}, slices.Repeat([]timing.Action{timing.ReferenceThenAudio}, len(c.audio))...)
				if !slices.Equal(asked, want) {
					t.Errorf("aligned by %v, want %v", asked, want)
				}
				for _, ref := range []string{"a", "b"} {
					if row := rowOf(t, r.history(keyOf(t, show, ep1)), "p", ref); row.Delivered != (ref == c.saved) {
						t.Errorf("%s delivered %v, want %s alone", ref, row.Delivered, c.saved)
					}
				}
			})
		})
	}
}

// TestAudioForAFileInDoubt: a file whose name leaves doubt is taken only when its timing is
// verified, so the audio is asked at once.
func TestAudioForAFileInDoubt(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		c := cand(1, "en", withRef("a"), func(c *provider.Candidate) { c.Release = "Another.Series.S01E01.720p.HDTV.x264-OTHER" })
		r.provider("p", "en").answer(nil, c).serve("a", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.timing = timing.Config{Sync: true, AudioFallback: true}
		al := r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := al.Decisions(); len(got) != 1 || got[0].Action != timing.ReferenceThenAudio || len(r.subtitles(inst)) != 1 {
			t.Errorf("aligned by %v, saved %q; want it held against the audio and saved", got, r.subtitles(inst))
		}
	})
}

// TestTriesLeftForTheNextLanguage: what one language fetched and did not choose can still
// serve the next one in the same run.
func TestTriesLeftForTheNextLanguage(t *testing.T) {
	t.Parallel()
	inRig(t, "close pt-BR pt-PT", func(t *testing.T, r *rig) {
		r.provider("p", "pt-BR", "pt-PT").answer(nil, cand(1, "pt-BR", otherFit, withRef("br")), cand(1, "pt-PT", otherFit, withRef("pt"))).
			serve("br", nil, srtBytes).serve("pt", nil, srtBytes)
		inst := r.seed(show, textTrack, ep1)[0]
		r.timing = timing.Config{Sync: true}
		r.script(unsure(t, 0.3), unsure(t, 0.3), unsure(t, 0.3), unsure(t, 0.3))
		r.mustRun(inst, statedb.Scan)
		if got := r.subtitles(inst); len(got) != 2 {
			t.Errorf("saved %q, want one for each language", got)
		}
	})
}

// TestStoppedFurtherTries: a run that ends between its tries saves nothing, and the next one
// can take each of them again.
func TestStoppedFurtherTries(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en", otherFit, withRef("a")), cand(1, "en", otherFit, withRef("b")), cand(1, "en", otherFit, withRef("c"))).
			serve("a", nil, srtBytes).serve("b", nil, srtBytes).serve("c", nil, srtBytes)
		inst := r.seed(show, textTrack, ep1)[0]
		r.timing = timing.Config{Sync: true}
		ctx, stop := context.WithCancel(t.Context())
		p.onFetch = func(context.Context) error {
			if len(p.fetches()) == 3 {
				stop()
				return ctx.Err()
			}
			return nil
		}
		r.script(unsure(t, 0.3), unsure(t, 0.4))
		if err := r.runCtx(ctx, inst, statedb.Scan); !errors.Is(err, context.Canceled) {
			t.Fatalf("the run ended with %v, want it stopped", err)
		}
		if got := spellings(r.history(keyOf(t, show, ep1))); !slices.Equal(got, []string{"fetch_failed", "fetch_failed", "fetch_failed"}) {
			t.Errorf("rows %q, want none remembered", got)
		}
	})
}

func TestUnverifiedUpgradeNeedsVerified(t *testing.T) {
	t.Parallel()
	two := func(r *rig) *scripted {
		r.timing = timing.Config{Sync: true}
		return r.provider("p", "en").answer(nil, cand(1, "en", sameRelease, withRef("a")), cand(1, "en", sameRelease, withRef("b"))).
			serve("a", nil, srtBytes).serve("b", nil, srtBytes)
	}
	t.Run("the verified attempt replaces the file", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			p := two(r)
			inst := r.seedHeld(textTrack, unverified(rank.Other, false), time.Now())
			r.script(alignedAs(t, timing.Unverified), alignedAs(t, timing.Verified))
			r.mustRun(inst, statedb.Scan)
			if got := p.fetches(); !slices.Equal(got, []string{"a", "b"}) {
				t.Errorf("fetches %q, want a staged, then b", got)
			}
			rec := r.record(inst)
			if rec.Provenance.Timing.Verdict != timing.Verified || rec.Provenance.Release != stem(1) {
				t.Errorf("record %+v, want the verified attempt", rec.Provenance)
			}
			rows := r.history(keyOf(t, show, ep1))
			a, b := rowOf(t, rows, "p", "a"), rowOf(t, rows, "p", "b")
			if a.Delivered || a.Refusal != "" || a.Attempt != 1 || !b.Delivered || b.Attempt != 2 || a.Run != b.Run {
				t.Errorf("attempts %+v and %+v, want a staged as attempt 1 and b delivered as attempt 2 in one run", a, b)
			}
		})
	})
	t.Run("never an unverified one", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			two(r)
			inst := r.seedHeld(textTrack, unverified(rank.Other, false), time.Now())
			held := r.record(inst)
			r.script(alignedAs(t, timing.Unverified), alignedAs(t, timing.Unverified))
			r.mustRun(inst, statedb.Scan)
			if rec := r.record(inst); rec.Name != held.Name || rec.Identity != held.Identity {
				t.Errorf("record %+v, want the held file kept", rec)
			}
		})
	})
	noRef := func(t *testing.T, heldFit rank.Fit, v timing.Verdict, replaced bool) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			r.provider("p", "en").answer(nil, cand(1, "en", sameRelease, withRef("a"))).serve("a", nil, srtBytes)
			inst := r.seedHeld(nil, unverified(heldFit, true), time.Now())
			r.script(alignedAs(t, v))
			r.mustRun(inst, statedb.Item)
			if got := r.record(inst).Provenance.Timing.Method == timing.MethodReference; got != replaced {
				t.Errorf("replaced %v, want %v", got, replaced)
			}
		})
	}
	t.Run("no reference, a strict gain unverified", func(t *testing.T) { noRef(t, rank.Other, timing.Unverified, true) })
	t.Run("no reference, no gain unverified", func(t *testing.T) { noRef(t, rank.SameRelease, timing.Unverified, false) })
	t.Run("no reference, no gain verified", func(t *testing.T) { noRef(t, rank.SameRelease, timing.Verified, true) })
}

func TestRefusedPayloadUsesTrialNeverDelivered(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		var cands []provider.Candidate
		for _, ref := range []string{"a", "b", "c", "d"} {
			cands = append(cands, cand(1, "en", withRef(ref)))
			p.serve(ref, nil, srtBytes)
		}
		p.answer(nil, cands...)
		inst := r.seed(show, nil, ep1)[0]
		r.script(refusedCut, unreadable, refusedCut, alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := p.fetches(); !slices.Equal(got, []string{"a", "b", "c"}) {
			t.Errorf("fetches %q, want three trials, the fourth candidate never fetched", got)
		}
		if subs := r.subtitles(inst); len(subs) != 0 {
			t.Errorf("subtitles %q, want none", subs)
		}
		if got := spellings(r.history(keyOf(t, show, ep1))); !slices.Equal(got, []string{"different_cut", "format_unsupported", "different_cut"}) {
			t.Errorf("rows %q, want the three refusals recorded", got)
		}
	})
}

func TestOnlyDeliveredPublishedAllRecorded(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en").answer(nil, cand(1, "en", withRef("a")), cand(1, "en", withRef("b"))).
			serve("a", nil, srtBytes).serve("b", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.script(refusedCut, alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if subs := r.subtitles(inst); len(subs) != 1 {
			t.Errorf("subtitles %q, want only the delivered one", subs)
		}
		rows := r.history(keyOf(t, show, ep1))
		a, b := rowOf(t, rows, "p", "a"), rowOf(t, rows, "p", "b")
		if len(rows) != 2 || a.Run != b.Run {
			t.Fatalf("history %+v, want both attempts of one run", rows)
		}
		if a.Delivered || a.Refusal != "different_cut" || a.Attempt != 1 {
			t.Errorf("first attempt %+v, want a refused different_cut", a)
		}
		if !b.Delivered || b.Attempt != 2 {
			t.Errorf("second attempt %+v, want b delivered", b)
		}
	})
}

// readerFails has e's reader of archives give no answer for its first n.
func readerFails(e *search.Engine, n int) {
	search.WrapOpen(e, func(open search.OpenFunc) search.OpenFunc {
		return func(ctx context.Context, data []byte) (search.Pack, error) {
			if n--; n >= 0 {
				return nil, archive.ErrReader
			}
			return open(ctx, data)
		}
	})
}

// TestUnreadArchiveTriesNext: an archive its reader gave no answer for fails
// like a fetch, and the run goes on to the next candidate.
func TestUnreadArchiveTriesNext(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en").answer(nil, cand(1, "en", withRef("a")), cand(1, "en", withRef("b"))).
			serve("a", nil, zipOf(t, "a.srt")).serve("b", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.script(alignedAs(t, timing.Verified))
		e := r.engine()
		readerFails(e, 1)
		if err := search.RunFor(t.Context(), e, statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
			t.Errorf("run: %v, want none", err)
		}
		if got := spellings(r.history(keyOf(t, show, ep1))); !slices.Equal(got, []string{"fetch_failed", ""}) {
			t.Errorf("rows %q, want fetch_failed, then the next candidate's delivery", got)
		}
	})
}

func TestRefusedCallWritesNoRow(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en", withRef("a1")), cand(1, "en", withRef("a2")), cand(1, "en", withRef("a3"))).
			serve("a1", &provider.Failure{Kind: provider.RateLimited, Msg: errtext.Say("slow down"), RetryAfter: time.Hour}, nil).
			serve("a2", nil, srtBytes).serve("a3", nil, srtBytes)
		q := r.provider("q", "en").answer(nil, cand(1, "en", withRef("b1")), cand(1, "en", withRef("b2"))).
			serve("b1", nil, srtBytes).serve("b2", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.script(refusedCut, alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := p.fetches(); !slices.Equal(got, []string{"a1"}) {
			t.Errorf("p fetched %q, want a1 only, its pause refusing a2 and a3", got)
		}
		if got := q.fetches(); !slices.Equal(got, []string{"b1", "b2"}) {
			t.Errorf("q fetched %q, want b1 and b2", got)
		}
		rows := r.history(keyOf(t, show, ep1))
		if got := spellings(rows); !slices.Equal(got, []string{"fetch_failed", "different_cut", ""}) {
			t.Errorf("rows %q, want one per admitted fetch", got)
		}
		if b2 := rowOf(t, rows, "q", "b2"); !b2.Delivered || b2.Attempt != 3 {
			t.Errorf("delivered row %+v, want attempt 3, the refused calls using no trial", b2)
		}
	})
}

// rootsChanged has the writer apply the rig's roots as they now stand.
func (r *rig) rootsChanged() {
	r.writer.RootsChanged()
	synctest.Wait()
}

func TestDeliveryWriterRefusals(t *testing.T) {
	t.Parallel()
	cases := []struct {
		hook func(r *rig, inst statedb.InstanceID) error
		want error
		name string
	}{
		{name: "outside every root skips the pair", hook: func(r *rig, _ statedb.InstanceID) error {
			other := r.t.TempDir()
			if err := os.WriteFile(filepath.Join(other, ".root"), nil, 0o644); err != nil {
				return err
			}
			r.setRoots(other)
			r.rootsChanged()
			return nil
		}},
		{name: "an unavailable root defers", want: mediawrite.ErrRootUnavailable, hook: func(r *rig, _ statedb.InstanceID) error { return r.rootGoneFromHook() }},
		{name: "a pending write on the name defers", want: mediawrite.ErrPathPending, hook: func(r *rig, inst statedb.InstanceID) error {
			cues, err := timing.ParseCues(srtBytes)
			if err != nil {
				return err
			}
			rec := statedb.FileRecord{Inst: inst, Name: stem(1) + ".en.srt", Tag: mustTag("en"), Timing: timing.Identity{}, Provenance: &statedb.Provenance{Provider: "other"}}
			row := statedb.Download{
				At: time.Now(), Target: rec.Tag, Variant: language.Standard, Items: []media.Key{keyOf(r.t, show, ep1)},
				Inst: inst, Run: statedb.RunID{2}, Attempt: 1, Candidate: [32]byte{7}, Delivered: true,
			}
			return r.db.BeginDeliver(r.t.Context(), videoOf(r.t, r.db, inst), statedb.PendingDeliver{Record: rec, Baseline: cues, Attempts: []statedb.Download{row}})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				p := r.provider("p", "en").answer(nil, cand(1, "en", sameRelease)).serve("ref-en-01", nil, srtBytes)
				inst := r.seed(show, nil, ep1)[0]
				p.onFetch = func(context.Context) error {
					if err := c.hook(r, inst); err != nil {
						t.Error(err)
					}
					return nil
				}
				r.script(alignedAs(t, timing.Verified))
				err := r.run(inst, statedb.Scan)
				if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
					t.Fatalf("run = %v, want %v", err, c.want)
				}
				if got := rowOf(t, r.history(keyOf(t, show, ep1)), "p", "ref-en-01"); got.Delivered || got.Refusal != search.RefusalWriteFailed {
					t.Errorf("row %+v, want the attempt recorded undelivered, write_failed", got)
				}
			})
		})
	}
}

func TestRunFetchesCandidateOnce(t *testing.T) {
	t.Parallel()
	inRig(t, "close pt-BR pt-PT", func(t *testing.T, r *rig) {
		p := r.provider("p", "pt-BR", "pt-PT").answer(nil, cand(1, "pt-PT", sameRelease, withRef("x"))).serve("x", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.script(alignedAs(t, timing.Verified), alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := p.fetches(); !slices.Equal(got, []string{"x"}) {
			t.Errorf("fetches %q, want the candidate both pairs rank fetched once", got)
		}
		if subs := r.subtitles(inst); len(subs) != 1 {
			t.Errorf("subtitles %q, want one", subs)
		}
	})
}

// zipOf is a zip archive of the named members.
func zipOf(t *testing.T, members ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range members {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\n" + name + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func gzipOf(t *testing.T, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPayloadUnpackedForItem(t *testing.T) {
	t.Parallel()
	cases := []struct {
		payload func(t *testing.T) []byte
		name    string
		want    string // the member aligned, "" for a payload refused
		refusal string
		season  int // the season's episodes the root holds
	}{
		{name: "the member claiming the item", want: "Show.S01E02.srt", season: 3, payload: func(t *testing.T) []byte {
			return zipOf(t, "Show.S01E01.srt", "Show.S01E02.srt", "Show.S01E03.srt")
		}},
		{name: "a bare number where nothing claims an episode", want: "02.srt", season: 2, payload: func(t *testing.T) []byte {
			return zipOf(t, "01.srt", "02.srt")
		}},
		{name: "a claim leaves a bare number unread", refusal: "episode_count", season: 2, payload: func(t *testing.T) []byte {
			return zipOf(t, "Show.S01E01.srt", "02.srt")
		}},
		{name: "no member for the item refuses", refusal: "format_unsupported", season: 3, payload: func(t *testing.T) []byte {
			return zipOf(t, "Show.S01E01.srt", "Show.S01E03.srt", "Show.S01E04.srt")
		}},
		{name: "a gzip layer is removed", want: "Show.S01E02.srt", season: 2, payload: func(t *testing.T) []byte {
			return gzipOf(t, zipOf(t, "Show.S01E01.srt", "Show.S01E02.srt"))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				r.provider("p", "en").answer(nil, cand(2, "en", withRef("x"))).serve("x", nil, c.payload(t))
				var items []mediasource.Item
				for n := 1; n <= c.season; n++ {
					items = append(items, episode(n))
				}
				inst := r.seed(show, nil, items...)[1]
				rec := r.script(alignedAs(t, timing.Verified))
				r.mustRun(inst, statedb.Scan)
				asked := rec.Payloads()
				row := rowOf(t, r.history(keyOf(t, show, episode(2))), "p", "x")
				if c.want == "" {
					if len(asked) != 0 || row.Refusal != c.refusal {
						t.Errorf("aligned %d payloads, row %q; want none aligned and %s", len(asked), row.Refusal, c.refusal)
					}
					return
				}
				if len(asked) != 1 || !bytes.Contains(asked[0], []byte(c.want)) {
					t.Errorf("aligned %q (row %q), want the member %s", asked, row.Refusal, c.want)
				}
			})
		})
	}
}

func TestSupersedesOnlyAutomatic(t *testing.T) {
	t.Parallel()
	for _, manual := range []bool{false, true} {
		name := "an automatic substitute is replaced"
		if manual {
			name = "a manual substitute is kept"
		}
		t.Run(name, func(t *testing.T) {
			inRig(t, "close pt-BR", func(t *testing.T, r *rig) {
				r.provider("p", "pt-BR", "pt-PT").answer(nil, cand(1, "pt-BR", withRef("x"))).serve("x", nil, srtBytes)
				inst := r.seed(show, textTrack, ep1)[0]
				prov := verified(rank.SameRelease)
				prov.Manual = manual
				r.deliver(inst, keyOf(t, show, ep1), stem(1)+".pt-PT.srt", mustTag("pt-PT"), language.Flags{}, prov, language.Standard, time.Now().Add(-400*day))
				r.script(alignedAs(t, timing.Verified))
				r.mustRun(inst, statedb.Scan)
				want := []string{stem(1) + ".pt-BR.srt"}
				if manual {
					want = []string{stem(1) + ".pt-BR.srt", stem(1) + ".pt-PT.srt"}
				}
				got := r.subtitles(inst)
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Errorf("subtitles %q, want %q", got, want)
				}
			})
		})
	}
}

func TestWriteRefusalRetried(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p, inst := r.deliverable()
		p.onFetch = func(context.Context) error {
			r.rootGone()
			return nil
		}
		if err := r.run(inst, statedb.Scan); !errors.Is(err, mediawrite.ErrRootUnavailable) {
			t.Fatalf("run = %v, want ErrRootUnavailable", err)
		}
		p.onFetch = nil
		r.rootBack()
		r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if got := p.fetches(); !slices.Equal(got, []string{"ref-en-01", "ref-en-01"}) {
			t.Errorf("fetches %q, want the candidate the writer refused fetched again", got)
		}
		if subs := r.subtitles(inst); len(subs) != 1 {
			t.Errorf("subtitles %q, want the replay delivered", subs)
		}
	})
}

// TestAttemptLogsNoReleaseName pins that a fetch failure, a refusal, a
// delivery and an upload refusal log no release or file name: the provider
// or the uploader chose it, and it can echo a credential.
func TestAttemptLogsNoReleaseName(t *testing.T) {
	t.Parallel()
	const marker = "MARKERa1b2c3d4"
	named := func(c *provider.Candidate) { c.Release = stem(1) + "." + marker }
	for name, arrange := range map[string]func(*rig, *scripted){
		"fetch failed": func(_ *rig, p *scripted) {
			p.serve("ref-en-01", &provider.Failure{Kind: provider.Transient, Msg: errtext.Say("scripted")}, nil)
		},
		"refused": func(r *rig, p *scripted) { p.serve("ref-en-01", nil, srtBytes); r.script(refusedCut) },
		"delivered": func(r *rig, p *scripted) {
			p.serve("ref-en-01", nil, srtBytes)
			r.script(alignedAs(t, timing.Verified))
		},
	} {
		t.Run(name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				p := r.provider("p", "en").answer(nil, cand(1, "en", named, withRef("ref-en-01")))
				arrange(r, p)
				inst := r.seed(show, nil, ep1)[0]
				r.mustRun(inst, statedb.Scan)
				if p.fetches() == nil {
					t.Fatal("no fetch, want the marked candidate fetched")
				}
				r.logsHoldNo(marker)
			})
		})
	}
	t.Run("upload refused", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			inst := r.seed(show, nil, ep1)[0]
			r.script(unreadable)
			if j := r.uploaded(r.engine(), inst, uploadOf(r.firstItem(inst), marker+".srt", srtBytes)); j.Outcome != status.Failed {
				t.Fatalf("upload job %v, want Failed", j.Outcome)
			}
			r.logsHoldNo(marker)
		})
	})
}

// logsHoldNo fails the test when a logged message or attribute holds sub.
func (r *rig) logsHoldNo(sub string) {
	r.t.Helper()
	for _, rec := range r.logs.Records() {
		if strings.Contains(rec.Message, sub) {
			r.t.Errorf("message %q holds %s", rec.Message, sub)
		}
		rec.Attrs(func(a slog.Attr) bool {
			if strings.Contains(a.Value.String(), sub) {
				r.t.Errorf("%s: %s=%s holds %s", rec.Message, a.Key, a.Value, sub)
			}
			return true
		})
	}
}
