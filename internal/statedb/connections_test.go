package statedb

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
)

func aSource(id string) mediasource.Config {
	return mediasource.Config{ID: media.SourceID(id), Type: "sonarr", URL: "http://" + id, APIKey: masked.NewSecret("key of " + id), Enabled: true}
}

// add stores a source, or fails the test.
func (l library) add(id string) {
	l.t.Helper()
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := l.AddSource(ctx, tx, new(aSource(id)))
		return err
	})
}

func (l library) change(do func(context.Context, *sqlitestore.Tx) error) {
	l.t.Helper()
	l.must(l.Change(l.t.Context(), "change a source", do))
}

func (l library) row(id string) SourceRow {
	l.t.Helper()
	all, err := l.Sources(l.t.Context())
	l.must(err)
	i := slices.IndexFunc(all, func(r SourceRow) bool { return string(r.ID) == id })
	if i < 0 {
		l.t.Fatalf("there is no source %s", id)
	}
	return all[i]
}

// edit saves id with do's changes and answers the save's error.
func (l library) edit(id string, do func(*mediasource.Config)) error {
	l.t.Helper()
	r := l.row(id)
	c := r.Config
	c.APIKey = masked.Secret{}
	do(&c)
	return l.Change(l.t.Context(), "save a source", func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, _, err := l.SaveSource(ctx, tx, Seen{Tag: r.Tag}, &c, anywhere)
		return err
	})
}

func otherKey(c *mediasource.Config)     { c.APIKey = masked.NewSecret("another") }
func otherAddress(c *mediasource.Config) { c.URL = "http://elsewhere" }
func otherTags(c *mediasource.Config)    { c.ExcludeTags = []string{"kids"} }
func otherPaths(c *mediasource.Config) {
	c.PathMappings = []mediasource.PathMapping{{From: "/tv", To: "/new"}}
}

func TestSourceRoundTrip(t *testing.T) {
	l := newLibrary(t, "tv")
	was := l.row("tv")
	if want := aSource("tv"); was.APIKey.Reveal() != "key of tv" || was.Key != settings.Usable || was.Tag == "" || was.Number == 0 || was.ExcludeTags != nil || was.URL != want.URL || !was.Enabled {
		t.Errorf("a new one: %+v", was)
	}
	for text := range slices.Values(l.texts("select api_key from sources")) {
		if text == "" || strings.Contains(text, "key of tv") {
			t.Errorf("the key lies there as %q", text)
		}
	}
	want := was.Config
	want.URL, want.PublicURL, want.ExcludeTags, want.Enabled = "http://b", "https://tv", []string{}, false
	l.must(l.edit("tv", func(c *mediasource.Config) { want.APIKey, *c = c.APIKey, want; c.APIKey = masked.Secret{} }))
	got := l.row("tv")
	want.APIKey, want.Number = was.APIKey, got.Number
	if !reflect.DeepEqual(got.PathMappings, []mediasource.PathMapping{}) || got.ExcludeTags == nil || !got.APIKey.Equal(want.APIKey) || got.URL != want.URL || got.PublicURL != want.PublicURL || got.Enabled {
		t.Errorf("read back %+v, want %+v", got.Config, want)
	}
	if got.Tag == was.Tag {
		t.Error("a save left the tag")
	}
}

func TestSourceRefusals(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "tv")
	r := l.row("tv")
	save := func(tag string, c mediasource.Config) error {
		return l.Change(ctx, "save", func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, _, err := l.SaveSource(ctx, tx, Seen{Tag: tag}, &c, anywhere)
			return err
		})
	}
	add := func(c mediasource.Config) error {
		return l.Change(ctx, "add", func(ctx context.Context, tx *sqlitestore.Tx) error { _, err := l.AddSource(ctx, tx, &c); return err })
	}
	field := func(err error, path string, code errcode.Code) bool {
		f, ok := errors.AsType[errcode.FieldErrors](err)
		return ok && len(f) == 1 && f[0].Path == path && f[0].Code == code
	}
	if err := save("an old tag", r.Config); !errors.Is(err, ErrStaleConnection) {
		t.Errorf("under an old tag: %v", err)
	}
	if err := save(r.Tag, aSource("gone")); !errors.Is(err, ErrNoConnection) {
		t.Errorf("one that is not there: %v", err)
	}
	if err := l.edit("tv", func(c *mediasource.Config) { c.Type = "radarr" }); !field(err, "type", errcode.FieldEnum) {
		t.Errorf("another kind: %v", err)
	}
	if err := l.edit("tv", func(c *mediasource.Config) { otherAddress(c); otherPaths(c) }); !field(err, "path_mappings", FieldAddressFirst) {
		t.Errorf("address and paths at once: %v", err)
	}
	if err := add(aSource("tv")); !field(err, "id", errcode.FieldDuplicate) {
		t.Errorf("an id twice: %v", err)
	}
	if err := add(mediasource.Config{ID: "x", Type: "sonarr", URL: "http://x"}); !field(err, "api_key", errcode.FieldRequired) {
		t.Errorf("no key: %v", err)
	}
	for i := range mediasource.MaxSources - 1 {
		l.add("s" + string(rune('a'+i)))
	}
	if err := add(aSource("more")); !errors.Is(err, ErrConnectionsFull) {
		t.Errorf("one too many: %v", err)
	}
	if got := l.row("tv"); got.Tag != r.Tag || got.Number != r.Number {
		t.Error("a refused save changed it")
	}
}

