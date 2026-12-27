package search

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/cplieger/subflux/internal/episodematch"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/archive"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
)

// aligned is one fetched payload judged for its trial's item: the aligned
// subtitle with the flags and facts it is delivered with, or the refusal
// its attempt row records and the error behind it.
type aligned struct {
	cause   error
	refusal string
	syncsched.Aligned
	facts rank.Facts
	flags language.Flags
}

// errNoMember is choose's answer when 8.11 gives the item no member.
var errNoMember = errtext.New("no member is the item's")

// alignPayload decompresses payload, takes the item's member when it is an
// archive (8.11; bytes that are no archive are a single name) and aligns
// it into out. Its error is ctx's, or an Align failure that is no refusal.
func (e *Engine) alignPayload(ctx context.Context, t *trial, j *judged, payload []byte, out *aligned) error {
	*out = aligned{facts: j.facts, flags: j.cand.Flags}
	b, err := archive.Decompress(payload)
	if err != nil {
		out.refusal, out.cause = RefusalFormatUnsupported, err
		return nil
	}
	var ch episodematch.Choice
	var chosen bool
	member, err := archive.Extract(b, func(names []string) (int, error) {
		ch, chosen = t.choose(j.cand, names), true
		if ch.Member >= 0 {
			return ch.Member, nil
		}
		return 0, errNoMember
	})
	switch {
	case errors.Is(err, archive.ErrNotArchive):
		return e.alignOne(ctx, t, j, b, out, RefusalDifferentCut)
	case len(ch.Compare) > 0:
		out.facts.EpisodeByNumber = ch.ByNumber
		return e.compare(ctx, t, j, b, ch.Compare, out)
	case err != nil:
		out.refusal, out.cause = packRefusal(chosen, ch.Refusal), err
		return nil
	}
	out.facts.EpisodeByNumber = ch.ByNumber
	out.flags = t.members[ch.Member].flags
	cut := RefusalDifferentCut
	if ch.ByNumber && len(t.members) > 1 {
		cut = RefusalDifferentEpisode
	}
	return e.alignOne(ctx, t, j, member, out, cut)
}

// alignOne aligns data into out with the plan out's facts and the pair's
// variant give; cut spells an ErrDifferentCut.
func (e *Engine) alignOne(ctx context.Context, t *trial, j *judged, data []byte, out *aligned, cut string) error {
	a, err := e.deps.Aligner.Align(ctx, t.r.inst.ID, data, j.cand.Lang, timing.Plan(out.facts, t.want.variant, e.timing))
	out.Aligned = a
	switch refusal := alignRefusal(err, cut); {
	case refusal != "":
		out.refusal, out.cause = refusal, err
	case err != nil && !errors.Is(err, syncsched.ErrSyncFailed):
		return err
	}
	return nil
}

// alignRefusal spells an Align error that refuses the attempt, "" for
// none; cut spells ErrDifferentCut.
func alignRefusal(err error, cut string) string {
	switch {
	case errors.Is(err, syncsched.ErrDifferentCut):
		return cut
	case errors.Is(err, timing.ErrFormatUnsupported):
		return RefusalFormatUnsupported
	}
	return ""
}

// packRefusal spells an archive that gave the item nothing: 8.11's count
// rule or an undetermined order when choose refused so, else the
// archive's refusal.
func packRefusal(chosen bool, r episodematch.Refusal) string {
	switch {
	case !chosen:
	case r == episodematch.EpisodeCount:
		return RefusalEpisodeCount
	case r == episodematch.OrderUndetermined:
		return RefusalOrderUndetermined
	}
	return RefusalFormatUnsupported
}

// maxCompared bounds the members one comparison aligns.
const maxCompared = 8

// comparison is what measuring members said: the most confident fit, the
// first member left unmeasured, -1 for none of either, and why a member was
// left so, was refused by the reference or could not be read.
type comparison struct {
	fit                      syncsched.Aligned
	unmeasured, off, damaged error
	best, open               int
}

