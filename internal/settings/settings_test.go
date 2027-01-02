package settings_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/sqlitestore"
	sections "github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/language/languagetest"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/provider/providers"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/timing"
)

type rig struct {
	*settings.Sections
	t  *testing.T
	db *sqlitestore.DB
}

func newRig(t *testing.T) *rig {
	t.Helper()
	keys, err := sealed.OpenKeyFile(t.Context(), filepath.Join(t.TempDir(), "keys", "key"))
	if err == nil {
		err = keys.Create(t.Context())
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keys.Close() })
	r := &rig{t: t}
	if r.Sections, err = settings.New(keys.Sealer(), providers.New().Entries); err != nil {
		t.Fatal(err)
	}
	set, err := sqlitestore.Create(t.Context(), sqlitestore.Config{Dir: filepath.Join(t.TempDir(), "live"), Version: "test", Files: []sqlitestore.File{{Name: "test", Parts: []sqlitestore.Part{r.All.Part()}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = set.Close(context.WithoutCancel(t.Context())) })
	if r.db, err = set.DB("test"); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) read() settings.Values {
	r.t.Helper()
	var v settings.Values
	if err := r.db.Read(r.t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) (err error) {
		v, err = r.Read(ctx, tx)
		return err
	}); err != nil {
		r.t.Fatal(err)
	}
	return v
}