// TestSourceEdits: what an edit of a source and a new install behind it do to its
// cursor and to what is known of it.
func TestSourceEdits(t *testing.T) {
	ctx := t.Context()
	start := func(t *testing.T, proof string) library {
		l := newLibrary(t, "sonarr")
		c := &Cursor{Proof: proof, Kinds: []media.Kind{media.Episode}, Position: cursorAt(t, "7")}
		l.must(l.BeginRead("sonarr", Scope{}).End(ctx, End{Whole: true, Cursor: c}))
		if got, found, err := l.SourceCursor(ctx, "sonarr"); !found || err != nil || !reflect.DeepEqual(got, *c) {
			t.Fatalf("cursor %+v, %v, %v; want %+v", got, found, err, *c)
		}
		return l
	}
	both := func(a, b func(*mediasource.Config)) func(*mediasource.Config) {
		return func(c *mediasource.Config) { a(c); b(c) }
	}
	for _, c := range []struct {
		edit                          func(*mediasource.Config)
		name, proof, now              string
		number, whole, pending, moved bool // a new number, a whole read next, in doubt, another install
	}{
		{name: "nothing", proof: "i", now: "i", edit: func(*mediasource.Config) {}},
		{name: "the same key once more", proof: "i", now: "i", edit: func(c *mediasource.Config) { c.APIKey = masked.NewSecret("key of sonarr") }},
		{name: "the public address", proof: "i", now: "i", edit: func(c *mediasource.Config) { c.PublicURL = "https://tv" }},
		{name: "switched off", proof: "i", now: "i", number: true, edit: func(c *mediasource.Config) { c.Enabled = false }},
		{name: "the same install by another address", proof: "i", now: "i", number: true, pending: true, edit: otherAddress},
		{name: "the same install by another key", proof: "i", now: "i", number: true, pending: true, edit: otherKey},
		{name: "another install", proof: "i", now: "j", number: true, pending: true, moved: true, edit: otherAddress},
		{name: "one that no longer says who it is", proof: "i", number: true, pending: true, moved: true, edit: otherAddress},
		{name: "another address of one that never said", number: true, whole: true, edit: otherAddress},
		{name: "other tags", proof: "i", now: "i", number: true, whole: true, edit: otherTags},
		{name: "other paths", proof: "i", now: "i", number: true, whole: true, edit: otherPaths},
		{name: "other tags and address", proof: "i", now: "i", number: true, whole: true, pending: true, edit: both(otherTags, otherAddress)},
		{name: "another install behind the same address", proof: "i", now: "j", moved: true, edit: func(*mediasource.Config) {}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := start(t, c.proof)
			was := l.row("sonarr")
			l.must(l.edit("sonarr", c.edit))
			got := l.row("sonarr")
			if got.Number != was.Number != c.number || got.Number < was.Number || got.Pending != c.pending {
				t.Errorf("number %d after %d, pending %v; want a new one %v, pending %v", got.Number, was.Number, got.Pending, c.number, c.pending)
			}
			if _, found, err := l.SourceCursor(ctx, "sonarr"); found == c.whole || err != nil {
				t.Errorf("a cursor is left: %v, %v; want %v", found, err, !c.whole)
			}
			moved, err := l.ConfirmScope(ctx, "sonarr", got.Number, c.now)
			if moved != (c.moved || c.whole && c.proof != c.now) || err != nil {
				t.Errorf("another install: %v, %v; want %v", moved, err, c.moved)
			}
			if l.row("sonarr").Pending {
				t.Error("it is still in doubt after its answer")
			}
		})
	}
}

