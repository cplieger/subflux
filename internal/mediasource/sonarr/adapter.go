package sonarr

import (
	"cmp"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/arrapi/v3"
	arrsonarr "github.com/cplieger/arrapi/v3/sonarr"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
)

// capabilities are Episode roots with Changes, Rescan and Posters, listed
// in one read, Orders where the engine lists series orders, and Tags and
// Folders.
func capabilities(f arrsonarr.Features) mediasource.Capabilities {
	return mediasource.Capabilities{
		Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {
			Changes: true, Rescan: true, Posters: true, Orders: f.SeriesOrders, Listing: mediasource.ListConsistent,
		}},
		Tags: true, Folders: true,
	}
}

// Probe is arrapi's Info: a fresh detection, which fails for another
// application or an unreadable API. Sonarr reports no stable instance id,
// so Instance is "".
func (a *Adapter) Probe(ctx context.Context) (mediasource.Probe, error) {
	info, err := a.c.Info(ctx)
	if err != nil {
		return mediasource.Probe{}, arr.Classify(err)
	}
	a.version.Note(a.log, info.Version, info.API)
	return mediasource.Probe{Version: info.Version, Capabilities: capabilities(info.Features)}, nil
}

// Items reads the series list, then each series' episodes, in list order,
// through one pinned server version, yielding one root per series. A failed
// series list fails the call; a failed episode read reports that series to
// unread and the walk goes on, except a server change, which fails the call
// so no item read from another version is yielded. A completed walk logs
// when the read's build turns unverified or verified again (noteBuild).
func (a *Adapter) Items(ctx context.Context, _ []media.Kind, yield func(mediasource.Root, []mediasource.Item) error, unread mediasource.Unread) error {
	p, err := a.c.Pin(ctx)
	if err != nil {
		return arr.Classify(err)
	}
	series, err := p.Series(ctx)
	if err != nil {
		return arr.Classify(err)
	}
	unverified := unverifiedBuild(p.Info())
	var unknown int
	for i := range series {
		s := &series[i]
		eps, err := p.EpisodesWithFiles(ctx, s.ID)
		switch {
		case err == nil:
			r := a.root(s, unverified)
			if r.Unidentified == mediasource.ReasonSchemeUnknown {
				unknown++
			}
			if yerr := yield(r, items(&r, s, eps)); yerr != nil {
				return yerr
			}
		case ctx.Err() != nil || errors.As(err, new(*arrapi.ServerChangedError)):
			return arr.Classify(err)
		default:
			if uerr := unread.Root(mediasource.NativeRef{ID: arr.Native(s.ID), Kind: media.Episode}, arr.Classify(err)); uerr != nil {
				return uerr
			}
		}
	}
	a.noteBuild(unverified, p.Info().Version, unknown)
	return nil
}

// noteBuild logs a completed walk's build when its verification differs
// from the last walk's: a Warn naming an unverified build and the series it
// left scheme_unknown, an Info when the build is verified again. Until the
// store raises Root.Unverified as a condition, this is its only signal.
func (a *Adapter) noteBuild(unverified, version string, unknown int) {
	prev := a.unverified.Swap(&unverified)
	switch {
	case prev == nil && unverified == "", prev != nil && *prev == unverified:
	case unverified != "":
		a.log.Warn("Sonarr build is not one subflux is verified on; series with a TMDB id are left unidentified until this build is recorded and the verified build raised",
			"version", unverified, "verified", verifiedV5, "scheme_unknown", unknown)
	default:
		a.log.Info("Sonarr build is verified again; series are keyed by TVDB", "version", version)
	}
}

// Root reads one series and its episodes fresh through one pinned server
// version; a series the server answers absent is false.
func (a *Adapter) Root(ctx context.Context, ref mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
	id, err := arr.ID(ref, media.Episode)
	if err != nil {
		return mediasource.Root{}, nil, false, err
	}
	p, err := a.c.Pin(ctx)
	if err != nil {
		return mediasource.Root{}, nil, false, arr.Classify(err)
	}
	s, found, err := p.SeriesByID(ctx, id)
	switch {
	case err != nil:
		return mediasource.Root{}, nil, false, arr.Classify(err)
	case !found:
		return mediasource.Root{}, nil, false, nil
	}
	eps, err := p.EpisodesWithFiles(ctx, id)
	if err != nil {
		return mediasource.Root{}, nil, false, arr.Classify(err)
	}
	r := a.root(&s, unverifiedBuild(p.Info()))
	its := items(&r, &s, eps)
	return r, its, true, nil
}