// save saves v, a section's fields as JSON over what is stored, and answers what
// was refused.
func save[T any](r *rig, s *sections.Section[T], fields string, secrets map[string]sections.SecretChange) string {
	r.t.Helper()
	err := r.db.Save(r.t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		stored, err := s.Stored(ctx, tx)
		if err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(fields), &stored.Value); err != nil {
			r.t.Fatal(err)
		}
		_, err = s.Set(ctx, tx, "me", sections.Input[T]{Tag: stored.Tag, Value: stored.Value, Secrets: secrets})
		return err
	})
	refused, ok := errors.AsType[errcode.FieldErrors](err)
	if err != nil && !ok {
		r.t.Fatal(err)
	}
	out := make([]string, len(refused))
	for i, f := range refused {
		out[i] = f.Path + " " + string(f.Code)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func TestStartValues(t *testing.T) {
	r := newRig(t)
	v := r.read()
	if len(v.Languages.Targets()) != 0 || v.Languages.CloseVarieties() {
		t.Errorf("languages %v, want none", v.Languages.Targets())
	}
	if v.Schedule != (mediasource.Schedule{Change: 30 * time.Second, Whole: 24 * time.Hour}) {
		t.Errorf("scan %+v", v.Schedule)
	}
	if v.Search.MinFit != rank.Other || !v.Search.Upgrades || v.Search.UpgradeWindowDays != 7 || v.Search.LongestWaitDays != 90 || v.Search.ScanDelayMs != 5000 || len(v.Search.TargetMinFit) != 0 {
		t.Errorf("search %+v", v.Search)
	}
	if v.Timing != (timing.Config{Sync: true}) {
		t.Errorf("timing %+v", v.Timing)
	}
	if v.PostProcessing != (timing.CleanOptions{NormalizeUTF8: true}) {
		t.Errorf("post_processing %+v", v.PostProcessing)
	}
	if !slices.Equal(v.Embedded.IgnoreCodecs, []string{"pgs", "vobsub"}) {
		t.Errorf("embedded_subtitles %+v", v.Embedded)
	}
	if v.Backups != (backupapi.Settings{Hour: 2, Nightly: 7, ByHand: 7, ByKey: 3}) {
		t.Errorf("backups %+v", v.Backups)
	}
	if v.Log.SlogLevel() != slog.LevelInfo || v.Log.Format != "json" || !v.TMDBToken.IsZero() {
		t.Errorf("log %+v, token %v", v.Log, v.TMDBToken)
	}
	if len(v.Sites) != len(providers.New().Entries) {
		t.Errorf("%d sites", len(v.Sites))
	}
	for _, s := range v.Sites {
		if s.Enabled {
			t.Errorf("%s is on from the start", s.ID)
		}
	}
}

// TestRefusals holds each section against its limits, by what is refused at which
// field.
func TestRefusals(t *testing.T) {
	r := newRig(t)
	many := func(n int, entry string) string {
		return "[" + strings.TrimSuffix(strings.Repeat(entry+",", n), ",") + "]"
	}
	tags := strings.Fields("en de fr es it pt nl sv da nb nn fi pl cs sk hu ro bg el ru uk tr ar he fa hi bn ta te ja ko vi th")
	wanted := func(tags []string) string {
		out := make([]string, len(tags))
		for i, tag := range tags {
			out[i] = fmt.Sprintf(`{"tag":%q,"variants":["standard"],"hi_counts":true}`, tag)
		}
		return "[" + strings.Join(out, ",") + "]"
	}
	en := wanted([]string{"en"})
	for name, c := range map[string]struct {
		save func(string) string
		at   map[string]string // what is saved, and what is refused of it
	}{
		"general": {func(v string) string { return save(r, r.General, v, nil) }, map[string]string{
			`{"time_zone":"Europe/Paris"}`: "",
			`{"time_zone":"Local"}`:        "time_zone malformed", // nobody sees which one that is
			`{"time_zone":""}`:             "",                    // the container's
			`{"time_zone":"Nowhere/Else"}`: "time_zone malformed",
		}},
		"scan": {func(v string) string { return save(r, r.Scan, v, nil) }, map[string]string{
			`{"change_interval_ms":10000,"whole_interval_ms":3600000,"hour":null,"new_at_hour":false}`: "",
			`{"change_interval_ms":3600000,"whole_interval_ms":2592000000}`:                            "",
			`{"change_interval_ms":9999,"whole_interval_ms":3599999,"hour":null,"new_at_hour":false}`:  "change_interval_ms range, whole_interval_ms range",
			`{"change_interval_ms":3600001,"whole_interval_ms":2592000001}`:                            "change_interval_ms range, whole_interval_ms range",
			`{"whole_interval_ms":86400000,"hour":0,"new_at_hour":true}`:                               "",
			`{"whole_interval_ms":86400000,"hour":24}`:                                                 "hour range",
			`{"whole_interval_ms":86399999,"hour":3}`:                                                  "whole_interval_ms range",
			`{"whole_interval_ms":86400000,"hour":null,"new_at_hour":true}`:                            "hour required",
		}},
		"languages": {func(v string) string { return save(r, r.Languages, v, nil) }, map[string]string{
			`{"default":[],"rules":[]}`: "",
			`{"default":` + wanted(tags[:16]) + `,"rules":[{"audio":"ja","targets":` + wanted(tags[16:32]) + `},{"audio":"zh","targets":[]}]}`:                        "",
			`{"default":` + wanted(tags[:16]) + `,"rules":[{"audio":"ja","targets":` + wanted(tags[16:32]) + `},{"audio":"zh","targets":` + wanted(tags[32:]) + `}]}`: "rules range",
			`{"default":` + wanted(tags[:17]) + `}`:                                          "default range",
			`{"default":` + wanted([]string{"en", "en"}) + `}`:                               "default[1].tag duplicate",
			`{"default":` + wanted([]string{""}) + `}`:                                       "default[0].tag required",
			`{"default":` + wanted([]string{"zh"}) + `}`:                                     "default[0].tag enum",
			`{"default":[{"tag":"en","variants":[]}]}`:                                       "default[0].variants required",
			`{"default":[{"tag":"en","variants":["hi","hi"]}]}`:                              "default[0].variants[1] duplicate",
			`{"default":` + en + `,"rules":[{"audio":"","targets":[]}]}`:                     "rules[0].audio required",
			`{"rules":[{"audio":"ja","targets":[]},{"audio":"ja","targets":[]}]}`:            "rules[1].audio duplicate",
			`{"rules":[{"audio":"ja","targets":` + wanted([]string{"zh"}) + `}]}`:            "rules[0].targets[0].tag enum",
			`{"default":` + en + `,"rules":` + many(65, `{"audio":"ja","targets":[]}`) + `}`: "rules range",
		}},
		"search": {func(v string) string { return save(r, r.Search, v, nil) }, map[string]string{
			`{"min_fit":"exact","min_fit_by_target":{"pt-BR":"same_release"},"upgrades":false,"upgrade_window_days":365,"longest_wait_days":365,"scan_delay_ms":600000}`: "",
			`{"min_fit":"conflict"}`: "min_fit enum",
			`{"min_fit":"other","min_fit_by_target":{"en":"conflict"},"upgrades":true,"upgrade_window_days":366,"longest_wait_days":0,"scan_delay_ms":4999}`: "longest_wait_days range, min_fit_by_target[en] enum, scan_delay_ms range, upgrade_window_days range",
		}},
		"embedded_subtitles": {func(v string) string { return save(r, r.Embedded, v, nil) }, map[string]string{
			`{"ignore_codecs":[]}`:                   "",
			`{"ignore_codecs":["srt","h264","srt"]}`: "ignore_codecs[1] enum, ignore_codecs[2] duplicate",
		}},
		"log": {func(v string) string { return save(r, r.Log, v, nil) }, map[string]string{
			`{"level":"debug","format":"text"}`: "",
			`{"level":"loud","format":"xml"}`:   "format enum, level enum",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			for v, want := range c.at {
				if got := c.save(v); got != want {
					t.Errorf("%s\n refused %q, want %q", v, got, want)
				}
			}
		})
	}
	for i := range r.Sites {
		s := &r.Sites[i]
		// What a site does not ask for is no setting of it.
		want := "priority range, username malformed"
		if s.Entry.ID == "hdbits" || s.Entry.ID == "opensubtitles" {
			want = "priority range"
		}
		if got := save(r, s.Section, `{"priority":101,"username":"me"}`, nil); got != want {
			t.Errorf("%s refused %q, want %q", s.Entry.ID, got, want)
		}
	}
}

// TestTimeZone: the container's clock counts until a zone is saved, and again once it is
// taken out.
func TestTimeZone(t *testing.T) {
	r := newRig(t)
	for _, name := range []string{"", "Asia/Tokyo", ""} {
		if refused := save(r, r.General, `{"time_zone":"`+name+`"}`, nil); refused != "" {
			t.Fatal(refused)
		}
		err := r.db.Read(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
			zone, err := r.TimeZone(ctx, tx)
			if err == nil && (name == "") != (zone == time.Local) || name != "" && zone.String() != name {
				t.Errorf("with %q saved it is %v", name, zone)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestTimeZoneNobodyKnows: a stored zone that this version cannot read, such as after an
// update, is the container's, and no start fails over it.
func TestTimeZoneNobodyKnows(t *testing.T) {
	r := newRig(t)
	if refused := save(r, r.General, `{"time_zone":"Asia/Tokyo"}`, nil); refused != "" {
		t.Fatal(refused)
	}
	r.exec(`update settings_sections set body = json_set(body, '$.time_zone', 'Nowhere/Else') where name = 'general'`)
	err := r.db.Read(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		zone, err := r.TimeZone(ctx, tx)
		if err == nil && zone != time.Local {
			t.Errorf("it is %v, want the container's", zone)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestReadPutsInForce: what is saved is what is read.
func TestReadPutsInForce(t *testing.T) {
	r := newRig(t)
	for _, refused := range []string{
		save(r, r.Languages, `{"close_varieties":true,"default":[{"tag":"en","variants":["standard","hi"],"hi_counts":true}]}`, nil),
		save(r, r.Search, `{"min_fit":"exact","min_fit_by_target":{"en":"same_source"}}`, nil),
		save(r, r.Metadata, `{}`, map[string]sections.SecretChange{"tmdb_token": sections.Replace(masked.NewSecret("a token"))}),
		save(r, r.General, `{"time_zone":"Asia/Tokyo"}`, nil), save(r, r.Scan, `{"whole_interval_ms":604800000,"hour":3,"new_at_hour":true}`, nil),
	} {
		if refused != "" {
			t.Fatal(refused)
		}
	}
	v := r.read()
	if v.Languages.Digest() != languagetest.Policy(t, languagetest.Close, "en:standard,hi").Digest() {
		t.Errorf("languages %v", v.Languages.Targets())
	}
	en, _ := language.Parse("en")
	if v.Search.MinFit != rank.Exact || v.Search.TargetMinFit[en] != rank.SameSource {
		t.Errorf("search %+v", v.Search)
	}
	if v.TMDBToken.Reveal() != "a token" || !slices.ContainsFunc(v.Secrets(), func(s masked.Secret) bool { return s.Reveal() == "a token" }) {
		t.Error("the token is not read, or not said to be a secret")
	}
	if v.Paused {
		t.Error("the search is paused, and nothing is wrong")
	}
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	if want := (mediasource.Schedule{Change: 30 * time.Second, Whole: 7 * 24 * time.Hour, Hour: 3, Zone: tokyo, NewAtHour: true}); !v.Schedule.Equal(want) {
		t.Errorf("scan %+v, want %+v", v.Schedule, want)
	}
	if since := time.Since(v.Schedule.From); since < 0 || since > time.Minute {
		t.Errorf("the timetable counts from %v, want from its save", v.Schedule.From)
	}
}

// TestPausedWhileUnread: a section the search goes by that this version no longer takes has
// to be looked at. Until then subflux searches nothing by itself, since a start value can be
// what a person had switched off.
func TestPausedWhileUnread(t *testing.T) {
	for name, c := range map[string]struct {
		save   func(*rig) string
		broken string
		paused bool
	}{
		"languages":          {func(r *rig) string { return save(r, r.Languages, `{}`, nil) }, `'$.default', 'en'`, true},
		"search":             {func(r *rig) string { return save(r, r.Search, `{}`, nil) }, `'$.scan_delay_ms', 1`, true},
		"timing":             {func(r *rig) string { return save(r, r.Timing, `{"sync":false}`, nil) }, `'$.sync', 'no'`, true},
		"post_processing":    {func(r *rig) string { return save(r, r.PostProcessing, `{"strip_tags":false}`, nil) }, `'$.strip_hi', 'no'`, true},
		"embedded_subtitles": {func(r *rig) string { return save(r, r.Embedded, `{}`, nil) }, `'$.ignore_codecs', 'srt'`, true},
		"log":                {func(r *rig) string { return save(r, r.Log, `{}`, nil) }, `'$.level', 'loud'`, false}, // changes nothing outside
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if refused := c.save(r); refused != "" {
				t.Fatal(refused)
			}
			if r.read().Paused {
				t.Fatal("paused, and nothing is wrong")
			}
			r.exec("update settings_sections set body = json_set(body, " + c.broken + ") where name = '" + name + "'")
			if got := r.read().Paused; got != c.paused {
				t.Errorf("paused = %v, want %v", got, c.paused)
			}
		})
	}
}

func (r *rig) exec(q string) {
	r.t.Helper()
	if err := r.db.Save(r.t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := tx.ExecContext(ctx, q)
		return err
	}); err != nil {
		r.t.Fatal(err)
	}
}
