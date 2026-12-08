package arr

import (
	"strconv"

	"github.com/cplieger/arrapi/v3"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Native is an arr integer id's NativeID, its canonical decimal.
func Native(id int) mediasource.NativeID { return mediasource.NativeID(strconv.Itoa(id)) }

// External is an arr's TVDB or TMDB id as an external id, 0 (unknown) when
// media.ValidExternalID refuses it.
func External(id int) uint64 {
	if id < 1 || !media.ValidExternalID(uint64(id)) {
		return 0
	}
	return uint64(id)
}

// ID is the arr id ref names under kind. Another kind, or an id that is not
// a positive canonical decimal, is Protocol: no arr root has it, and an
// absent answer would read as a deletion.
func ID(ref mediasource.NativeRef, kind media.Kind) (int, error) {
	id, err := strconv.Atoi(string(ref.ID))
	if ref.Kind != kind || err != nil || id < 1 || Native(id) != ref.ID {
		return 0, &mediasource.SourceError{Cause: mediasource.Protocol, Err: errtext.Errorf("root %s of kind %d is not an arr id of kind %d", ref.ID.Shown(), ref.Kind, kind)}
	}
	return id, nil
}

// Tags keys every tag by its decimal id; the Set matches its labels.
func Tags(tags []arrapi.Tag) map[mediasource.TagRef]string {
	out := make(map[mediasource.TagRef]string, len(tags))
	for _, t := range tags {
		out[mediasource.TagRef(Native(t.ID))] = t.Label
	}
	return out
}