// compare measures members against the reference, in the order of their
// paths, so that no outcome rests on the archive's, and takes the most
// confident fit into out; one trial whatever their number. A fit that is not verified
// never wins beside an unmeasured member, which may be the right one, unless
// t is sure of them all: then it does, and with no fit the first unmeasured
// member is aligned as a single one would be.
func (e *Engine) compare(ctx context.Context, t *trial, j *judged, b []byte, members []int, out *aligned) error {
	different, undetermined := RefusalDifferentEpisode, RefusalOrderUndetermined
	film := t.r.subject.kind == media.Movie
	if film {
		different, undetermined = RefusalDifferentCut, RefusalFileUndetermined
	}
	members = slices.SortedStableFunc(slices.Values(members), func(i, j int) int { return strings.Compare(t.members[i].path, t.members[j].path) })
	r, err := e.measureAll(ctx, t, j, b, members)
	switch {
	case err != nil:
		return err
	case r.best >= 0 && (r.open < 0 || t.sure || r.fit.Outcome.Verdict == timing.Verified):
		out.Aligned, out.flags = r.fit, t.members[r.best].flags
	case r.open >= 0 && t.sure:
		return e.alignMember(ctx, t, j, b, r.open, out)
	case r.open >= 0 && (film || r.best >= 0 || r.off == nil):
		out.refusal, out.cause = undetermined, r.unmeasured
	case r.off != nil:
		out.refusal, out.cause = different, r.off
	default:
		out.refusal, out.cause = RefusalFormatUnsupported, r.damaged
	}
	return nil
}

// alignMember aligns member m of a film's archive b as a single one.
func (e *Engine) alignMember(ctx context.Context, t *trial, j *judged, b []byte, m int, out *aligned) error {
	data, err := archive.Extract(b, func([]string) (int, error) { return m, nil })
	if err != nil {
		out.refusal, out.cause = RefusalFormatUnsupported, err
		return nil
	}
	out.flags = t.members[m].flags
	return e.alignOne(ctx, t, j, data, out, RefusalDifferentCut)
}

// errNoReference and errTooMany are why a member was left unmeasured.
var (
	errNoReference = errtext.New("no reference track measured the archive's file")
	errTooMany     = errtext.New("the archive holds more equal files than one comparison measures")
)

// measureAll measures at most maxCompared of members. A failed read of the
// reference is the video's, not the member's, so it ends the measuring.
func (e *Engine) measureAll(ctx context.Context, t *trial, j *judged, b []byte, members []int) (comparison, error) {
	r := comparison{best: -1, open: -1}
	leave := func(m int, why error) {
		if r.open < 0 {
			r.open, r.unmeasured = m, why
		}
	}
	for k, m := range members {
		if k == maxCompared {
			leave(m, errTooMany)
			break
		}
		data, err := archive.Extract(b, func([]string) (int, error) { return m, nil })
		if err != nil {
			r.damaged = err
			continue
		}
		a, err := e.deps.Aligner.Align(ctx, t.r.inst.ID, data, j.cand.Lang, timing.Decision{Action: timing.ActionReference})
		failed := errors.Is(err, syncsched.ErrSyncFailed)
		switch {
		case errors.Is(err, syncsched.ErrDifferentCut):
			r.off = err
		case errors.Is(err, timing.ErrFormatUnsupported):
			r.damaged = err
		case err != nil && !failed:
			return r, err
		case a.Outcome.Method == timing.MethodNone:
			leave(m, cmp.Or(err, errNoReference))
			if failed {
				return r, nil
			}
		case r.best < 0 || a.Outcome.Confidence > r.fit.Outcome.Confidence:
			r.best, r.fit = m, a
		}
	}
	return r, nil
}

// choose is the trial's member among an archive's gated names (8.12), which
// it reads into t.members: film's for a movie, a single name for an episode's
// one-member archive, else Select's choice. A barred member is never chosen.
func (t *trial) choose(c *provider.Candidate, names []string) episodematch.Choice {
	t.members, t.sure = make([]member, len(names)), false
	for i, n := range names {
		t.members[i] = readMember(t.r.subject.titles, c, n)
	}
	switch {
	case t.r.subject.kind == media.Movie:
		return t.film()
	case len(t.members) == 1:
		return t.single(c)
	}
	return t.selectMembers(c)
}

// barred reports whether m is never taken: a side track, or one whose name
// gives it another language than the candidate's.
func (t *trial) barred(m *member) bool {
	return m.speaks == speaksOther || m.sideTrack(t.r.subject.titles)
}

