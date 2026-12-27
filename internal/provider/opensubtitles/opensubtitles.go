// Package opensubtitles is the OpenSubtitles.com provider. Its REST API needs
// an account and an API key: a login answers a token and, for a VIP account,
// a faster search host; a search asks by TMDB or IMDb id, then by title when
// the id finds nothing; a download POST spends one unit of the account's
// daily quota and answers a one-time link on www.opensubtitles.com.
package opensubtitles

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"golang.org/x/time/rate"
)

// ID is OpenSubtitles' provider id.
const ID provider.ProviderID = "opensubtitles"

const (
	apiHost  = "api.opensubtitles.com"
	vipHost  = "vip-api.opensubtitles.com"
	linkHost = "www.opensubtitles.com"
	apiPath  = "/api/v1"

	keyUsername  = "username"
	keyPassword  = "password"
	keyAPIKey    = "api_key"
	keyUseHash   = "use_hash"
	keyIncludeAI = "include_ai_translated"
	keyIncludeMT = "include_machine_translated"

	// A search stops after three pages or once 60 candidates are read.
	maxPages      = 3
	enoughResults = 60

	maxListBody   = 2 << 20
	maxAnswerBody = 64 << 10
)

// The account's request rates: a free account is allowed one request a
// second, a VIP five.
var (
	freeRate = rate.Every(time.Second)
	vipRate  = rate.Every(200 * time.Millisecond)
)

// languages are the codes of OpenSubtitles' /infos/languages, lower case as
// it lists them; a search answer's label is lower-cased before the lookup.
// Codes language.Parse reads as another language (zh-ca, Cantonese) or not
// at all are left out, so their files are dropped.
var languages = language.MustProviderMap(provider.WirePairs(
	"ab", "ab", "af", "af", "sq", "sq", "am", "am", "ar", "ar", "an", "an",
	"hy", "hy", "as", "as", "az-az", "az", "eu", "eu", "be", "be", "bn", "bn",
	"bs", "bs", "br", "br", "bg", "bg", "my", "my", "ca", "ca",
	"zh-cn", "zh-Hans", "zh-tw", "zh-Hant", "hr", "hr", "cs", "cs", "da", "da",
	"nl", "nl", "en", "en", "eo", "eo", "et", "et", "fi", "fi", "fr", "fr",
	"gd", "gd", "gl", "gl", "ka", "ka", "de", "de", "el", "el", "he", "he",
	"hi", "hi", "hu", "hu", "is", "is", "ig", "ig", "id", "id", "ia", "ia",
	"ga", "ga", "it", "it", "ja", "ja", "kn", "kn", "kk", "kk", "km", "km",
	"ko", "ko", "ku", "ku", "lv", "lv", "lt", "lt", "lb", "lb", "mk", "mk",
	"ms", "ms", "ml", "ml", "mr", "mr", "mn", "mn", "nv", "nv", "ne", "ne",
	"se", "se", "no", "no", "oc", "oc", "or", "or", "fa", "fa", "pl", "pl",
	"pt-pt", "pt-PT", "pt-br", "pt-BR", "ps", "ps", "ro", "ro", "ru", "ru",
	"sr", "sr", "sd", "sd", "si", "si", "sk", "sk", "sl", "sl", "so", "so",
	"es", "es", "ea", "es-419", "sw", "sw", "sv", "sv", "tl", "tl", "ta", "ta",
	"tt", "tt", "te", "te", "th", "th", "tr", "tr", "tk", "tk", "uk", "uk",
	"ur", "ur", "uz", "uz", "vi", "vi", "cy", "cy",
))