// Changes answers the series whose files changed since c (arr.Changes).
func (a *Adapter) Changes(ctx context.Context, c mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error) {
	return arr.Changes(ctx, a.history, c, a.log)
}

// changeKinds are the history events that change a series' files.
var changeKinds = []arrsonarr.EventType{
	arrsonarr.EventDownloadImported, arrsonarr.EventFolderImported,
	arrsonarr.EventFileRenamed, arrsonarr.EventFileDeleted,
}

func (a *Adapter) history(ctx context.Context, since time.Time) ([]arr.Record, error) {
	recs, err := a.c.HistorySince(ctx, since, changeKinds...)
	if err != nil {
		return nil, err
	}
	out := make([]arr.Record, 0, len(recs))
	for i := range recs {
		r := &recs[i]
		if r.SeriesID <= 0 {
			continue
		}
		out = append(out, arr.Record{Date: r.Date, ID: r.ID, Root: mediasource.NativeRef{ID: arr.Native(r.SeriesID), Kind: media.Episode}})
	}
	return out, nil
}

// Tags are Sonarr's tags by id.
func (a *Adapter) Tags(ctx context.Context) (map[mediasource.TagRef]string, error) {
	tags, err := a.c.Tags(ctx)
	if err != nil {
		return nil, arr.Classify(err)
	}
	return arr.Tags(tags), nil
}

// Folders are Sonarr's root folders (arr.RootFolders).
func (a *Adapter) Folders(ctx context.Context) ([]string, error) {
	folders, err := a.c.RootFolders(ctx)
	if err != nil {
		return nil, arr.Classify(err)
	}
	return arr.RootFolders(folders), nil
}

// Rescan queues RescanSeries, which arrapi sends at most once.
func (a *Adapter) Rescan(ctx context.Context, ref mediasource.NativeRef) error {
	id, err := arr.ID(ref, media.Episode)
	if err != nil {
		return err
	}
	if err := a.c.RescanSeries(ctx, id); err != nil {
		return arr.Classify(err)
	}
	return nil
}

// Poster fetches the URL MediaCoverURL builds for poster.jpg through
// arr.Poster.
func (a *Adapter) Poster(ctx context.Context, ref mediasource.NativeRef) (body io.ReadCloser, contentType string, found bool, err error) {
	id, err := arr.ID(ref, media.Episode)
	if err != nil {
		return nil, "", false, err
	}
	u, err := a.c.MediaCoverURL(ctx, id, "poster.jpg")
	if err != nil {
		return nil, "", false, arr.Classify(err)
	}
	return a.poster.Fetch(ctx, u, a.v.APIKey)
}

// verifiedV5 is the newest Sonarr v5 build the fixtures pin, verified to
// number every series by TVDB; raise it with each verified recording. How a
// later build marks a TMDB-metadata series is not public:
// https://forums.sonarr.tv/t/sonarr-v5-beta/41099 ("Still Coming").
const verifiedV5 = "5.0.0.3041"

// unverifiedBuild is the read's version when it is a v5 build not shown to
// be at or below verifiedV5, else "". Every v4 (API v3) build numbers by
// TVDB. Info.Version is the status answer's display text, which need not
// parse; an empty one still marks the read unverified.
func unverifiedBuild(info arrsonarr.Info) string {
	if info.API == arrapi.APIv3 {
		return ""
	}
	if order, ok := compareBuilds(info.Version, verifiedV5); ok && order <= 0 {
		return ""
	}
	return cmp.Or(info.Version, "unknown version")
}

