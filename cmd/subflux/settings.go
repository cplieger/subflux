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
	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/bolttable/v2/settings"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/go/outbound/rest"
	parts "github.com/cplieger/go/parts/settings"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/sites"
	"github.com/cplieger/subflux/internal/store"
	"go.yaml.in/yaml/v4"
)

// SourceKind is what a source is.
type SourceKind string

// Values lists the kinds.
func (SourceKind) Values() []string { return []string{"radarr"} }

// SourceSetting is one server that knows which titles there are.
type SourceSetting struct {
	// A short name of your own, such as "radarr-4k". What is remembered hangs on it.
	ID   string     `json:"id" min:"1" max:"40"`
	Kind SourceKind `json:"kind"`
	// Its address, such as http://radarr:7878.
	URL string `json:"url" min:"1" max:"300" form:"address"`
	// Its API key, from Settings, General.
	Key settings.Secret `json:"key,omitzero" for:"url"`
	// Where its folders are here, if this container has them under other names.
	Paths []PathSetting `json:"paths" max:"20"`
	// Titles with one of these tags are neither searched nor counted.
	LeaveOut []string `json:"leave_out" max:"20"`
}

// PathSetting is one folder under two names.
type PathSetting struct {
	// The folder as the source shows it.
	There string `json:"there" min:"1" max:"1000"`
	// The same folder in this container.
	Here string `json:"here" min:"1" max:"1000"`
}

// SourceSettings are the servers that say which titles there are.
type SourceSettings struct {
	Sources []SourceSetting `json:"sources" max:"20"`
}

// FolderSettings say where the videos are.
type FolderSettings struct {
	// The media folders in this container. Nothing outside of them is touched.
	Media []string `json:"media" max:"50"`
}

// SubtitleKind is what a subtitle is for: plain is all that is said; sdh, for the
// deaf and hard of hearing, that and the sounds; forced only the few lines in
// another language than the rest of the film.
type SubtitleKind string

// The kinds of a subtitle.
const (
	Plain      SubtitleKind = "plain"
	ForDeaf    SubtitleKind = library.SDH
	OnlyForced SubtitleKind = library.Forced
)

// Values lists the kinds: all that is said, that and the sounds, and only the
// lines in another language.
func (SubtitleKind) Values() []string {
	return []string{string(Plain), string(ForDeaf), string(OnlyForced)}
}

func kindOf(stored string) SubtitleKind {
	if stored == "" {
		return Plain
	}
	return SubtitleKind(stored)
}

func (k SubtitleKind) stored() string {
	if k == Plain {
		return ""
	}
	return string(k)
}

// WantedLanguage is a language every video should have subtitles in.
type WantedLanguage struct {
	// A language tag, such as "fr" or "pt-BR".
	Language string         `json:"language" min:"2" max:"35"`
	Kinds    []SubtitleKind `json:"kinds" min:"1" max:"3"`
}

// LanguageRule is for titles in one original language.
type LanguageRule struct {
	// The language that is spoken, such as "fr".
	Spoken string `json:"spoken" min:"2" max:"35"`
	// What such titles should have. Nothing means that they need no subtitles.
	Wanted []WantedLanguage `json:"wanted" max:"16"`
}

// TrackFormat is a format of the subtitles inside a video.
type TrackFormat string

// Values lists the formats.
func (TrackFormat) Values() []string {
	return []string{"srt", "ass", "ssa", "webvtt", "mov_text", "pgs", "vobsub", "dvbsub", "teletext", "cea608", "ttml"}
}

// LanguageSettings say which subtitles a video should have.
type LanguageSettings struct {
	Wanted []WantedLanguage `json:"wanted" max:"16"`
	// For titles in these languages something else is wanted.
	Rules []LanguageRule `json:"rules" max:"32"`
	// Take a close form of a language where the exact one is missing, such as the
	// Portuguese of Portugal for that of Brazil.
	CloseForms bool `json:"close_forms"`
	// Subtitles inside a video in these formats do not count. Those of discs are
	// pictures, which many players show badly.
	Ignored []TrackFormat `json:"ignored" max:"11"`
}

// ByItself is what the app does without being asked.
type ByItself string

// What it does.
const (
	DoNothing ByItself = "nothing"
	Choose    ByItself = "choose" // say what would be taken, save nothing
	DoSave    ByItself = "save"
)

// Values lists the choices.
func (ByItself) Values() []string {
	return []string{string(DoNothing), string(Choose), string(DoSave)}
}

// Nearness is how near the release of a subtitle must be to that of the video.
type Nearness string

const (
	anyRelease  Nearness = "any"
	sameSource  Nearness = "same_source"
	sameRelease Nearness = "same_release"
	sameFile    Nearness = "same_file"
)

var nearness = map[Nearness]rank.Fit{anyRelease: rank.Other, sameSource: rank.SameSource, sameRelease: rank.SameRelease, sameFile: rank.Exact}

// Values lists the choices, the least first.
func (Nearness) Values() []string {
	return []string{string(anyRelease), string(sameSource), string(sameRelease), string(sameFile)}
}

