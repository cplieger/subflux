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
	// unread: refused, and a file tried did not unpack or parse.
	unread bool
	// failed: a reading of the video failed.
	failed bool
}

// errNoMember says that 8.11 gives the item no member.
var errNoMember = errtext.New("no member is the item's")

// opened is a payload without its compression and the archive it is, or why it
// is none.
type opened struct {
	archive pack
	err     error
	text    []byte
}

// pack is an opened *archive.Archive.
type pack interface {
	Names() []string
	Load(ctx context.Context, which ...int) error
	Read(i int) ([]byte, error)
}

// open opens payload.
func (e *Engine) open(ctx context.Context, payload []byte) opened {
	text, err := archive.Decompress(payload)
	if err != nil {
		return opened{err: err}
	}
	a, err := e.openArchive(ctx, text)
	return opened{archive: a, err: err, text: text}
}

// unknown reports whether err says nothing of the archive it was met at.
func unknown(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, archive.ErrReader)
}

// alignPayload takes the item's member of p when it is an archive (8.11; bytes
// that are no archive are a single name) and aligns it into out. Its error is
// ctx's, archive.ErrReader, or an Align failure that is no refusal.
func (e *Engine) alignPayload(ctx context.Context, t *trial, j *judged, p *opened, out *aligned) error {
	*out = aligned{facts: j.facts, flags: j.cand.Flags}
	switch {
	case errors.Is(p.err, archive.ErrNotArchive):
		return e.alignSingle(ctx, t, j, p.text, boundedBase(j.cand.Release), out)
	case p.err != nil:
		return out.damaged(ctx, p.err)
	}
	a := p.archive
	ch := t.choose(j.cand, a.Names())
	var err error
	switch {
	case len(ch.Compare) > 0:
		out.facts.EpisodeByNumber = ch.ByNumber
		err = e.compare(ctx, t, j, a, ch.Compare, out)
		if err == nil && ch.Doubtful {
			t.verify(out, RefusalOrderUndetermined)
		}
		return err
	case ch.Member < 0:
		out.refusal, out.cause = packRefusal(ch.Refusal), errNoMember
		return nil
	}
	member, err := readOne(ctx, a, ch.Member)
	if err != nil {
		return out.damaged(ctx, err)
	}
	out.facts.EpisodeByNumber = ch.ByNumber
	out.flags = t.members[ch.Member].flags
	switch {
	case len(t.members) == 1:
		return e.alignSingle(ctx, t, j, member, t.members[0].path, out)
	case ch.Doubtful:
		return e.alignDoubted(ctx, t, j, member, out, RefusalDifferentEpisode, RefusalOrderUndetermined)
	case ch.ByNumber:
		return e.alignOne(ctx, t, j, member, out, RefusalDifferentEpisode)
	}
	return e.alignOne(ctx, t, j, member, out, RefusalDifferentCut)
}

func readOne(ctx context.Context, a pack, m int) ([]byte, error) {
	if err := a.Load(ctx, m); err != nil {
		return nil, err
	}
	return a.Read(m)
}

// damaged refuses out for err, met at opening or reading an archive, or returns
// err when it says nothing of the archive.
func (a *aligned) damaged(ctx context.Context, err error) error {
	if unknown(ctx, err) {
		return err
	}
	a.refusal, a.cause, a.unread = RefusalFormatUnsupported, err, true
	return nil
}

// alignSingle is alignOne for a file that stands alone, named name. For an
// automatic run one that holds more episodes than the video, or a whole
// season, is another video's, and one in doubt has to be verified.
func (e *Engine) alignSingle(ctx context.Context, t *trial, j *judged, data []byte, name string, out *aligned) error {
	s := &t.r.subject
	if t.manual || s.kind != media.Episode {
		return e.alignOne(ctx, t, j, data, out, RefusalDifferentCut)
	}
	if _, _, seasons := episodematch.Seasons(boundedBase(name)); seasons || episodematch.Count(name) > s.holds() {
		out.refusal, out.cause = RefusalDifferentEpisode, errMore
		return nil
	}
	return e.alignDoubted(ctx, t, j, data, out, RefusalDifferentCut, s.doubt(j.cand, out.facts, t.item, name))
}

// alignDoubted is alignOne for a file whose name leaves doubt, "" for none:
// its timing is never skipped, and it is refused for doubt unless verified, so
// the audio, where it is on, is asked at once.
func (e *Engine) alignDoubted(ctx context.Context, t *trial, j *judged, data []byte, out *aligned, cut, doubt string) error {
	if doubt != "" && !t.manual {
		out.facts.EpisodeByNumber = true
		was := t.timing
		t.timing = e.timing
		defer func() { t.timing = was }()
	}
	err := e.alignOne(ctx, t, j, data, out, cut)
	if err == nil && doubt != "" {
		t.verify(out, doubt)
	}
	return err
}