// TestOldNumberSavesNothing: what a read or an answer brings that began before an
// edit is refused.
func TestOldNumberSavesNothing(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	old := l.row("sonarr").Number
	read := l.BeginRead("sonarr", Scope{Number: old})
	x := series("x", 1)
	if _, err := read.Report(ctx, &x, []mediasource.Item{ep("1", 1, a)}); err != nil {
		t.Fatal(err)
	}
	l.must(l.edit("sonarr", otherTags))
	y := series("y", 2)
	if _, err := read.Report(ctx, &y, []mediasource.Item{ep("2", 1, b)}); !errors.Is(err, ErrSourceInactive) {
		t.Errorf("a title of the old read: %v", err)
	}
	if err := read.End(ctx, End{Whole: true}); !errors.Is(err, ErrSourceInactive) {
		t.Errorf("the end of the old read: %v", err)
	}
	if _, err := l.ConfirmScope(ctx, "sonarr", old, "i"); !errors.Is(err, ErrSourceInactive) {
		t.Errorf("the old answer: %v", err)
	}
	if got := l.texts("select native from titles"); !slices.Equal(got, []string{"x"}) {
		t.Errorf("titles %q, want what was stored before the edit", got)
	}
}

// TestInDoubtNothingIsWritten: behind another address nobody writes for the titles
// until the install has said that it is the same.
func TestInDoubtNothingIsWritten(t *testing.T) {
	ctx := t.Context()
	l := writing(t)
	e1 := key(t, "tvdb-1", 1)
	if _, err := l.ConfirmScope(ctx, "sonarr", 0, "i"); err != nil {
		t.Fatal(err)
	}
	l.must(l.edit("sonarr", otherAddress))
	if err := l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, e1)); !errors.Is(err, ErrKeyHeld) {
		t.Errorf("in doubt: %v, want ErrKeyHeld", err)
	}
	if other, err := l.ConfirmScope(ctx, "sonarr", 0, "i"); other || err != nil {
		t.Fatalf("the same install: %v, %v", other, err)
	}
	l.must(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, e1)))
}

// TestChangedMapping: after an edit of the paths alone the source's numbers for files
// still say which file is which, so our subtitles go along; behind another address
// that does not say who it is they do not.
func TestChangedMapping(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*mediasource.Config)
		want string
	}{
		"other paths":     {otherPaths, "/new/a.en.srt of /new/a.mkv"},
		"another address": {otherAddress, "/tv/X/a.en.srt of " + a},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLibrary(t, "sonarr")
			l.report("sonarr", series("x", 1), ep("1", 1, a))
			l.made("tvdb-1", 1, a)
			l.must(l.edit("sonarr", c.edit))
			l.report("sonarr", series("x", 1), ep("1", 1, "/new/a.mkv"))
			l.want(together(moved("tvdb-1-1", "tvdb-1 1x1"), map[string]string{"ours tvdb-1-1": c.want}))
		})
	}
}

func TestDeleteSource(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "anime")
	l.must(l.Activate(ctx, Activation{Languages: policyOf(t, "en")}))
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b))
	l.report("sonarr", series("only", 5), ep("5", 1, c))
	l.report("anime", series("y", 1), ep("9", 1, a))
	l.made("tvdb-1", 2, b)
	r := l.row("sonarr")
	if _, only, err := l.Source(ctx, "sonarr"); err != nil || only != 1 {
		t.Errorf("%d titles are said to be only there, %v; want 1", only, err)
	}
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		return l.DeleteSource(ctx, tx, "sonarr", Seen{Tag: r.Tag})
	})
	if got := l.texts("select native from titles"); !slices.Equal(got, []string{"y"}) {
		t.Errorf("titles %q, want those of the source that is left", got)
	}
	if got := l.texts("select path from videos"); !slices.Equal(got, []string{a}) {
		t.Errorf("videos %q", got)
	}
	l.want(moved("tvdb-1-2", "tvdb-1 1x2"))
	l.must(l.Recount(ctx))
	if got := l.gaps(); !slices.Equal(got, []string{"tvdb-1 en 1: 0 exact, 0 close, 1 lacking, 1 unknown, 0 locked"}) {
		t.Errorf("gaps %q", got)
	}
	l.add("sonarr")
	if again := l.row("sonarr"); again.Number <= r.Number {
		t.Errorf("added anew it has number %d, after %d", again.Number, r.Number)
	}
}