// NewEntry is OpenSubtitles' row of the provider table.
func NewEntry() provider.Entry {
	return provider.Entry{
		ID:      ID,
		Summary: "Movie and TV subtitles from OpenSubtitles.com; needs an account and an API key.",
		Hosts:   []string{apiHost, vipHost, linkHost},
		Schema: formschema.Schema{Fields: []formschema.Field{
			{Key: keyUsername, Label: "Username", Help: "Your opensubtitles.com account", Kind: formschema.String, Required: true},
			{Key: keyPassword, Label: "Password", Help: "Your opensubtitles.com password", Kind: formschema.Secret, Required: true},
			{Key: keyAPIKey, Label: "API key", Help: "From opensubtitles.com/consumers", Kind: formschema.Secret, Required: true},
			{Key: keyUseHash, Label: "Match by file hash", Help: "Fast and exact when OpenSubtitles knows the file", Kind: formschema.Bool, Default: "true"},
			{Key: keyIncludeAI, Label: "Include AI translations", Help: "Subtitles from OpenSubtitles' own AI translation pipeline", Kind: formschema.Bool, Default: "false"},
			{Key: keyIncludeMT, Label: "Include machine translations", Help: "Older machine-translated uploads", Kind: formschema.Bool, Default: "false"},
		}},
		Languages: languages,
		Quirk:     quirk,
		Schemes:   []media.Scheme{media.TVDB},
		New: func(c provider.Client, v formschema.Values) (provider.Adapter, error) {
			return &adapter{
				c: c, pace: rate.NewLimiter(freeRate, 1),
				user: v.String(keyUsername), password: v.Secret(keyPassword), key: v.Secret(keyAPIKey),
				useHash: v.Bool(keyUseHash), includeAI: v.Bool(keyIncludeAI), includeMT: v.Bool(keyIncludeMT),
			}, nil
		},
	}
}

// quirk reads a 406, OpenSubtitles' spent daily download quota, as a rate
// limit until its Retry-After or else the next UTC midnight, when the quota
// renews.
func quirk(resp *http.Response, _ []byte) error {
	if resp.StatusCode != http.StatusNotAcceptable {
		return nil
	}
	wait := httpclient.ParseRetryAfterResponse(resp)
	if wait <= 0 {
		wait = untilUTCMidnight(time.Now())
	}
	return &provider.Failure{Kind: provider.RateLimited, RetryAfter: wait, Msg: errtext.Say("the daily download quota is spent")}
}

func untilUTCMidnight(now time.Time) time.Duration {
	n := now.UTC()
	return max(time.Date(n.Year(), n.Month(), n.Day()+1, 0, 0, 0, 0, time.UTC).Sub(n), time.Second)
}

type adapter struct {
	c         provider.Client
	pace      *rate.Limiter
	sess      session
	user      string
	password  string
	key       string
	mu        sync.Mutex
	useHash   bool
	includeAI bool
	includeMT bool
}

