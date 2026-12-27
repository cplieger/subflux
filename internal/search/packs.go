package search

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/cplieger/subflux/internal/episodematch"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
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
		switch {
		case ch.Member >= 0:
			return ch.Member, nil
		case len(ch.Compare) > 0:
			return ch.Compare[0], nil
		}
		return 0, errNoMember
	})
	switch {
	case errors.Is(err, archive.ErrNotArchive):
		return e.alignOne(ctx, t, j, b, out, RefusalDifferentCut)
	case err != nil && len(ch.Compare) == 0:
		out.refusal, out.cause = packRefusal(chosen, ch.Refusal), err
		return nil
	}
	out.facts.EpisodeByNumber = ch.ByNumber
	if len(ch.Compare) == 0 {
		out.flags = t.memberFlags(j.cand, ch.Member)
		cut := RefusalDifferentCut
		if ch.ByNumber && len(t.names) > 1 {
			cut = RefusalDifferentEpisode
		}
		return e.alignOne(ctx, t, j, member, out, cut)
	}
	return e.compare(ctx, t, j, b, ch.Compare, out)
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

// compare aligns every member of members against the reference and takes the
// most confident one into out; one trial whatever their number. A fit that is
// not verified never wins beside a member left unmeasured, which may be the
// episode, and a failed read of the reference is the video's, so it ends the
// comparison. With none taken, the refusal is different_episode when the
// reference refused a member, order_undetermined when one was unmeasured,
// else format_unsupported.
func (e *Engine) compare(ctx context.Context, t *trial, j *judged, b []byte, members []int, out *aligned) error {
	best, unmeasured := -1, false
	var fit syncsched.Aligned
	for _, m := range members {
		a, refusal, err := e.measure(ctx, t, j, b, m)
		switch {
		case refusal == "" && err != nil:
			return err
		case refusal == "":
			if best < 0 || a.Outcome.Confidence > fit.Outcome.Confidence {
				best, fit = m, a
			}
			continue
		case out.refusal == "", refusal == RefusalDifferentEpisode, refusal == RefusalOrderUndetermined && out.refusal == RefusalFormatUnsupported:
			out.refusal, out.cause = refusal, err
		}
		unmeasured = unmeasured || refusal == RefusalOrderUndetermined
		if errors.Is(err, syncsched.ErrSyncFailed) {
			break
		}
	}
	switch {
	case best < 0:
	case unmeasured && fit.Outcome.Verdict != timing.Verified:
		out.refusal, out.cause = RefusalOrderUndetermined, errNoReference
	default:
		out.Aligned, out.flags = fit, t.memberFlags(j.cand, best)
		out.refusal, out.cause = refusalNone, nil
	}
	return nil
}

// errNoReference is measure's cause for a member nothing was measured for.
var errNoReference = errtext.New("no reference track measured the pack's member")

// measure aligns member m of the pack b. A member that is no fit has a
// refusal, order_undetermined when the reference did not measure it, with its
// cause; with no refusal, the error is as alignPayload's.
func (e *Engine) measure(ctx context.Context, t *trial, j *judged, b []byte, m int) (syncsched.Aligned, string, error) {
	data, err := archive.Extract(b, func([]string) (int, error) { return m, nil })
	if err != nil {
		return syncsched.Aligned{}, RefusalFormatUnsupported, err
	}
	a, err := e.deps.Aligner.Align(ctx, t.r.inst.ID, data, j.cand.Lang, timing.Decision{Action: timing.ActionReference})
	switch refusal := alignRefusal(err, RefusalDifferentEpisode); {
	case refusal != "":
		return a, refusal, err
	case err != nil && !errors.Is(err, syncsched.ErrSyncFailed):
		return a, "", err
	case a.Outcome.Method == timing.MethodNone:
		return a, RefusalOrderUndetermined, cmp.Or(err, errNoReference)
	}
	return a, "", nil
}

// choose is 8.11's member for the trial's item among an archive's gated
// names, which it keeps for compare: the first member serving the pair for
// a movie, a single name for an episode's one-member archive, else Select's
// choice; a member whose name gives another language is never chosen.
func (t *trial) choose(c *provider.Candidate, names []string) episodematch.Choice {
	t.names = make([]string, len(names))
	for i, n := range names {
		t.names[i] = boundedBase(n)
	}
	switch {
	case len(t.r.subject.index) == 0:
		for i := range t.names {
			if !namesOtherLanguage(t.names[i], c.Lang) && t.memberFlags(c, i).Serves(t.want.variant) {
				return episodematch.Choice{Member: i}
			}
		}
		return noMember
	case len(t.names) == 1:
		return t.single(c)
	}
	return t.selectMembers(c, t.names)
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
	if namesOtherLanguage(t.names[0], c.Lang) || !t.memberFlags(c, 0).Serves(t.want.variant) {
		return noMember
	}
	named := *c
	named.Release = t.names[0]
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
	id := episodematch.Identify(&ser, s.index[t.item], t.names[0])
	if id.Refuted {
		return noMember
	}
	return episodematch.Choice{Member: 0, ByNumber: id.ByNumber}
}

// selectMembers runs Select over names for the trial's item, less every
// name giving another language than c's, its choice in names' indices.
func (t *trial) selectMembers(c *provider.Candidate, names []string) episodematch.Choice {
	var members []episodematch.Member
	var index []int
	for i, n := range names {
		if !namesOtherLanguage(n, c.Lang) {
			members = append(members, episodematch.Member{Name: n, Flags: provider.Flags(c.Flags, t.r.subject.titles, n)})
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

// namesOtherLanguage reports whether a member's name gives it a language
// other than lang: its last dot segment before the extension past any flag
// word, its language subtag in lower case as a written tag's is, read by
// language.ReadFilename as a language with a two-letter code ("Film.fr.srt",
// "Film.fre.sdh.srt"). Only those count, because every three-letter ISO
// 639-3 code also reads ("Film.dts.srt" would be Dats), and a capitalised
// word ("Dr.No.srt") is a title's.
func namesOtherLanguage(name string, lang language.Tag) bool {
	segs := strings.Split(strings.TrimSuffix(name, filepath.Ext(name)), ".")
	for i := len(segs) - 1; i > 0; i-- {
		if language.ReadFlags(segs[i]) != (language.Flags{}) {
			continue
		}
		sub, _, _ := strings.Cut(segs[i], "-")
		if sub != strings.ToLower(sub) {
			return false
		}
		got, ok := language.ReadFilename(segs[i])
		return ok && len(baseLanguage(got)) == 2 && baseLanguage(got) != baseLanguage(lang)
	}
	return false
}

// baseLanguage is t's language subtag, so pt-BR and pt agree.
func baseLanguage(t language.Tag) string {
	base, _, _ := strings.Cut(t.String(), "-")
	return base
}

// memberFlags are member i's flags: the candidate's, and what its name says.
func (t *trial) memberFlags(c *provider.Candidate, i int) language.Flags {
	return provider.Flags(c.Flags, t.r.subject.titles, t.names[i])
}

// boundedBase is name's last path element under rank's name bound.
func boundedBase(name string) string {
	return rank.Bound(name[strings.LastIndexAny(name, `/\`)+1:])
}