// SearchSettings say how subtitles are searched and chosen.
type SearchSettings struct {
	// What the app does without being asked: nothing, choose without saving, or save.
	ByItself ByItself `json:"by_itself"`
	// How many videos that were there before it searches for in a day. New ones
	// come first and do not count.
	PerDay int `json:"per_day" min:"1" max:"5000"`
	// A subtitle whose release is further away is only offered, never taken.
	Nearest Nearness `json:"nearest"`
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
	sources   *settings.Section[SourceSettings]
	folders   *settings.Section[FolderSettings]
	languages *settings.Section[LanguageSettings]
	search    *settings.Section[SearchSettings]
	sites     []siteSection
	calls     []parts.Section
}

func define(saved func(context.Context)) *sections {
	s := &sections{
		sources: section("sources", "The servers that say which titles there are.", editConnections, SourceSettings{Sources: []SourceSetting{}}, checkSources, saved),
		folders: section("folders", "Where the videos are.", editSettings, FolderSettings{Media: []string{"/media"}}, checkFolders, saved),
		languages: section("languages", "Which subtitles a video should have.", editSettings,
			LanguageSettings{Wanted: []WantedLanguage{}, Rules: []LanguageRule{}, Ignored: []TrackFormat{"pgs", "vobsub"}}, checkLanguages, saved),
		search: section("search", "How subtitles are searched and chosen.", editSettings, SearchSettings{ByItself: DoNothing, PerDay: 10, Nearest: anyRelease, Timing: true}, nil, saved),
	}
	s.calls = []parts.Section{parts.Of(s.sources, ""), parts.Of(s.folders, ""), parts.Of(s.languages, ""), parts.Of(s.search, "")}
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

func checkFolders(_ context.Context, _, next *FolderSettings) (out []settings.Fault) {
	for i, f := range next.Media {
		if !filepath.IsAbs(f) || filepath.Clean(f) == "/" {
			out = append(out, settings.Fault{Path: fmt.Sprintf("media[%d]", i), Code: notAFolder})
		}
	}
	return out
}

// checkSources asks each source whose address or key is new.
func checkSources(ctx context.Context, old, next *SourceSettings) (out []settings.Fault) {
	for i := range next.Sources {
		s := &next.Sources[i]
		at := fmt.Sprintf("sources[%d].", i)
		if slices.ContainsFunc(next.Sources[:i], func(o SourceSetting) bool { return o.ID == s.ID }) {
			out = append(out, settings.Fault{Path: at + "id", Code: "repeated"})
		}
		out = append(out, s.badPaths(at)...)
		if slices.ContainsFunc(old.Sources, func(o SourceSetting) bool { return o.URL == s.URL && o.Key.Text() == s.Key.Text() }) {
			continue
		}
		if field, code := tryRadarr(ctx, s); code != "" {
			out = append(out, settings.Fault{Path: at + field, Code: code})
		}
	}
	return out
}

// badPaths are the paths of s, which stands at at, that are no whole paths.
func (s *SourceSetting) badPaths(at string) (out []settings.Fault) {
	for i, p := range s.Paths {
		if !filepath.IsAbs(p.There) {
			out = append(out, settings.Fault{Path: fmt.Sprintf("%spaths[%d].there", at, i), Code: notAFolder})
		}
		if !filepath.IsAbs(p.Here) {
			out = append(out, settings.Fault{Path: fmt.Sprintf("%spaths[%d].here", at, i), Code: notAFolder})
		}
	}
	return out
}

func tryRadarr(ctx context.Context, s *SourceSetting) (field, code string) {
	const address, key = "url", "key"
	c, err := radarrOf(s)
	switch {
	case errors.Is(err, arrapi.ErrKey):
		return key, missingAnswer
	case err != nil:
		return address, noAnswer
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err = c.Info(ctx)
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

func radarrOf(s *SourceSetting) (*radarr.Client, error) {
	return radarr.New(s.URL, masked.NewSecret(s.Key.Text()), httpclient.New(time.Minute))
}

func (s *SourceSetting) reader() (library.Source, error) {
	c, err := radarrOf(s)
	if err != nil {
		return library.Source{}, fmt.Errorf("the source %s: %w", s.ID, err)
	}
	sum := sha256.Sum256(fmt.Append(nil, s.Kind, "\x00", s.URL, "\x00", s.Paths, "\x00", s.LeaveOut))
	out := library.Source{Name: s.ID, Reader: library.Radarr(c, s.LeaveOut), Print: hex.EncodeToString(sum[:8])}
	for _, p := range s.Paths {
		out.Paths = append(out.Paths, library.Mapping{From: p.There, To: p.Here})
	}
	return out, nil
}

func checkLanguages(_ context.Context, _, next *LanguageSettings) []settings.Fault {
	_, faults := policyOf(next)
	return faults
}

// policyOf is s as the rules of the package language, which reads them from YAML.
func policyOf(s *LanguageSettings) (language.Policy, []settings.Fault) {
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
	targets := func(list []WantedLanguage) []target {
		out := make([]target, 0, len(list))
		for _, w := range list {
			t := target{Tag: w.Language}
			for _, k := range w.Kinds {
				t.Variants = append(t.Variants, map[SubtitleKind]string{Plain: "standard", ForDeaf: "hi", OnlyForced: "forced"}[k])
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