// compareBuilds compares two dotted numeric versions of as many parts; ok
// is false when either is not one or their part counts differ, so a
// truncated or suffixed version is never read as at or below the ceiling.
func compareBuilds(x, y string) (order int, ok bool) {
	xs, ys := strings.Split(x, "."), strings.Split(y, ".")
	if len(xs) != len(ys) {
		return 0, false
	}
	for i := range xs {
		xn, err := strconv.ParseUint(xs[i], 10, 64)
		if err != nil {
			return 0, false
		}
		yn, err := strconv.ParseUint(ys[i], 10, 64)
		if err != nil {
			return 0, false
		}
		if order == 0 {
			order = cmp.Compare(xn, yn)
		}
	}
	return order, true
}

// root maps a series read from a build that is unverified when non-empty:
// TVDB for a series with a TVDB id on a verified build. On an unverified
// one a series with a TMDB id is scheme_unknown, since such a build may
// manage it by TMDB, and a TVDB-only series stays TVDB.
func (a *Adapter) root(s *arrsonarr.Series, unverified string) mediasource.Root {
	alts := make([]string, 0, len(s.AlternateTitles)+2)
	for _, tr := range s.Translations {
		if tr.Language.Name == "English" {
			alts = append(alts, tr.Title)
			break
		}
	}
	alts = append(append(alts, s.OriginalTitle), s.AlternateTitles...)
	r := mediasource.Root{
		Native:     mediasource.NativeRef{ID: arr.Native(s.ID), Kind: media.Episode},
		Title:      s.Title,
		AltTitles:  arr.AltTitles(s.Title, alts),
		Link:       s.WebURL(a.v.LinkBase()),
		Language:   arr.OriginalLang(s.Language),
		Order:      mediasource.Order{ID: s.Order.Type, Label: s.Order.Name},
		External:   media.ExternalIDs{TVDB: arr.External(s.IDs.TVDB), TMDB: arr.External(s.IDs.TMDB), IMDb: arr.IMDb(s.IDs.IMDb)},
		Year:       max(s.Year, 0),
		Unverified: unverified,
	}
	tvdb, tmdb := r.External.TVDB != 0, r.External.TMDB != 0
	switch {
	case tvdb && (unverified == "" || !tmdb):
		r.Scheme = media.TVDB
	case unverified != "" && tmdb:
		r.Unidentified = mediasource.ReasonSchemeUnknown
	default:
		r.Unidentified = mediasource.ReasonNoID
	}
	if r.Scheme == media.TVDB {
		// Sonarr's season type is TVDB's season-type code, so it names the
		// catalogue's order too.
		r.Order.KeyOrder = s.Order.Official
		if !s.Order.Official {
			r.Order.Catalogue = s.Order.Type
		}
	}
	return r
}

// placeholderTitle is Sonarr's title for an episode whose metadata has none
// (NzbDrone.Core/Tv/RefreshEpisodeService.cs:86).
const placeholderTitle = "TBA"

// items maps every episode Sonarr lists, file or not, at its place in the
// series' own order, numbered in r's scheme; the Set fills Numbering.
func items(r *mediasource.Root, s *arrsonarr.Series, eps []arrsonarr.Episode) []mediasource.Item {
	tags := make([]mediasource.TagRef, len(s.Tags))
	for i, t := range s.Tags {
		tags[i] = mediasource.TagRef(arr.Native(t))
	}
	orig := arr.OriginalLang(s.OriginalLanguage)
	out := make([]mediasource.Item, len(eps))
	for i := range eps {
		e := &eps[i]
		it := mediasource.Item{
			Native:          arr.Native(e.ID),
			Title:           e.Title,
			TitleUnknown:    e.Title == placeholderTitle,
			AirDate:         e.AirDate,
			SeriesNumbering: media.Numbering{Scheme: r.Scheme, Season: e.Season, Episode: e.Number},
			Absolute:        e.Absolute,
			OriginalLang:    orig,
			Tags:            tags,
		}
		if r.Scheme == media.TVDB {
			it.SchemeEpisodeID = arr.External(e.TVDBID)
		}
		if e.FileID > 0 {
			it.Variant = arr.Native(e.FileID)
		}
		if e.File != nil {
			it.VideoPath, it.SceneName = e.File.Path, e.File.SceneName
			it.AudioLangs = arr.AudioLangs(e.File.MediaInfo)
		}
		out[i] = it
	}
	return out
}
