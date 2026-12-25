package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/radarr"
	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/bolttable/v2/settings"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/go/outbound/rest"
	parts "github.com/cplieger/go/parts/settings"
	"github.com/cplieger/jellyapi"
	"github.com/cplieger/plexapi/v4"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/sites"
	"github.com/cplieger/subflux/internal/store"
	"go.yaml.in/yaml/v4"
)

// sourceKind is what a source is.
type sourceKind string

// Values lists the kinds.
func (sourceKind) Values() []string { return []string{aRadarr, aSonarr} }

const (
	aRadarr = "radarr"
	aSonarr = "sonarr"
)

// sourceSetting is one server that knows which titles there are.
type sourceSetting struct {
	// A short name of your own, such as "radarr-4k". What is remembered hangs on it.
	ID   string     `json:"id" min:"1" max:"40"`
	Kind sourceKind `json:"kind"`
	// Its address, such as http://radarr:7878.
	URL string `json:"url" min:"1" max:"300" form:"address"`
	// Its API key, from Settings, General.
	Key settings.Secret `json:"key,omitzero" for:"url"`
	// Where its folders are here, if this container has them under other names.
	Paths []pathSetting `json:"paths" max:"20"`
	// Titles with one of these tags are neither searched nor counted.
	LeaveOut []string `json:"leave_out" max:"20"`
}

// serverKind is what a media server is.
type serverKind string

const (
	aPlex     = "plex"
	aJellyfin = "jellyfin"
)

// Values lists the kinds.
func (serverKind) Values() []string { return []string{aPlex, aJellyfin} }

// serverSetting is one server that shows the videos and is told when the subtitles
// beside one changed.
type serverSetting struct {
	// A short name of your own, such as "plex".
	ID   string     `json:"id" min:"1" max:"40"`
	Kind serverKind `json:"kind"`
	// Its address, such as http://plex:32400 or http://jellyfin:8096.
	URL string `json:"url" min:"1" max:"300" form:"address"`
	// For Plex the token of its owner, for Jellyfin an API key from its dashboard.
	Key settings.Secret `json:"key,omitzero" for:"url"`
	// Where its folders are here, if it has them under other names.
	Paths []pathSetting `json:"paths" max:"20"`
}

// serverSettings are the servers that show the videos.
type serverSettings struct {
	Servers []serverSetting `json:"servers" max:"20"`
}

// pathSetting is one folder under two names.
type pathSetting struct {
	// The folder as the other server shows it.
	There string `json:"there" min:"1" max:"1000"`
	// The same folder in this container.
	Here string `json:"here" min:"1" max:"1000"`
}

// sourceSettings are the servers that say which titles there are.
type sourceSettings struct {
	Sources []sourceSetting `json:"sources" max:"20"`
}

// folderSettings say where the videos are.
type folderSettings struct {
	// The media folders in this container. Nothing outside of them is touched.
	Media []string `json:"media" max:"50"`
}

// subtitleKind is what a subtitle is for: plain is all that is said; sdh, for the
// deaf and hard of hearing, that and the sounds; forced only the few lines in
// another language than the rest of the film.
type subtitleKind string

// The kinds of a subtitle.
const (
	plain      subtitleKind = "plain"
	forDeaf    subtitleKind = library.SDH
	onlyForced subtitleKind = library.Forced
)

// Values lists the kinds: all that is said, that and the sounds, and only the
// lines in another language.
func (subtitleKind) Values() []string {
	return []string{string(plain), string(forDeaf), string(onlyForced)}
}

func kindOf(stored string) subtitleKind {
	if stored == "" {
		return plain
	}
	return subtitleKind(stored)
}

func (k subtitleKind) stored() string {
	if k == plain {
		return ""
	}
	return string(k)
}

// wantedLanguage is a language every video should have subtitles in.
type wantedLanguage struct {
	// A language tag, such as "fr" or "pt-BR".
	Language string         `json:"language" min:"2" max:"35"`
	Kinds    []subtitleKind `json:"kinds" min:"1" max:"3"`
}

// languageRule is for titles in one original language.
type languageRule struct {
	// The language that is spoken, such as "fr".
	Spoken string `json:"spoken" min:"2" max:"35"`
	// What such titles should have. Nothing means that they need no subtitles.
	Wanted []wantedLanguage `json:"wanted" max:"16"`
}

// trackFormat is a format of the subtitles inside a video.
type trackFormat string

