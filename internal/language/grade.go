package language

import "github.com/cplieger/langtag/v3"

// Grade judges have as an offer for target: how close it is and whether it
// may serve automatically, ignoring the close-varieties switch (Automatic
// applies it). Either tag zero grades Unrelated.
func (Policy) Grade(target, have Tag) Grade {
	if target == (Tag{}) || have == (Tag{}) {
		return Grade{Closeness: ClosenessUnrelated, Class: ClassUnrelated}
	}
	c := closenessOf(langtag.Prefer(target.t).Compare(have.t))
	return Grade{Closeness: c, Class: classOf(c, target.t.CoversScript(have.t), target.t.CoversRegion(have.t))}
}

// Automatic reports whether a grade lets subflux take the offer without a
// person: Exact always, Substitute while close varieties are on.
func (p Policy) Automatic(g Grade) bool {
	return g.Class == Exact || g.Class == Substitute && p.closeVarieties()
}

// closenessOf maps a langtag tier onto Closeness, OtherScript after
// Intelligible; shared literacy is Unrelated.
func closenessOf(t langtag.Tier) Closeness {
	switch t {
	case langtag.TierIdentical:
		return Identical
	case langtag.TierSameLanguage:
		return SameLanguage
	case langtag.TierOtherRegion:
		return OtherRegion
	case langtag.TierIntelligible:
		return Intelligible
	case langtag.TierOtherScript:
		return OtherScript
	default:
		return ClosenessUnrelated
	}
}

// classOf is the only place a closeness becomes a class: no automatic class
// crosses a script, and Exact also needs the offer to state the target's
// region or one inside it.
func classOf(c Closeness, coversScript, coversRegion bool) Class {
	switch {
	case c == ClosenessUnrelated:
		return ClassUnrelated
	case c == OtherScript || !coversScript:
		return ManualOnly
	case c <= SameLanguage && coversRegion:
		return Exact
	}
	return Substitute
}
