// Package settings puts the sections of subflux's settings together, all but
// those of the sign-in, and reads them as one.
package settings

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/core/slogx"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
)

// Log is how the process logs.
type Log struct {
	Level LogLevel `json:"level"`
	// Format counts from the next start on.
	Format LogFormat `json:"format"`
}

// LogLevel is the least serious line that is written.
type LogLevel string

const logInfo LogLevel = "info"

// Values are those an operator can choose.
func (LogLevel) Values() []string { return []string{"debug", string(logInfo), "warn", "error"} }

// LogFormat is the form of a line.
type LogFormat string

// Values are those an operator can choose.
func (LogFormat) Values() []string { return []string{"json", "text"} }

var logLevels = map[LogLevel]slog.Level{"debug": slog.LevelDebug, logInfo: slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError}

// SlogLevel is l's level for the handler.
func (l Log) SlogLevel() slog.Level { return logLevels[l.Level] }

// SlogFormat is l's format for the handler.
func (l Log) SlogFormat() slogx.Format {
	f, _ := slogx.ParseFormat(string(l.Format), slogx.JSON)
	return f
}

func newLogSection() *settings.Section[Log] {
	return &settings.Section[Log]{
		Name: "log", Local: true,
		Default: func() Log { return Log{Level: logInfo, Format: "json"} },
	}
}

// Site is a subtitle site and its section.
type Site struct {
	Section *provider.Section
	Entry   provider.Entry
}

// Sections are the sections beside the library.
type Sections struct {
	All            *settings.Settings
	General        *settings.Section[settingsapi.GeneralSettings]
	Scan           *settings.Section[mediasource.ScheduleSettings]
	Languages      *settings.Section[language.Settings]
	Search         *settings.Section[search.Config]
	Timing         *settings.Section[timing.Config]
	PostProcessing *settings.Section[timing.CleanOptions]
	Embedded       *settings.Section[embedded.Config]
	Backups        *settings.Section[backupapi.Settings]
	Metadata       *settings.Section[tmdbcatalogue.Metadata]
	Log            *settings.Section[Log]
	// Sites are the subtitle sites subflux knows, one section each.
	Sites []Site
}

// New puts the sections together. s seals their secrets, and sites are the subtitle
// sites.
func New(s *sealed.Sealer, sites []provider.Entry) (*Sections, error) {
	c := &Sections{
		General: settingsapi.General(), Scan: mediasource.NewScheduleSection(), Languages: language.NewSection(), Search: search.NewSection(), Timing: timing.NewSection(),
		PostProcessing: mediawrite.NewSection(), Embedded: embedded.NewSection(), Backups: backupapi.Section(), Metadata: tmdbcatalogue.NewSection(),
		Log: newLogSection(), Sites: make([]Site, len(sites)),
	}
	own := make([]settings.Definition, len(sites))
	for i := range sites {
		c.Sites[i] = Site{Entry: sites[i], Section: sites[i].NewSection()}
		own[i] = c.Sites[i].Section
	}
	var err error
	if c.All, err = settings.New("subflux", s, httpwire.FieldsRefused, append(own, c.General, c.Scan, c.Languages, c.Search, c.Timing, c.PostProcessing, c.Embedded, c.Backups, c.Metadata, c.Log)...); err != nil {
		return nil, errtext.Errorf("could not put the settings together: %w", err)
	}
	return c, nil
}

// Values are the settings as they are stored.
type Values struct {
	TMDBToken      masked.Secret
	Languages      language.Policy
	Log            Log
	Sites          []provider.Config
	Embedded       embedded.Config
	Search         search.Config
	Backups        backupapi.Settings
	Schedule       mediasource.Schedule
	PostProcessing timing.CleanOptions
	Timing         timing.Config
	// Paused says that the search does nothing by itself, since a section it goes by has
	// to be looked at first.
	Paused bool
}

// Read reads all sections through q. One whose stored values this version no
// longer takes counts as never saved. While that is one the search goes by, it is
// paused: a start value can be what a person had switched off.
func (c *Sections) Read(ctx context.Context, q sqlitestore.Queryer) (Values, error) {
	r := reader{ctx: ctx, q: q}
	languages := get(&r, c.Languages)
	v := Values{
		Languages: language.NewPolicy(&languages), Search: get(&r, c.Search), Timing: get(&r, c.Timing),
		PostProcessing: get(&r, c.PostProcessing), Embedded: get(&r, c.Embedded),
	}
	v.Paused = r.wrong
	schedule, general := get(&r, c.Scan), get(&r, c.General)
	v.Backups, v.Log = get(&r, c.Backups), get(&r, c.Log)
	if r.err == nil {
		zone, err := general.TimeZone.Location()
		if err != nil {
			return v, err
		}
		saved, err := c.Scan.Stored(ctx, q)
		if err != nil {
			return v, err
		}
		v.Schedule = schedule.Schedule(zone, saved.At)
	}
	if r.err == nil {
		v.TMDBToken, _, r.err = c.Metadata.Secret(ctx, q, tmdbcatalogue.SecretToken)
	}
	for i := range c.Sites {
		if r.err != nil {
			break
		}
		var site provider.Config
		site, r.err = c.Sites[i].Entry.Read(ctx, q, c.Sites[i].Section)
		v.Sites = append(v.Sites, site)
	}
	return v, r.err
}

// TimeZone is the one that is saved, or the container's.
func (c *Sections) TimeZone(ctx context.Context, q sqlitestore.Queryer) (*time.Location, error) {
	r := reader{ctx: ctx, q: q}
	g := get(&r, c.General)
	if r.err != nil {
		return nil, r.err
	}
	return g.TimeZone.Location()
}

// Secrets are the values no log line may show.
func (v *Values) Secrets() []masked.Secret {
	out := make([]masked.Secret, 0, 1+2*len(v.Sites))
	out = append(out, v.TMDBToken)
	for i := range v.Sites {
		out = append(out, v.Sites[i].Account.Password, v.Sites[i].Account.APIKey)
	}
	return out
}

type reader struct {
	ctx context.Context //nolint:containedctx // one Read's own
	q   sqlitestore.Queryer
	err error
	// wrong says that a value read so far was not valid.
	wrong bool
}

// get is s as stored, or its start values when they are not valid.
func get[T any](r *reader, s *settings.Section[T]) (v T) {
	if r.err != nil {
		return v
	}
	v, err := s.Get(r.ctx, r.q)
	if errors.Is(err, settings.ErrInvalid) {
		r.wrong = true
		return s.Default()
	}
	r.err = err
	return v
}