// Values lists the formats.
func (trackFormat) Values() []string {
	return []string{"srt", "ass", "ssa", "webvtt", "mov_text", "pgs", "vobsub", "dvbsub", "teletext", "cea608", "ttml"}
}

// languageSettings say which subtitles a video should have.
type languageSettings struct {
	Wanted []wantedLanguage `json:"wanted" max:"16"`
	// For titles in these languages something else is wanted.
	Rules []languageRule `json:"rules" max:"32"`
	// Take a close form of a language where the exact one is missing, such as the
	// Portuguese of Portugal for that of Brazil.
	CloseForms bool `json:"close_forms"`
	// Subtitles inside a video in these formats do not count. Those of discs are
	// pictures, which many players show badly.
	Ignored []trackFormat `json:"ignored" max:"11"`
}

// byItself is what the app does without being asked.
type byItself string

// What it does.
const (
	doNothing byItself = "nothing"
	choose    byItself = "choose" // say what would be taken, save nothing
	doSave    byItself = "save"
)

// Values lists the choices.
func (byItself) Values() []string {
	return []string{string(doNothing), string(choose), string(doSave)}
}

// nearness is how near the release of a subtitle must be to that of the video.
type nearness string

const (
	anyRelease  nearness = "any"
	sameSource  nearness = "same_source"
	sameRelease nearness = "same_release"
	sameFile    nearness = "same_file"
)

var fits = map[nearness]rank.Fit{anyRelease: rank.Other, sameSource: rank.SameSource, sameRelease: rank.SameRelease, sameFile: rank.Exact}

// Values lists the choices, the least first.
func (nearness) Values() []string {
	return []string{string(anyRelease), string(sameSource), string(sameRelease), string(sameFile)}
}

// searchSettings say how subtitles are searched and chosen.
type searchSettings struct {
	// What the app does without being asked: nothing; choose, which fetches and times
	// but puts nothing beside a video, see choices.list; or save.
	ByItself byItself `json:"by_itself"`
	// How many videos that were there before it searches for in a day. New ones
	// come first and do not count.
	PerDay int `json:"per_day" min:"1" max:"5000"`
	// A subtitle whose release is further away is only offered, never taken.
	Nearest nearness `json:"nearest"`
	// Time each subtitle against a subtitle inside the video.
	Timing bool `json:"timing"`
	// Where that says nothing, time it against what is spoken. It takes minutes.
	Sound bool `json:"sound"`
	// Remove the notes for the deaf from what is saved.
	WithoutNotes bool `json:"without_notes"`
}

// The app's own words for a faulty setting.
const (
	noAnswer      = "no_answer"
	keyRefused    = "key_refused"
	otherServer   = "other_server"
	notALanguage  = "not_a_language"
	notAFolder    = "not_a_folder"
	siteSetting   = "site_refuses"
	missingAnswer = "missing"
	repeated      = "repeated"
)

var settingWords = map[string]string{
	noAnswer:     "Nothing answers at this address.",
	keyRefused:   "The server refuses this key.",
	otherServer:  "Something else than this kind of server answers there.",
	notALanguage: "It is no language, or none a subtitle can have.",
	notAFolder:   "Give the whole path of a folder in this container.",
	siteSetting:  "The site cannot be used with this.",
}

const (
	seeSettings     = "settings.read"
	editSettings    = "settings.edit"
	editConnections = "connections.edit"
)

// sections are the settings. saved is told of each save.
type sections struct {
	sources   *settings.Section[sourceSettings]
	folders   *settings.Section[folderSettings]
	servers   *settings.Section[serverSettings]
	languages *settings.Section[languageSettings]
	search    *settings.Section[searchSettings]
	sites     []siteSection
	calls     []parts.Section
}

func define(saved func(context.Context)) *sections {
	s := &sections{
		sources: section("sources", "The servers that say which titles there are.", editConnections, sourceSettings{Sources: []sourceSetting{}}, checkSources, saved),
		folders: section("folders", "Where the videos are.", editSettings, folderSettings{Media: []string{"/media"}}, checkFolders, saved),
		servers: section("servers", "Plex and Jellyfin, which are told of new subtitles.", editConnections, serverSettings{Servers: []serverSetting{}}, checkServers, saved),
		languages: section("languages", "Which subtitles a video should have.", editSettings,
			languageSettings{Wanted: []wantedLanguage{}, Rules: []languageRule{}, Ignored: []trackFormat{"pgs", "vobsub"}}, checkLanguages, saved),
		search: section("search", "How subtitles are searched and chosen.", editSettings, searchSettings{ByItself: doNothing, PerDay: 10, Nearest: anyRelease, Timing: true}, nil, saved),
	}
	s.calls = []parts.Section{parts.Of(s.sources, ""), parts.Of(s.folders, ""), parts.Of(s.languages, ""), parts.Of(s.search, ""), parts.Of(s.servers, "")}
	for _, e := range sites.Table() {
		one := siteOf(&e, saved)
		s.sites, s.calls = append(s.sites, one), append(s.calls, one.call)
	}
	return s
}

