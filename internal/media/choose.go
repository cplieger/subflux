package media

// Choose keys an item by the id of n.Scheme, the scheme its root is
// identified by, and no other: an episode with its season and episode, a
// movie with neither. An id ValidExternalID refuses counts as unknown. False
// means unidentified: a zero or unknown kind, n.Scheme None or its id
// unknown, an episode number ValidEpisodeNumber refuses, or a movie with a
// season or episode.
func Choose(kind Kind, ids ExternalIDs, n Numbering) (Key, bool) {
	id, ok := ids.Of(n.Scheme)
	if !ok {
		return Key{}, false
	}
	switch kind {
	case Episode:
		season, sok := toUint16(n.Season)
		episode, eok := toUint16(n.Episode)
		if !sok || !eok {
			return Key{}, false
		}
		return Key{root: RootKey{kind: Episode, scheme: n.Scheme, id: id}, season: season, episode: episode}, true
	case Movie:
		if n.Season == 0 && n.Episode == 0 {
			return Key{root: RootKey{kind: Movie, scheme: n.Scheme, id: id}}, true
		}
	}
	return Key{}, false
}

// Of is e's id for s, false when s is None or the id is unknown or refused
// by ValidExternalID.
func (e ExternalIDs) Of(s Scheme) (uint64, bool) {
	var id uint64
	switch s {
	case TVDB:
		id = e.TVDB
	case TMDB:
		id = e.TMDB
	case IMDb:
		id = e.IMDb
	default:
		return 0, false
	}
	return id, ValidExternalID(id)
}

// toUint16 checks the int before converting it, so no number wraps into range.
func toUint16(n int) (uint16, bool) {
	if !ValidEpisodeNumber(n) {
		return 0, false
	}
	return uint16(n), true //nolint:gosec // G115: ValidEpisodeNumber bounds n to 0..65,535
}