func TestSwitchedOffKeepsAndWaits(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "anime")
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b))
	l.report("anime", series("y", 1), ep("9", 1, a))
	l.must(l.edit("sonarr", func(c *mediasource.Config) { c.Enabled = false }))
	if got := l.texts("select path from videos order by path"); !slices.Equal(got, []string{a, b}) {
		t.Errorf("videos %q, want all kept", got)
	}
	work, err := l.NextWork(ctx, 10)
	if err != nil || len(work) != 1 {
		t.Fatalf("%d searches, %v; want the one of the source that is on", len(work), err)
	}
	l.must(l.edit("sonarr", func(c *mediasource.Config) { c.Enabled = true }))
	if work, err = l.NextWork(ctx, 10); err != nil || len(work) != 2 {
		t.Errorf("%d searches once it is on again, %v; want 2", len(work), err)
	}
}

func TestMediaServers(t *testing.T) {
	ctx := t.Context()
	l := writing(t)
	plex := mediaserver.Config{ID: "plex", Type: "plex", URL: "http://plex", APIKey: masked.NewSecret("token"), Enabled: true}
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := l.AddMediaServer(ctx, tx, &plex)
		return err
	})
	one := func() ServerRow {
		t.Helper()
		all, err := l.MediaServers(ctx)
		if err != nil || len(all) != 1 {
			t.Fatalf("%+v, %v; want one", all, err)
		}
		return all[0]
	}
	was := one()
	next := plex
	next.APIKey, next.URL, next.PathMappings = masked.Secret{}, "http://plex:32400", []mediasource.PathMapping{{From: "/srv", To: "/tv"}}
	save := func(tag string) error {
		return l.Change(ctx, "save", func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, err := l.SaveMediaServer(ctx, tx, Seen{Tag: tag}, &next, anywhere)
			return err
		})
	}
	l.must(save(was.Tag))
	if got := one(); got.APIKey.Reveal() != "token" || got.URL != next.URL || !slices.Equal(got.PathMappings, next.PathMappings) || got.Tag == was.Tag {
		t.Errorf("read back %+v", got)
	}
	if err := save(was.Tag); !errors.Is(err, ErrStaleConnection) {
		t.Errorf("under the old tag: %v", err)
	}
	next.APIKey = masked.NewSecret("new")
	l.must(save(one().Tag))
	if got := one(); got.APIKey.Reveal() != "new" || got.Key != settings.Usable {
		t.Errorf("the new key: %+v", got)
	}
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		return l.DeleteMediaServer(ctx, tx, "plex", Seen{Tag: one().Tag})
	})
	if all, err := l.MediaServers(ctx); err != nil || len(all) > 0 {
		t.Errorf("after the deletion: %+v, %v", all, err)
	}
}

// TestSavedOnceWhenSentAgain: a save whose answer was lost is known when it comes
// again, and changes nothing; another one under the old tag is refused.
func TestSavedOnceWhenSentAgain(t *testing.T) {
	l := newLibrary(t, "tv")
	first := l.row("tv")
	save := func(by Seen, address string) error {
		c := first.Config
		c.PublicURL = address
		return l.Change(t.Context(), "save a source", func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, _, err := l.SaveSource(ctx, tx, by, &c, anywhere)
			return err
		})
	}
	by := Seen{Tag: first.Tag, Attempt: "one"}
	if err := save(by, "https://tv.example"); err != nil {
		t.Fatal(err)
	}
	saved := l.row("tv")
	if err := save(by, "https://tv.example"); err != nil || l.row("tv").Tag != saved.Tag {
		t.Errorf("sent again: %v, with a new tag: %v; want no refusal and no change", err, l.row("tv").Tag != saved.Tag)
	}
	for what, other := range map[string]Seen{"another save": {first.Tag, "two"}, "one that cannot be known": {first.Tag, ""}, "one from another state": {"earlier", "one"}} {
		if err := save(other, ""); !errors.Is(err, ErrStaleConnection) {
			t.Errorf("%s under the old tag = %v, want ErrStaleConnection", what, err)
		}
	}
	if err := save(Seen{saved.Tag, "three"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := save(by, "https://tv.example"); !errors.Is(err, ErrStaleConnection) {
		t.Errorf("sent again after another save = %v, want ErrStaleConnection", err)
	}
}

// TestDropDuringCount: a source that goes while the titles are counted makes the count
// begin anew, since those counted already can have been its own too.
func TestDropDuringCount(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "anime")
	l.must(l.Activate(ctx, Activation{Languages: policyOf(t, "en")}))
	l.report("sonarr", series("x", 1), ep("1", 1, a))
	l.report("sonarr", series("z", 2), ep("2", 1, b))
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		for _, q := range []string{
			"create temp table seen (name text)",
			"create temp trigger seen_again after insert on main.missing begin insert into seen values (new.name); end",
			"create temp trigger seen_too after update on main.missing begin insert into seen values (new.name); end",
			"create temp table dropped (once integer)",
			`create temp trigger drop_one after insert on seen when new.name = 'tvdb-2' and not exists (select 1 from dropped)
				begin insert into dropped values (1); update rules set counted = min(counted, 0) - 1; end`,
			"update rules set counted = 0",
		} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	l.must(l.Recount(ctx))
	var first, done int
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		return tx.QueryRowContext(ctx, "select (select count(*) from seen where name = 'tvdb-1'), counted from rules").Scan(&first, &done)
	})
	if first != 2 || done != 1 {
		t.Errorf("the first title was counted %d times and the count stands at %d; want it counted again after the drop, and the count at its end", first, done)
	}
}

