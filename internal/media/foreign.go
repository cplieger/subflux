package media

// ForeignSeason is where the seasons of keys begin that hold an episode's own id. No series
// has so many.
const ForeignSeason = 1 << 15

// ByID is the numbering that keys an episode which s's own list lacks, such as one of a DVD
// order alone: by its id in s, which is the same in whatever order a source shows the series.
// False for an id no key holds.
func ByID(s Scheme, id uint64) (Numbering, bool) {
	if s == None || id == 0 || id >= 1<<31 {
		return Numbering{}, false
	}
	return Numbering{Scheme: s, Season: ForeignSeason + int(id>>16), Episode: int(id & 0xffff)}, true
}

// Foreign reports whether n is ByID's, and so no number to show or to ask a site for.
func (n Numbering) Foreign() bool { return n.Season >= ForeignSeason }