// film is a movie's member: the one that says most surely that it is the
// film, or every one that says so equally, to compare. t.sure is set when
// each of those is the whole film, so that one of them is taken even when
// nothing is measured. A person's pick keeps a file for another disc or year.
func (t *trial) film() episodematch.Choice {
	s := &t.r.subject
	var top []int
	var best [3]int
	for i := range t.members {
		m := &t.members[i]
		class, own := s.film(m)
		if d := m.disc(); t.barred(m) || !m.flags.Serves(t.want.variant) || !t.manual && (class == filmOther || d != "" && d != s.disc) {
			continue
		}
		key := [3]int{int(class), 0, int(m.speaks)}
		if own {
			key[1] = 1
		}
		switch slices.Compare(key[:], best[:]) {
		case 1:
			top, best = append(top[:0], i), key
		case 0:
			top = append(top, i)
		}
	}
	switch len(top) {
	case 0:
		return noMember
	case 1:
		return episodematch.Choice{Member: top[0]}
	}
	parts := slices.ContainsFunc(top, func(i int) bool { return t.members[i].numbered() })
	t.sure = t.manual || best[0] >= int(filmNearYear) && !parts
	return episodematch.Choice{Member: -1, Compare: top}
}

var noMember = episodematch.Choice{Member: -1, Refusal: episodematch.NoMember}

// single decides an episode's one-member archive as a single name (8.3):
// c named as its member passes identify as a bare file would (OK on an
// automatic trial, not contradicted on a manual one), its Covers or name
// place it on the trial's item (Covers in another scheme only on a manual
// trial, identify leaving them unconfirmed), and the member's flags serve the pair and
// its name no other language. The
// count rule, which reads packs of two or more members, never applies: a
// one-episode ZIP would fail it.
func (t *trial) single(c *provider.Candidate) episodematch.Choice {
	s := &t.r.subject
	m := &t.members[0]
	if t.barred(m) || !m.flags.Serves(t.want.variant) {
		return noMember
	}
	it := &s.series.Items[s.index[t.item]]
	if episodematch.InOtherSeason(it, m.path) {
		return noMember
	}
	named := *c
	named.Release = m.name
	if got, _ := identify(s, &named); got == identityContradicted || !t.manual && got != identityOK {
		return noMember
	}
	if readsCovers(c) {
		if s.sharesScheme(c.Covers) && !holds(c.Covers, s.numbers[t.item]) {
			return noMember
		}
		return episodematch.Choice{Member: 0}
	}
	ser := s.seriesIn(c.Lang)
	id := episodematch.Identify(&ser, s.index[t.item], m.path)
	if id.Refuted {
		return noMember
	}
	return episodematch.Choice{Member: 0, ByNumber: id.ByNumber}
}

// surest are the members' indices, those that state the candidate's language
// first, then by path, so that the first of equals is no matter of how the
// archive was packed.
func (t *trial) surest() []int {
	out := make([]int, len(t.members))
	for i := range out {
		out[i] = i
	}
	slices.SortStableFunc(out, func(i, j int) int {
		a, b := &t.members[i], &t.members[j]
		return cmp.Or(cmp.Compare(b.speaks, a.speaks), strings.Compare(a.path, b.path))
	})
	return out
}

// selectMembers runs Select over the members for the trial's item, less
// every barred one, its choice in the archive's indices.
func (t *trial) selectMembers(c *provider.Candidate) episodematch.Choice {
	var members []episodematch.Member
	var index []int
	for _, i := range t.surest() {
		if m := &t.members[i]; !t.barred(m) {
			members = append(members, episodematch.Member{Name: m.path, Flags: m.flags})
			index = append(index, i)
		}
	}
	ch := episodematch.Select(&episodematch.Input{
		Series: t.r.subject.seriesIn(c.Lang), Members: members, Item: t.r.subject.index[t.item],
		Variant: t.want.variant, Manual: t.manual,
	})
	if ch.Member >= 0 {
		ch.Member = index[ch.Member]
	}
	for k, m := range ch.Compare {
		ch.Compare[k] = index[m]
	}
	return ch
}

// boundedBase is name's last path element under rank's name bound.
func boundedBase(name string) string {
	return rank.Bound(name[strings.LastIndexAny(name, `/\`)+1:])
}