func section[T any](name, about, edit string, first T, check func(context.Context, *T, *T) []settings.Fault, saved func(context.Context)) *settings.Section[T] {
	return bolttable.Must(settings.Define(store.Settings, name, settings.Options[T]{
		About: about, Read: seeSettings, Edit: edit, Default: first, Check: check, Saved: func(ctx context.Context, _, _ *T) { saved(ctx) },
	}))
}

func checkFolders(_ context.Context, _, next *folderSettings) (out []settings.Fault) {
	for i, f := range next.Media {
		if !filepath.IsAbs(f) || filepath.Clean(f) == "/" {
			out = append(out, settings.Fault{Path: fmt.Sprintf("media[%d]", i), Code: notAFolder})
		}
	}
	return out
}

// checkSources asks each source whose address or key is new.
func checkSources(ctx context.Context, old, next *sourceSettings) (out []settings.Fault) {
	for i := range next.Sources {
		s := &next.Sources[i]
		at := fmt.Sprintf("sources[%d].", i)
		if slices.ContainsFunc(next.Sources[:i], func(o sourceSetting) bool { return o.ID == s.ID }) {
			out = append(out, settings.Fault{Path: at + "id", Code: repeated})
		}
		out = append(out, badPaths(at, s.Paths)...)
		if slices.ContainsFunc(old.Sources, func(o sourceSetting) bool { return o.Kind == s.Kind && o.URL == s.URL && o.Key.Text() == s.Key.Text() }) {
			continue
		}
		if field, code := s.try(ctx); code != "" {
			out = append(out, settings.Fault{Path: at + field, Code: code})
		}
	}
	return out
}

// badPaths are those of paths that are no whole paths. What they belong to stands
// at at.
func badPaths(at string, paths []pathSetting) (out []settings.Fault) {
	for i, p := range paths {
		if !filepath.IsAbs(p.There) {
			out = append(out, settings.Fault{Path: fmt.Sprintf("%spaths[%d].there", at, i), Code: notAFolder})
		}
		if !filepath.IsAbs(p.Here) {
			out = append(out, settings.Fault{Path: fmt.Sprintf("%spaths[%d].here", at, i), Code: notAFolder})
		}
	}
	return out
}

// try asks s which server it is.
func (s *sourceSetting) try(ctx context.Context) (field, code string) {
	c, err := s.server(nil)
	return tried(ctx, err, func(ctx context.Context) error {
		_, err := c.Info(ctx)
		return err
	})
}

