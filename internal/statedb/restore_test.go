package statedb

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/go/callgate"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/timing"
)

// TestRestore: an older backup with an unfinished write in it comes back. The
// write is not taken up again, a site's stop of today stays, and so does the text
// of a person's file that was timed since. A number corrected since then takes the
// lock along when the source is read.
func TestRestore(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	keys, err := sealed.OpenKeyFile(ctx, filepath.Join(dir, "keys", "key"))
	if err == nil {
		err = keys.Create(ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keys.Close() })
	cfg := Config{Dir: filepath.Join(dir, "live"), Version: "test", Keys: keys.Sealer()}
	s, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	l := library{s, t}
	l.add("anime")
	l.add("films")
	l.add("sonarr")
	l.must(l.Activate(ctx, Activation{Languages: policyOf(t, "en")}))
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b))
	l.must(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))))
	l.exec("insert into locks values('tvdb-1', 1, 2, 'en', 1, 0, '')")
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := l.AddMediaServer(ctx, tx, &mediaserver.Config{ID: "plex", Type: "plex", URL: "http://plex", APIKey: masked.NewSecret("token"), Enabled: true})
		return err
	})
	backup := filepath.Join(dir, "b.db")
	l.must(l.db.Backup(ctx, backup))

	l.must(l.edit("sonarr", otherKey))
	l.must(l.edit("anime", otherAddress))
	last := l.row("films").Number + 10
	l.exec("update connection_numbers set last = ?", last)
	films := l.row("films")
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		return l.DeleteSource(ctx, tx, "films", Seen{Tag: films.Tag})
	})
	l.must(l.EndDeliver(ctx, l.video(a), "a.en.srt", true))
	l.must(l.PutCredentialDisable(ctx, CredentialDisable{Provider: "hdbits", Reason: "401"}))
	l.must(l.Pause(ctx, 7))
	l.must(l.PutDisable(ctx, "server/source/sonarr", callgate.Record{Fingerprint: "one", Reason: callgate.DisableRepeated}))
	mine := cues(t, "mine")
	rec := FileRecord{Inst: l.video(b), Name: "b.en.srt", Tag: tag("en"), Timing: timing.Shift{Ms: 5}, Identity: Identity{Size: 1, SHA256: [32]byte{7}}}
	l.must(l.BeginRetime(ctx, b, rec, &mine))
	l.must(l.EndRetime(ctx, rec.Inst, rec.Name, true))
	under := FileRecord{Inst: l.video(b), Name: "b.fr.srt", Tag: tag("fr"), Timing: timing.Shift{Ms: 5}, Identity: Identity{Size: 1, SHA256: [32]byte{8}}}
	l.must(l.BeginRetime(ctx, b, under, &mine))
	l.must(s.Close(ctx))

	l.must(sqlitestore.Restore(ctx, cfg.set(), sqlitestore.Restoring{File: file, Backup: backup}))
	if s, err = Open(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(ctx) })
	l = library{s, t}
	if line, err := l.Line(ctx, nil, 3); err != nil || line.PausedSince.IsZero() {
		t.Errorf("the searches: %+v, %v; want them halted as they were", line, err)
	}
	// A key goes to the address it was given for and to no other.
	for id, want := range map[string]string{"sonarr": "another", "anime": "", "films": ""} {
		state := settings.Usable
		if want == "" {
			state = settings.Again
		}
		if r := l.row(id); r.APIKey.Reveal() != want || r.Key != state || r.Number <= last || r.URL != "http://"+id {
			t.Errorf("%s after the restore: key %s at %s, number %d after %d; want %s", id, r.Key, r.URL, r.Number, last, state)
		}
	}
	if ws, err := l.PendingWrites(ctx); len(ws) > 0 || err != nil {
		t.Errorf("an old write is taken up again: %+v, %v", ws, err)
	}
	if _, found, err := l.CredentialDisable(ctx, "hdbits"); !found || err != nil {
		t.Errorf("the site is asked with the refused key again: %v, %v", found, err)
	}
	if kept, err := l.Disables(ctx, "server/source/sonarr"); len(kept) != 1 || err != nil {
		t.Errorf("the source is asked with the refused key again: %v, %v", kept, err)
	}
	first, _, err := l.Untold(ctx, "plex", 0)
	second, _, serr := l.Untold(ctx, "plex", first.ID)
	if err := errors.Join(err, serr); err != nil || first.Path != a || second.Path != b {
		t.Errorf("plex still has to look at %q and %q (%v), want both videos whose files changed since the backup", first.Path, second.Path, err)
	}
	if got := l.texts("select name from originals"); !slices.Equal(got, []string{"a.en.srt", "b.en.srt", "b.fr.srt"}) {
		t.Errorf("texts kept %q", got)
	}
	if got := l.texts("select name from subtitles"); len(got) > 0 {
		t.Errorf("ours since the backup %q, want none", got)
	}
	l.must(l.Activate(ctx, Activation{Languages: policyOf(t, "en")}))
	l.report("sonarr", series("x", 5), ep("1", 1, a), ep("2", 2, b))
	if got := l.locks(); !slices.Equal(got, []string{"tvdb-5 1x2 en"}) {
		t.Errorf("locks %q, want it under the number of today", got)
	}
}

// TestEarlierWithTheSameRefusedKey: going back to an older file works also when that one
// knows a key as refused that is refused today, and it then knows those of today alone.
func TestEarlierWithTheSameRefusedKey(t *testing.T) {
	old, now, ctx := newLibrary(t, "sonarr"), newLibrary(t, "sonarr"), t.Context()
	for _, name := range []string{"server/source/sonarr", "server/source/gone"} {
		old.must(old.PutDisable(ctx, name, callgate.Record{Fingerprint: "one", Reason: callgate.DisableRepeated}))
	}
	now.must(now.PutDisable(ctx, "server/source/sonarr", callgate.Record{Fingerprint: "one", Reason: callgate.DisableRepeated}))
	old.must(now.db.Read(ctx, func(ctx context.Context, today *sqlitestore.Tx) error {
		return old.db.Save(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error { return earlier(ctx, today, tx) })
	}))
	if got := old.texts("select server from refused_keys"); !slices.Equal(got, []string{"server/source/sonarr"}) {
		t.Errorf("refused: %q, want that of today", got)
	}
}
