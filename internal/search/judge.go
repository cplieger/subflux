package search

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/cplieger/subflux/internal/episodematch"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/sites"
	"github.com/cplieger/subflux/internal/store"
)

// want is one subtitle that is searched for.
type want struct {
	store.Speech
	tag     language.Tag
	variant language.Variant
}

func wantOf(s store.Speech) want {
	w := want{Speech: s, variant: language.Standard}
	w.tag, _ = language.Parse(s.Lang)
	switch s.Kind {
	case library.Forced:
		w.variant = language.Forced
	case library.SDH:
		w.variant = language.HI
	}
	return w
}

// offer is a candidate of a site, judged for one want.
type offer struct {
	site  *sites.Site
	cand  *provider.Candidate
	why   Why // empty: it may be taken without a person
	key   string
	grade language.Grade
	facts rank.Facts
	fit   rank.Fit
	place int // in the site's answer
}

// keyOf names a candidate at its site without saying what the site calls it.
func keyOf(s *sites.Site, c *provider.Candidate) string {
	sum := sha256.Sum256([]byte(string(s.Entry.ID) + "\x00" + c.Ref.Token()))
	return hex.EncodeToString(sum[:])
}

// halved is the release of a video that was cut in two to fit on discs.
var halved = regexp.MustCompile(`(?i)[ ._\-\[(]cd ?[1-9](?:[ ._\-\])]|$)`)

// judge says what c is worth for w. False is a candidate for something else.
func (r *run) judge(w *want, s *sites.Site, c *provider.Candidate, place int) (offer, bool) {
	id := identify(&r.subject, c)
	grade := r.set.Languages.Grade(w.tag, c.Lang)
	if id == identityContradicted || !c.Flags.Serves(w.variant) || grade.Class == language.ClassUnrelated {
		return offer{}, false
	}
	o := offer{site: s, cand: c, grade: grade, place: place, key: keyOf(s, c)}
	o.facts = rank.Compare(r.release, r.video.Tracks.FPS, rank.Read(c.Release, r.subject.kind), c.FPS, c.MatchedBy, id == identityOK)
	o.facts.EpisodeByNumber = r.subject.kind == media.Episode && !c.Placed && !r.subject.certain(c.Release, r.query.Video)
	o.fit = rank.FitOf(o.facts)
	switch {
	case id == identityUnconfirmed:
		o.why = Unconfirmed
	case id == identityPartial, halved.MatchString(c.Release):
		o.why = PartOnly
	case !r.set.Languages.Automatic(grade):
		o.why = OtherForm
	case o.fit == rank.Conflict && o.facts.Cut == rank.Differs:
		o.why = OtherCut
	case o.fit == rank.Conflict:
		o.why = BeforeRelease
	case o.fit < r.set.least(w.tag):
		o.why = TooFar
	}
	return o, true
}

// before orders offers: what may be taken without a person first, then the
// nearest language, a person's work before a machine's, the kind that was asked
// for and nothing more, the nearest release, and what is left to tell them apart.
func (w *want) before(a, b *offer) int {
	return cmp.Or(
		first(a.why == "", b.why == ""),
		cmp.Compare(a.grade.Class, b.grade.Class),
		first(!a.cand.MachineTranslated, !b.cand.MachineTranslated),
		cmp.Compare(a.grade.Closeness, b.grade.Closeness),
		first(a.cand.Flags == w.variant.Flags(), b.cand.Flags == w.variant.Flags()),
		cmp.Compare(b.fit, a.fit),
		first(a.facts.Rate != rank.Differs, b.facts.Rate != rank.Differs),
		first(a.facts.Service == rank.Same, b.facts.Service == rank.Same),
		first(a.facts.Cut == rank.Same, b.facts.Cut == rank.Same),
		cmp.Compare(a.site.Priority, b.site.Priority),
		strings.Compare(string(a.site.Entry.ID), string(b.site.Entry.ID)),
		cmp.Compare(a.place, b.place),
	)
}

func first(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

// member is the file of an archive that serves w, -1 for none. Its name gives
// neither another language nor another kind. Where several do, it must name the
// film, since an archive can hold more than one; a person takes the first.
func (w *want) member(titles []string, c *provider.Candidate, names []string, person bool) int {
	var serve, named []int
	for i, n := range names {
		n = rank.Bound(n[strings.LastIndexAny(n, `/\`)+1:])
		if otherLanguage(n, c.Lang) || !provider.Flags(c.Flags, titles, n).Serves(w.variant) {
			continue
		}
		serve = append(serve, i)
		if fit, _ := fitRelease(titles, n); fit == fitNamed {
			named = append(named, i)
		}
	}
	switch {
	case len(named) > 0:
		return named[0]
	case len(serve) == 1, len(serve) > 1 && person:
		return serve[0]
	}
	return -1
}

// episode is the file of an archive that serves w for the episodes of the video,
// -1 for none, and whether nothing but a number says so. video is the release of
// the video.
func (w *want) episode(s *subject, c *provider.Candidate, names []string, video string, person bool) (file int, byNumber bool) {
	var members []episodematch.Member
	var at []int // where each of them is in names
	for i, n := range names {
		folder := n[:strings.LastIndexAny(n, `/\`)+1]
		n = rank.Bound(n[len(folder):])
		if !otherLanguage(n, c.Lang) && !halved.MatchString(n) {
			members, at = append(members, episodematch.Member{Name: folder + n, Flags: provider.Flags(c.Flags, s.titles, n)}), append(at, i)
		}
	}
	if len(names) > 1 && len(s.episodes) == 1 {
		got := s.series.Pick(s.episodes[0], members, w.variant, person)
		if got.Member < 0 {
			return -1, false
		}
		return at[got.Member], got.ByNumber && !s.certain(members[got.Member].Name, video)
	}
	// One file, or a video of several episodes, which no file for one of them fits.
	for i, m := range members {
		if m.Flags.Serves(w.variant) && s.placed(m.Name) == identityOK {
			return at[i], !s.certain(m.Name, video) && (len(names) > 1 || !s.certain(c.Release, video))
		}
	}
	return -1, false
}

// otherLanguage reports whether name, such as "Film.fr.srt", gives it another
// language than lang. Only what has a two-letter code counts, in small letters:
// "dts" is the code of a language too, and "Dr.No.srt" is a title.
func otherLanguage(name string, lang language.Tag) bool {
	parts := strings.Split(strings.TrimSuffix(name, filepath.Ext(name)), ".")
	for _, p := range slices.Backward(parts[1:]) {
		if language.ReadFlags(p) != (language.Flags{}) {
			continue
		}
		base, _, _ := strings.Cut(p, "-")
		got, ok := language.ReadFilename(p)
		if !ok || base != strings.ToLower(base) || len(baseOf(got)) != 2 {
			return false
		}
		// Portuguese says nothing against that of Brazil, but that of Portugal does.
		return baseOf(got) != baseOf(lang) || got != lang && got.String() != baseOf(got) && lang.String() != baseOf(lang)
	}
	return false
}

// baseOf is the language without its country or script.
func baseOf(t language.Tag) string {
	base, _, _ := strings.Cut(t.String(), "-")
	return base
}
