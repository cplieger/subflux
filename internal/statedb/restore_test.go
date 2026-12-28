package statedb

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/timing"
)

// TestRestore: an older backup with an unfinished write in it comes back. The
// write is not taken up again, a site's stop of today stays, and so does the text
// of a person's file that was timed since. A number corrected since then takes the
// lock along when the source is read.
func TestRestore(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	cfg := Config{Dir: filepath.Join(dir, "live"), Version: "test"}
	s, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	l := library{s, t}
	l.must(l.Activate(ctx, Activation{Languages: policyOf(t, "en"), Sources: []media.SourceID{"sonarr"}}))
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b))
	l.must(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))))
	l.exec("insert into locks values('tvdb-1', 1, 2, 'en', 1, 0, '')")
	backup := filepath.Join(dir, "b.db")
	l.must(l.db.Backup(ctx, backup))

	l.must(l.EndDeliver(ctx, l.video(a), "a.en.srt", true))
	l.must(l.PutCredentialDisable(ctx, CredentialDisable{Provider: "hdbits", Reason: "401"}))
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
	if ws, err := l.PendingWrites(ctx); len(ws) > 0 || err != nil {
		t.Errorf("an old write is taken up again: %+v, %v", ws, err)
	}
	if _, found, err := l.CredentialDisable(ctx, "hdbits"); !found || err != nil {
		t.Errorf("the site is asked with the refused key again: %v, %v", found, err)
	}
	if got := l.texts("select name from originals"); !slices.Equal(got, []string{"a.en.srt", "b.en.srt", "b.fr.srt"}) {
		t.Errorf("texts kept %q", got)
	}
	if got := l.texts("select name from subtitles"); len(got) > 0 {
		t.Errorf("ours since the backup %q, want none", got)
	}
	l.must(l.Activate(ctx, Activation{Languages: policyOf(t, "en"), Sources: []media.SourceID{"sonarr"}}))
	l.report("sonarr", series("x", 5), ep("1", 1, a), ep("2", 2, b))
	if got := l.locks(); !slices.Equal(got, []string{"tvdb-5 1x2 en"}) {
		t.Errorf("locks %q, want it under the number of today", got)
	}
}