// TestActivateSaysWhenItDidNotCount: a count that failed is an error, so that whoever
// put the rules in force tries again, and then it is done.
func TestActivateSaysWhenItDidNotCount(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	l.report("sonarr", series("x", 1), ep("1", 1, a))
	run := func(q string) {
		t.Helper()
		l.change(func(ctx context.Context, tx *sqlitestore.Tx) error { _, err := tx.ExecContext(ctx, q); return err })
	}
	run("create temp trigger no_count before insert on main.missing begin select raise(abort, 'the disk is full'); end")
	rules := Activation{Languages: policyOf(t, "en")}
	if err := l.Activate(ctx, rules); err == nil {
		t.Error("Activate = nil though nothing was counted")
	}
	run("drop trigger no_count")
	l.must(l.Activate(ctx, rules))
	if got := l.gaps(); len(got) != 1 {
		t.Errorf("gaps %q after the second try, want the one title's", got)
	}
}

// anywhere lets a stored key go to each address.
func anywhere() error { return nil }

// TestKeyIsSealedForItsAddress: a stored key goes to another address only when whoever saves
// may send it there, and an address somebody has changed in the file opens none.
func TestKeyIsSealedForItsAddress(t *testing.T) {
	l := newLibrary(t, "tv")
	never := errors.New("not by you")
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := l.AddMediaServer(ctx, tx, &mediaserver.Config{ID: "home", Type: "plex", URL: "http://plex", APIKey: masked.NewSecret("key of home")})
		return err
	})
	server := func() ServerRow {
		r, err := l.MediaServer(t.Context(), "home")
		l.must(err)
		return r
	}
	save := func(address string, may func() error) (source, media error) {
		s, m := l.row("tv"), server()
		s.URL, s.APIKey, m.URL, m.APIKey = address, masked.Secret{}, address, masked.Secret{}
		source = l.Change(t.Context(), "move a source", func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, _, err := l.SaveSource(ctx, tx, Seen{Tag: s.Tag}, &s.Config, may)
			return err
		})
		media = l.Change(t.Context(), "move a media server", func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, err := l.SaveMediaServer(ctx, tx, Seen{Tag: m.Tag}, &m.Config, may)
			return err
		})
		return source, media
	}
	first := l.row("tv").URL
	if s, m := save("http://elsewhere", func() error { return never }); !errors.Is(s, never) || !errors.Is(m, never) || l.row("tv").URL != first || server().URL != "http://plex" {
		t.Errorf("a save that may not move the key = %v, %v; want it refused and nothing changed", s, m)
	}
	if s, m := save("http://elsewhere", anywhere); s != nil || m != nil || l.row("tv").APIKey.Reveal() != "key of tv" || server().APIKey.Reveal() != "key of home" || server().URL != "http://elsewhere" {
		t.Errorf("a save that may = %v, %v; want the keys at the new address", s, m)
	}
	l.exec("update sources set url = 'http://stranger'")
	l.exec("update media_servers set url = 'http://stranger'")
	if s, m := l.row("tv"), server(); !s.APIKey.IsZero() || s.Key != settings.Again || !m.APIKey.IsZero() || m.Key != settings.Again {
		t.Errorf("an address changed in the file: the keys open, %v and %v", s.Key, m.Key)
	}
}