// tried says what is wrong with a server that could not be made for the reason
// err, or that ask is asked of.
func tried(ctx context.Context, err error, ask func(context.Context) error) (field, code string) {
	const address, key = "url", "key"
	switch {
	case errors.Is(err, arrapi.ErrKey), errors.Is(err, plexapi.ErrKey), errors.Is(err, jellyapi.ErrKey):
		return key, missingAnswer
	case err != nil:
		return address, noAnswer
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err = ask(ctx)
	status, answered := errors.AsType[*httpclient.StatusError](err)
	_, other := errors.AsType[*rest.AnswerError](err)
	switch {
	case err == nil:
		return "", ""
	case answered && (status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden):
		return key, keyRefused
	case other, answered && status.Code == http.StatusNotFound:
		return address, otherServer
	}
	return address, noAnswer
}

func radarrOf(s *sourceSetting) (*radarr.Client, error) {
	return radarr.New(s.URL, masked.NewSecret(s.Key.Text()), httpclient.New(time.Minute))
}

func sonarrOf(s *sourceSetting) (*sonarr.Client, error) {
	return sonarr.New(s.URL, masked.NewSecret(s.Key.Text()), httpclient.New(time.Minute))
}

// server is the client that answers for s.
func (s *sourceSetting) server(o library.Orders) (library.Reader, error) {
	if s.Kind == aSonarr {
		c, err := sonarrOf(s)
		if err != nil {
			return nil, err
		}
		return library.Sonarr(c, o, s.LeaveOut), nil
	}
	c, err := radarrOf(s)
	if err != nil {
		return nil, err
	}
	return library.Radarr(c, s.LeaveOut), nil
}

func (s *sourceSetting) reader(o library.Orders) (library.Source, error) {
	c, err := s.server(o)
	if err != nil {
		return library.Source{}, fmt.Errorf("the source %s: %w", s.ID, err)
	}
	sum := sha256.Sum256(fmt.Append(nil, s.Kind, "\x00", s.URL, "\x00", s.Paths, "\x00", s.LeaveOut))
	out := library.Source{Name: s.ID, Reader: c, Print: hex.EncodeToString(sum[:8])}
	for _, p := range s.Paths {
		out.Paths = append(out.Paths, library.Mapping{From: p.There, To: p.Here})
	}
	return out, nil
}

func checkLanguages(_ context.Context, _, next *languageSettings) []settings.Fault {
	_, faults := policyOf(next)
	return faults
}

// policyOf is s as the rules of the package language, which reads them from YAML.
func policyOf(s *languageSettings) (language.Policy, []settings.Fault) {
	type target struct {
		Tag      string   `json:"tag"`
		Variants []string `json:"variants"`
	}
	type rule struct {
		Audio   string   `json:"audio"`
		Targets []target `json:"targets"`
	}
	if len(s.Wanted) == 0 && len(s.Rules) == 0 { // before anybody chose
		return language.Policy{}, nil
	}
	targets := func(list []wantedLanguage) []target {
		out := make([]target, 0, len(list))
		for _, w := range list {
			t := target{Tag: w.Language}
			for _, k := range w.Kinds {
				t.Variants = append(t.Variants, map[subtitleKind]string{plain: "standard", forDeaf: "hi", onlyForced: "forced"}[k])
			}
			out = append(out, t)
		}
		return out
	}
	all := struct {
		Default []target `json:"default"`
		Rules   []rule   `json:"rules"`
		Close   bool     `json:"close_varieties"`
	}{Default: targets(s.Wanted), Rules: []rule{}, Close: s.CloseForms}
	for _, r := range s.Rules {
		all.Rules = append(all.Rules, rule{Audio: r.Spoken, Targets: targets(r.Wanted)})
	}
	p, bad := language.ParsePolicy(node(all))
	var faults []settings.Fault
	ours := strings.NewReplacer("languages.", "", "default", "wanted", ".targets", ".wanted", ".tag", ".language", ".variants", ".kinds", ".audio", ".spoken")
	for _, f := range bad {
		code := notALanguage
		if f.Code == errcode.FieldDuplicate {
			code = "repeated"
		}
		faults = append(faults, settings.Fault{Path: ours.Replace(f.Path), Code: code})
	}
	return p, faults
}

// node is v for a reader of YAML, of which JSON is a part.
func node(v any) *yaml.Node {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // our own types
	}
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil {
		panic(err)
	}
	return n.Content[0]
}

// siteSection is the settings of one site.
type siteSection struct {
	read  func(*bolttable.ReadTx) (sites.Setting, error)
	call  parts.Section
	entry provider.Entry
}

// server is the client that tells s.
func (s *serverSetting) server() (mediaserver.Server, error) {
	key, client := masked.NewSecret(s.Key.Text()), httpclient.New(30*time.Second)
	if s.Kind == aJellyfin {
		c, err := jellyapi.New(s.URL, key, client)
		if err != nil {
			return nil, err
		}
		return mediaserver.Jellyfin(c), nil
	}
	c, err := plexapi.New(s.URL, key, client)
	if err != nil {
		return nil, err
	}
	return mediaserver.Plex(c), nil
}

// checkServers asks each server whose address or key is new.
func checkServers(ctx context.Context, old, next *serverSettings) (out []settings.Fault) {
	for i := range next.Servers {
		s := &next.Servers[i]
		at := fmt.Sprintf("servers[%d].", i)
		if slices.ContainsFunc(next.Servers[:i], func(o serverSetting) bool { return o.ID == s.ID }) {
			out = append(out, settings.Fault{Path: at + "id", Code: repeated})
		}
		out = append(out, badPaths(at, s.Paths)...)
		if slices.ContainsFunc(old.Servers, func(o serverSetting) bool { return o.Kind == s.Kind && o.URL == s.URL && o.Key.Text() == s.Key.Text() }) {
			continue
		}
		c, err := s.server()
		if field, code := tried(ctx, err, func(ctx context.Context) error { return c.Check(ctx) }); code != "" {
			out = append(out, settings.Fault{Path: at + field, Code: code})
		}
	}
	return out
}