func (a *adapter) Search(ctx context.Context, q provider.Query) ([]provider.Candidate, error) {
	wires := make([]string, 0, len(q.Langs))
	for _, t := range q.Langs {
		wires = append(wires, languages.Wires(t)...)
	}
	if len(wires) == 0 {
		return nil, nil
	}
	slices.Sort(wires)
	s, err := a.session(ctx)
	if err != nil {
		return nil, err
	}
	var out []provider.Candidate
	seen := map[string]bool{}
	for _, n := range numberings(&q) {
		got, err := a.searchNumbering(ctx, s, &q, wires, n)
		for i := range got {
			if tok := got[i].Ref.Token(); !seen[tok] {
				seen[tok] = true
				out = append(out, got[i])
			}
		}
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// numbering is one season and episode a search asks.
type numbering struct{ season, episode int }

// numberings are the aired numbering, then, outside the specials, the
// absolute number as season 1.
func numberings(q *provider.Query) []numbering {
	if q.Kind != media.Episode {
		return []numbering{{}}
	}
	out := []numbering{{q.Numbering.Season, q.Numbering.Episode}}
	if abs := (numbering{1, q.Absolute}); q.Absolute > 0 && q.Numbering.Season != 0 && abs != out[0] {
		out = append(out, abs)
	}
	return out
}

// searchNumbering asks by each id in turn until one finds a file, then by
// the first title when none did or q has no id OpenSubtitles searches by.
func (a *adapter) searchNumbering(ctx context.Context, s session, q *provider.Query, wires []string, n numbering) ([]provider.Candidate, error) {
	for _, id := range a.idParams(q, wires, n) {
		got, err := a.pages(ctx, s, id.params, q.Langs, q.Titles, match{by: rank.ID, id: id.scheme})
		if err != nil || len(got) > 0 {
			return got, err
		}
	}
	if len(q.Titles) == 0 {
		return nil, nil
	}
	params := a.commonParams(q, wires, n)
	params.Set("query", q.Titles[0])
	return a.pages(ctx, s, params, q.Langs, q.Titles, match{by: rank.Title})
}

// commonParams are the parameters every search sends. The two translation
// opt-ins send only their non-default direction, since the API's defaults
// differ (AI translations included, machine translations excluded).
func (a *adapter) commonParams(q *provider.Query, wires []string, n numbering) url.Values {
	p := url.Values{"languages": {strings.Join(wires, ",")}}
	if q.Kind == media.Episode {
		if n.episode > 0 {
			p.Set("episode_number", strconv.Itoa(n.episode))
		}
		if n.season > 0 {
			p.Set("season_number", strconv.Itoa(n.season))
		}
	}
	if !a.includeAI {
		p.Set("ai_translated", "exclude")
	}
	if a.includeMT {
		p.Set("machine_translated", "include")
	}
	return p
}

// idSearch is one search by id and the id's scheme.
type idSearch struct {
	params url.Values
	scheme media.Scheme
}

// idParams are commonParams with the video's hash and each id OpenSubtitles
// searches q by: a movie's TMDB and IMDb ids in provider.IDOrder, an
// episode's series IMDb id; none when q has none of them.
func (a *adapter) idParams(q *provider.Query, wires []string, n numbering) []idSearch {
	schemes := []media.Scheme{media.TMDB, media.IMDb}
	if q.Kind == media.Episode {
		schemes = []media.Scheme{media.IMDb}
	}
	order := provider.IDOrder(q, schemes...)
	out := make([]idSearch, 0, len(order))
	for _, scheme := range order {
		p := a.commonParams(q, wires, n)
		id, _ := q.External.Of(scheme)
		switch {
		case q.Kind == media.Episode:
			p.Set("parent_imdb_id", strconv.FormatUint(id, 10))
		case scheme == media.TMDB:
			p.Set("tmdb_id", strconv.FormatUint(id, 10))
		default:
			p.Set("imdb_id", strconv.FormatUint(id, 10))
		}
		if a.useHash && q.OSHash != 0 {
			p.Set("moviehash", fmt.Sprintf("%016x", q.OSHash))
		}
		out = append(out, idSearch{params: p, scheme: scheme})
	}
	return out
}

type searchAnswer struct {
	Data []struct {
		Attributes attributes `json:"attributes"`
	} `json:"data"`
	TotalPages int `json:"total_pages"`
}

type attributes struct {
	Language       string `json:"language"`
	Release        string `json:"release"`
	FeatureDetails struct {
		Title       string `json:"title"`
		ParentTitle string `json:"parent_title"`
		Year        int    `json:"year"`
	} `json:"feature_details"`
	Files []struct {
		FileName string `json:"file_name"`
		FileID   int    `json:"file_id"`
	} `json:"files"`
	FPS               float64 `json:"fps"`
	HearingImpaired   bool    `json:"hearing_impaired"`
	ForeignPartsOnly  bool    `json:"foreign_parts_only"`
	AITranslated      bool    `json:"ai_translated"`
	MachineTranslated bool    `json:"machine_translated"`
	MoviehashMatch    bool    `json:"moviehash_match"`
}

// pages reads up to maxPages of a search, returning the pages read with a
// later page's failure.
func (a *adapter) pages(ctx context.Context, s session, params url.Values, want []language.Tag, titles []string, m match) ([]provider.Candidate, error) {
	var out []provider.Candidate
	uploads := 0
	for page := 1; page <= maxPages; page++ {
		if page > 1 {
			params.Set("page", strconv.Itoa(page))
		}
		var r searchAnswer
		if err := a.call(ctx, http.MethodGet, s.host, "/subtitles", params, nil, s.token, maxListBody, &r); err != nil {
			return out, err
		}
		for i := range r.Data {
			files := a.candidates(&r.Data[i].Attributes, want, titles, m)
			if len(files) > 0 {
				uploads++
			}
			out = append(out, files...)
		}
		if uploads >= enoughResults || page >= r.TotalPages {
			break
		}
	}
	return out, nil
}

// match is how a search's candidates matched, and for an id the id's scheme.
type match struct {
	by rank.MatchedBy
	id media.Scheme
}

// candidates are one answered subtitle's files, most often one, unless its
// language is not asked or it is a translation the user did not opt into,
// which is then marked MachineTranslated. Of several, one per disc of the
// release, each is a Part. They carry the feature's title and year, an
// episode's being its series'.
func (a *adapter) candidates(at *attributes, want []language.Tag, titles []string, m match) []provider.Candidate {
	if at.AITranslated && !a.includeAI || at.MachineTranslated && !a.includeMT {
		return nil
	}
	tag, ok := languages.Tag(strings.ToLower(at.Language))
	if !ok || !slices.Contains(want, tag) {
		return nil
	}
	c := provider.Candidate{
		Lang:              tag,
		Release:           at.Release,
		Title:             cmp.Or(at.FeatureDetails.ParentTitle, at.FeatureDetails.Title),
		Year:              at.FeatureDetails.Year,
		MatchedBy:         m.by,
		MatchedID:         m.id,
		MachineTranslated: at.AITranslated || at.MachineTranslated,
		FPS:               at.FPS,
		Part:              len(at.Files) > 1,
	}
	if at.MoviehashMatch {
		c.MatchedBy = rank.Hash
	}
	var out []provider.Candidate
	for _, f := range at.Files {
		if f.FileID <= 0 {
			continue
		}
		c.Ref, c.File = provider.NewRef(strconv.Itoa(f.FileID)), f.FileName
		c.Flags = provider.Flags(language.Flags{HI: at.HearingImpaired, Forced: at.ForeignPartsOnly}, titles, at.Release, f.FileName)
		out = append(out, c)
	}
	return out
}

// Test logs in, which proves the API key (refused with a 403) and the
// account (a 401) at once.
func (a *adapter) Test(ctx context.Context) error {
	_, err := a.login(ctx)
	return err
}

type downloadAnswer struct {
	Link      string `json:"link"`
	Requests  int    `json:"requests"`
	Remaining int    `json:"remaining"`
}

// Fetch asks the API host for the file's link, which spends a quota unit and
// so is sent once, then GETs the link.
func (a *adapter) Fetch(ctx context.Context, ref provider.Ref) ([]byte, error) {
	id, err := strconv.ParseUint(ref.Token(), 10, 31)
	if err != nil || id == 0 {
		return nil, provider.Fail(provider.Permanent, errtext.Say("the file id is not a number"))
	}
	s, err := a.session(ctx)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(struct {
		Format string `json:"sub_format"`
		FileID uint64 `json:"file_id"`
	}{"srt", id})
	if err != nil {
		return nil, err
	}
	// /download answers 503 on the VIP search host, so it always goes to
	// the API host.
	var r downloadAnswer
	err = a.call(ctx, http.MethodPost, apiHost, "/download", nil, body, s.token, maxAnswerBody, &r)
	if err != nil {
		return nil, err
	}
	if r.Remaining*10 < (r.Requests+r.Remaining)*3 {
		slog.Warn("the OpenSubtitles download quota is low", "remaining", r.Remaining, "used", r.Requests)
	}
	link, err := url.Parse(r.Link)
	if err != nil || r.Link == "" {
		return nil, provider.Fail(provider.Permanent, errtext.Say("OpenSubtitles answered a download with no link"))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link.String(), http.NoBody)
	if err != nil {
		return nil, provider.Fail(provider.Permanent, errtext.Say("OpenSubtitles answered an unusable link"))
	}
	resp, err := a.do(req, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := provider.ReadAll(resp, provider.MaxBody)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, provider.Fail(provider.Permanent, errtext.Say("OpenSubtitles answered an empty file"))
	}
	return b, nil
}

// call sends one API request to host, carrying the key and, when set, the
// session's token, and decodes its JSON answer into v.
func (a *adapter) call(ctx context.Context, method, host, path string, params url.Values, body []byte, token string, limit int64, v any) error {
	u := "https://" + host + apiPath + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	var r io.Reader = http.NoBody
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, r)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Api-Key", a.key)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.do(req, token)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := provider.ReadAll(resp, limit)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return provider.Fail(provider.Permanent, errtext.Say("could not decode the OpenSubtitles answer: %w", err))
	}
	return nil
}

// do paces req to the account's rate and sends it; a refusal of token drops
// the session, so the next call logs in again.
func (a *adapter) do(req *http.Request, token string) (*http.Response, error) {
	if err := a.pace.Wait(req.Context()); err != nil {
		return nil, err
	}
	resp, err := a.c.Do(req)
	if f, ok := errors.AsType[*provider.Failure](err); ok && f.Kind == provider.Auth && token != "" {
		a.forget(token)
	}
	return resp, err
}