// verify refuses out for doubt unless its timing was verified or a person
// picked it.
func (t *trial) verify(out *aligned, doubt string) {
	if !t.manual && out.refusal == refusalNone && out.Outcome.Verdict != timing.Verified {
		out.refusal, out.cause = doubt, errUnverified
		if out.failed {
			out.refusal = RefusalReferenceUnread
		}
	}
}

var (
	errMore       = errtext.New("the subtitle's name states more episodes than the video holds")
	errUnverified = errtext.New("the timing did not verify a subtitle whose name leaves doubt")
)

// alignOne aligns data into out with the plan out's facts and the pair's
// variant give; cut spells an ErrDifferentCut.
func (e *Engine) alignOne(ctx context.Context, t *trial, j *judged, data []byte, out *aligned, cut string) error {
	a, err := e.align(ctx, t.r.inst.ID, data, j.cand.Lang, timing.Plan(out.facts, t.want.variant, t.timing))
	out.Aligned, out.failed = a, errors.Is(err, syncsched.ErrSyncFailed)
	if t.manual && errors.Is(err, syncsched.ErrDifferentCut) {
		return nil // what a person picks is saved, and its verdict says so
	}
	switch refusal := alignRefusal(err, cut); {
	case refusal != "":
		out.refusal, out.cause, out.unread = refusal, err, refusal == RefusalFormatUnsupported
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
// rule, an undetermined order, or no member that can be read.
func packRefusal(r episodematch.Refusal) string {
	switch r {
	case episodematch.EpisodeCount:
		return RefusalEpisodeCount
	case episodematch.OrderUndetermined:
		return RefusalOrderUndetermined
	}
	return RefusalFormatUnsupported
}

// maxCompared bounds the members one comparison aligns, and maxLoads how often
// it has the archive read for them.
const (
	maxCompared = 32
	maxLoads    = 3
)

// maxNames bounds the bytes of an archive's names whose releases are read, which
// takes milliseconds for a long one. The names of a whole series are far below.
const maxNames = 256 << 10

// comparison is what measuring members said: the most confident fit, the
// first member left unmeasured, -1 for none of either, and why a member was
// left so, was refused by the reference or could not be read.
type comparison struct {
	fit syncsched.Aligned
	// cut is the most confident of the members the reference refused, at offAt.
	cut                      syncsched.Aligned
	offAt                    int
	unmeasured, off, damaged error
	best, open               int
	// failures are the members the reference could not be read for.
	failures int
	// failed: a member was left so by a failed reading of the video.
	failed bool
}

// compare measures members against the reference, the closer releases
// first, so that no outcome rests on the archive's, and takes the most
// confident fit into out; one trial whatever their number. A fit that is not verified
// never wins beside an unmeasured member, which may be the right one, unless
// t is sure of them all: then it does, and with no fit the first unmeasured
// member is aligned as a single one would be. When all of them are for another cut, a
// person's pick is the one that fits best.
func (e *Engine) compare(ctx context.Context, t *trial, j *judged, a pack, members []int, out *aligned) error {
	film := t.r.subject.kind == media.Movie
	members = slices.SortedStableFunc(slices.Values(members), t.closer)
	r, err := e.measureAll(ctx, t, j, a, members)
	switch {
	case err != nil:
		return err
	case r.best >= 0 && (r.open < 0 || t.sure || r.fit.Outcome.Verdict == timing.Verified):
		out.Aligned, out.flags, out.failed = r.fit, t.members[r.best].flags, r.failed
	case r.open >= 0 && t.sure:
		return e.alignMember(ctx, t, j, a, r.open, out)
	case r.open < 0 && r.offAt >= 0 && t.manual: // as alignOne saves a single one
		out.Aligned, out.flags = r.cut, t.members[r.offAt].flags
	default:
		out.refusal, out.cause = r.refusal(film)
	}
	out.unread = out.refusal != refusalNone && r.damaged != nil
	return nil
}

// refusal spells a comparison that gave the item nothing, and why.
func (r *comparison) refusal(film bool) (spelling string, cause error) {
	different, undetermined := RefusalDifferentEpisode, RefusalOrderUndetermined
	if film {
		different, undetermined = RefusalDifferentCut, RefusalFileUndetermined
	}
	switch {
	case r.open >= 0 && r.failed:
		return RefusalReferenceUnread, r.unmeasured
	case r.open >= 0 && (film || r.best >= 0 || r.off == nil):
		return undetermined, r.unmeasured
	case r.off != nil:
		return different, r.off
	}
	return RefusalFormatUnsupported, r.damaged
}

// alignMember aligns member m of the archive a as a single one.
func (e *Engine) alignMember(ctx context.Context, t *trial, j *judged, a pack, m int, out *aligned) error {
	data, err := readOne(ctx, a, m)
	if err != nil {
		return out.damaged(ctx, err)
	}
	out.flags = t.members[m].flags
	return e.alignOne(ctx, t, j, data, out, RefusalDifferentCut)
}

// errNoReference and errTooMany are why a member was left unmeasured.
var (
	errNoReference = errtext.New("no reference track measured the archive's file")
	errForced      = errtext.New("a forced subtitle has too few lines to compare")
	errTooMany     = errtext.New("the archive holds more equal files than one comparison measures")
)

// measureAll measures at most maxCompared of members, those the archive has no
// room for beside the others after them.
func (e *Engine) measureAll(ctx context.Context, t *trial, j *judged, from pack, members []int) (comparison, error) {
	r := comparison{best: -1, open: -1, offAt: -1}
	rest := members[:min(len(members), maxCompared)]
	for range maxLoads {
		if len(rest) == 0 || r.failures == maxFailures {
			break
		}
		var err error
		if rest, err = e.measure(ctx, t, j, from, rest, &r); err != nil {
			return r, err
		}
	}
	if len(rest) > 0 {
		r.leave(rest[0], archive.ErrTooMuch)
	}
	if len(members) > maxCompared {
		r.leave(members[maxCompared], errTooMany)
	}
	return r, nil
}

// maxFailures ends the measuring. A failed read of the reference is the
// video's, not the member's, and can last minutes, so the second one does; the
// first may be of a track that another member need not rest on.
const maxFailures = 2

// measure measures members into r, and answers those the archive had no room for.
func (e *Engine) measure(ctx context.Context, t *trial, j *judged, from pack, members []int, r *comparison) (large []int, err error) {
	if err := from.Load(ctx, t.unforced(members)...); err != nil {
		return nil, r.unread(ctx, err)
	}
	for _, m := range members {
		switch {
		case r.failures == maxFailures:
			r.leave(m, errTooMany)
			return nil, nil
		case t.members[m].flags.Forced:
			r.leave(m, errForced)
			continue
		}
		data, err := from.Read(m)
		switch {
		case errors.Is(err, archive.ErrTooMuch):
			large = append(large, m)
			continue
		case err != nil:
			r.damaged = err
			continue
		}
		a, err := e.align(ctx, t.r.inst.ID, data, j.cand.Lang, timing.Decision{Action: timing.ActionReference})
		if errors.Is(err, syncsched.ErrSyncFailed) && a.Outcome.Method == timing.MethodNone {
			r.failures++
		}
		if ended := r.note(m, a, err); ended != nil {
			return nil, ended
		}
	}
	return large, nil
}

// unforced are those of members that are measured.
func (t *trial) unforced(members []int) []int {
	return slices.DeleteFunc(slices.Clone(members), func(m int) bool { return t.members[m].flags.Forced })
}

// unread records err as the members' damage, or returns it when it says nothing
// of the archive.
func (r *comparison) unread(ctx context.Context, err error) error {
	if unknown(ctx, err) {
		return err
	}
	r.damaged = err
	return nil
}

// note records what aligning member m answered. Its error is Align's when it
// says nothing of the member.
func (r *comparison) note(m int, a syncsched.Aligned, err error) error {
	switch {
	case errors.Is(err, syncsched.ErrDifferentCut):
		if r.off = err; r.offAt < 0 || a.Outcome.Confidence > r.cut.Outcome.Confidence {
			r.offAt, r.cut = m, a
		}
	case errors.Is(err, timing.ErrFormatUnsupported):
		r.damaged = err
	case err != nil && !errors.Is(err, syncsched.ErrSyncFailed):
		return err
	case err != nil:
		r.leave(m, err)
		r.failed, r.unmeasured = true, err
	case a.Outcome.Method == timing.MethodNone:
		r.leave(m, errNoReference)
	case r.best < 0 || a.Outcome.Confidence > r.fit.Outcome.Confidence:
		r.best, r.fit = m, a
	}
	return nil
}

// leave records member m as unmeasured for why, the first one alone.
func (r *comparison) leave(m int, why error) {
	if r.open < 0 {
		r.open, r.unmeasured = m, why
	}
}

// choose is the trial's member among an archive's gated names (8.12), which
// it reads into t.members: film's for a movie, a single name for an episode's
// one-member archive, else Select's choice. A barred member is never chosen.
func (t *trial) choose(c *provider.Candidate, names []string) episodematch.Choice {
	t.members, t.sure = make([]member, len(names)), false
	read := 0
	for i, n := range names {
		m := readMember(t.r.subject.titles, c, n)
		if read += len(rank.Bound(m.name)); read <= maxNames { // one past it counts as the least close
			m.fit = rank.FitOf(rank.Compare(t.r.video, t.r.fps, rank.Read(m.name, t.r.subject.kind), 0, rank.ID, true))
		}
		t.members[i] = m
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

var noMember = episodematch.Choice{Member: -1, Refusal: episodematch.NoMember}

// film is a movie's member: the one that says most surely that it is the
// film, or every one that says so equally, to compare. t.sure is set when
// each of those is the whole film, so that one of them is taken even when
// nothing is measured.
func (t *trial) film() episodematch.Choice {
	var top []int
	var best filmKey
	for i := range t.members {
		key, ok := t.filmKey(&t.members[i])
		if !ok {
			continue
		}
		switch slices.Compare(key[:], best[:]) {
		case 1:
			top, best = append(top[:0], i), key
		case 0:
			top = append(top, i)
		}
	}
	parts := t.parts(top)
	switch {
	case len(top) == 0:
		return noMember
	case len(top) == 1 && (t.manual || !parts):
		return episodematch.Choice{Member: top[0]}
	}
	t.sure = t.manual || best[0] >= int(filmNearYear) && !parts
	return episodematch.Choice{Member: -1, Compare: top}
}

// filmKey orders a film's members: the class, whether the name itself holds
// the title, then what it says of the language.
type filmKey [3]int

// filmKey is m's, ok false when m is never taken. A person's pick keeps a
// file for another disc or year.
func (t *trial) filmKey(m *member) (key filmKey, ok bool) {
	s := &t.r.subject
	class, own := s.film(m)
	if t.barred(m) || !m.flags.Serves(t.want.variant) || !t.manual && (class == filmOther || m.disc() != s.disc) {
		return filmKey{}, false
	}
	key = filmKey{int(class), 0, int(m.speaks)}
	if own {
		key[1] = 1
	}
	return key, true
}

// parts reports whether one of top may be a part of a text cut in several:
// it ends in a digit, and another of the archive's in another one.
func (t *trial) parts(top []int) bool {
	numbers := map[string]bool{}
	for i := range t.members {
		numbers[t.members[i].part(t.r.subject.titles)] = true
	}
	delete(numbers, "")
	return len(numbers) > 1 && slices.ContainsFunc(top, func(i int) bool { return t.members[i].part(t.r.subject.titles) != "" })
}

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
	ser := s.seriesIn(c.Lang)
	id := episodematch.Identify(&ser, s.index[t.item], m.path)
	if !id.Titled && episodematch.InOtherFolder(&ser.Items[s.index[t.item]], m.path) {
		return noMember
	}
	named := *c
	named.Release = m.name
	n := s.numbers[t.item] // a foreign one is picked by hand, and no name or cover numbers it
	if got, _ := identify(s, &named); got == identityContradicted && !n.Foreign() || !t.manual && got != identityOK {
		return noMember
	}
	if readsCovers(c) {
		if !n.Foreign() && s.sharesScheme(c.Covers) && !holds(c.Covers, n) {
			return noMember
		}
		return episodematch.Choice{Member: 0}
	}
	if id.Refuted {
		return noMember
	}
	return episodematch.Choice{Member: 0, ByNumber: id.ByNumber}
}

// closer orders members i and j by how well their releases fit the video,
// then by path, so that the first of equals is no matter of how the archive
// was packed.
func (t *trial) closer(i, j int) int {
	a, b := &t.members[i], &t.members[j]
	return cmp.Or(cmp.Compare(b.fit, a.fit), strings.Compare(a.path, b.path))
}

// surest are the members' indices, those that state the candidate's language
// first, then the closer.
func (t *trial) surest() []int {
	out := make([]int, len(t.members))
	for i := range out {
		out[i] = i
	}
	slices.SortStableFunc(out, func(i, j int) int {
		return cmp.Or(cmp.Compare(t.members[j].speaks, t.members[i].speaks), t.closer(i, j))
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
	_, _, span := episodematch.Seasons(boundedBase(c.Release))
	ch := episodematch.Select(&episodematch.Input{
		Series: t.r.subject.seriesIn(c.Lang), Members: members, Item: t.r.subject.index[t.item],
		Variant: t.want.variant, Manual: t.manual, Holds: t.r.subject.holds(), Span: span,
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
