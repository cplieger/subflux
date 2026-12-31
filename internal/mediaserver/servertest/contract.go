package servertest

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// Harness adapts one server kind to the suite.
type Harness interface {
	Kind() mediaserver.AdapterKind
	// Serve starts a fake server answering c from the kind's recorded
	// answers for the test's lifetime, failing the test on a request no
	// recording answers, and returns an entry pointing at it, its Values
	// decoded by Kind's Schema as ParseConfigs would, and what it holds.
	Serve(t testing.TB, c Case) (mediaserver.Config, *Library)
	// Refreshed lists the refresh requests the server got so far, in
	// request order, each as the server paths it names: the files of the
	// item it asks for, or the path it reports.
	Refreshed() [][]string
}

const contractID = "contract"

// cases are the suite's cases: how many videos each holds, whether its two
// videos' labels must differ, and whether a refresh of one may name the
// other's file.
var cases = []struct {
	name           Case
	videos         int
	distinct, part bool
}{
	{name: Episodes, videos: 2, part: true},
	{name: OneFile, videos: 1},
	{name: Versions, videos: 2, distinct: true},
	{name: Miss, videos: 1},
	{name: Pair, videos: 2, distinct: true, part: true},
	{name: Owners, videos: 2},
}

// Contract runs each case through a Set over h's kind that derives the
// mapping from the case's roots and the server's folders. A held video is
// refreshed by requests that each name its server path, and never the
// other video's where the two are apart, then labelled with exactly its
// recorded labels; a missed video answers as its kind declares. Two
// episodes in one file are labelled once, each version and each copy of
// the pair with its own file's labels, and two libraries over one folder
// or a library nested in another's folder are no ambiguity.
func Contract(t *testing.T, h Harness) {
	t.Helper()
	for i := range cases {
		t.Run(string(cases[i].name), func(t *testing.T) { runCase(t, h, i) })
	}
}

func runCase(t *testing.T, h Harness, i int) {
	c := &cases[i]
	cfg, lib := h.Serve(t, c.name)
	if len(lib.Videos) != c.videos {
		t.Fatalf("the harness serves %d videos, want %d", len(lib.Videos), c.videos)
	}
	if c.distinct && slices.Equal(lib.Videos[0].Labels, lib.Videos[1].Labels) {
		t.Fatalf("both videos carry the labels %+v, so the case cannot tell them apart", lib.Videos[0].Labels)
	}
	if c.name == Miss && lib.Videos[0].Miss == nil {
		t.Fatal("the miss case's video is held")
	}
	kind := h.Kind()
	cfg.ID, cfg.Type = contractID, kind.Type
	set := contractSet(t, kind, &cfg, lib)
	for j := range lib.Videos {
		var other string
		if c.part {
			other = lib.Videos[1-j].Server
		}
		checkRefresh(t, h, set, &lib.Videos[j], other)
		checkLabels(t, set, &lib.Videos[j])
	}
}

// checkRefresh refreshes v, wanting no refresh request to name other when
// other is not "".
func checkRefresh(t *testing.T, h Harness, set *mediaserver.Set, v *Video, other string) {
	t.Helper()
	before := len(h.Refreshed())
	err := set.Refresh(t.Context(), contractID, v.Local)
	sent := h.Refreshed()[before:]
	if v.Miss != nil && v.Miss.NotHeld {
		if !errors.Is(err, mediaserver.ErrNotHeld) || len(sent) != 0 {
			t.Errorf("Refresh(%s) = %v sending %v, want not held and no refresh", v.Local, err, sent)
		}
		return
	}
	if err != nil || len(sent) == 0 {
		t.Errorf("Refresh(%s) = %v sending %v, want a refresh of %s", v.Local, err, sent, v.Server)
	}
	for _, paths := range sent {
		if !slices.Contains(paths, v.Server) || other != "" && slices.Contains(paths, other) {
			t.Errorf("Refresh(%s) sent a refresh of %v, want one naming %s and not %s", v.Local, paths, v.Server, other)
		}
	}
}

// checkLabels labels v, wanting its recorded labels or its kind's miss.
func checkLabels(t *testing.T, set *mediaserver.Set, v *Video) {
	t.Helper()
	want := mediaserver.ServerLabels{Server: contractID, Labels: v.Labels}
	switch {
	case v.Miss == nil:
	case v.Miss.NotHeld:
		want.Labels, want.NotHeld = nil, true
	default:
		want.Labels, want.Err = nil, "media server "+contractID+": labels failed: "+v.Miss.Err
	}
	sl, err := set.Labels(t.Context(), v.Local)
	if err != nil || len(sl) != 1 {
		t.Fatalf("Labels(%s) = %+v %v, want one server's answer", v.Local, sl, err)
	}
	got := sl[0]
	if got.Server != want.Server || got.Err != want.Err || got.NotHeld != want.NotHeld || !slices.Equal(got.Labels, want.Labels) {
		t.Errorf("Labels(%s) = %+v, want %+v", v.Local, got, want)
	}
}

// probeTable is one server's recorded ingest probe: each row one sidecar,
// <stem>.<segment>[.<hi_token>].srt, written beside a test movie by itself,
// and the tag and hearing-impaired flag the server stored for it.
type probeTable struct {
	Server   string     `json:"server"`
	Recorded string     `json:"recorded"`
	Written  []probeRow `json:"written"`
	Read     []probeRow `json:"read"`
}

// probeRow is one sidecar; Gap, on a written row, records why the server
// stores another tag, which the row must then still show.
type probeRow struct {
	Tag       string `json:"tag"`
	Segment   string `json:"segment"`
	HIToken   string `json:"hi_token,omitempty"`
	ServerTag string `json:"server_tag"`
	Gap       string `json:"gap,omitempty"`
	ServerHI  bool   `json:"server_hi"`
}

// SpellingTable checks the server's recorded ingest probe at path against
// what subflux writes today. Each written row's segment is
// FilenameTag of its tag, its hi_token "", "hi" or "sdh", and it passes: the
// stored tag grades Exact for the tag written and the stored flag is set
// exactly when a token was. A row recording a gap must still fail, so a gap
// the server closed is noticed. Each read row is a spelling subflux reads but
// never writes, and the server misread it.
func SpellingTable(t *testing.T, path string) {
	t.Helper()
	tab := readProbe(t, path)
	for i := range tab.Written {
		t.Run(tab.Written[i].spelling(), func(t *testing.T) { checkWritten(t, &tab.Written[i]) })
	}
	for i := range tab.Read {
		t.Run("read "+tab.Read[i].spelling(), func(t *testing.T) { checkRead(t, &tab.Read[i]) })
	}
}

func readProbe(t *testing.T, path string) probeTable {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var tab probeTable
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&tab); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if tab.Server == "" || tab.Recorded == "" || len(tab.Written) == 0 {
		t.Fatalf("%s names no server, no recording or no written row", path)
	}
	seen := map[string]bool{}
	all := slices.Concat(tab.Written, tab.Read)
	for i := range all {
		sp := all[i].spelling()
		if seen[sp] {
			t.Fatalf("%s records %s twice", path, sp)
		}
		seen[sp] = true
	}
	return tab
}

func (r *probeRow) spelling() string {
	if r.HIToken == "" {
		return r.Segment
	}
	return r.Segment + "." + r.HIToken
}

func checkWritten(t *testing.T, r *probeRow) {
	written, stored := mustParse(t, r.Tag), mustParse(t, r.ServerTag)
	if got := language.FilenameTag(written); got != r.Segment {
		t.Errorf("FilenameTag(%s) = %q, but the probe wrote %q", r.Tag, got, r.Segment)
	}
	if !slices.Contains([]string{"", "hi", "sdh"}, r.HIToken) {
		t.Errorf("hi_token %q is not a hearing-impaired token", r.HIToken)
	}
	g := language.Policy{}.Grade(written, stored)
	pass := g.Class == language.Exact && r.ServerHI == (r.HIToken != "")
	if pass != (r.Gap == "") {
		class, _ := g.Class.MarshalText()
		t.Errorf("%s stored as %s (HI %v) grades %s: pass %v, but the row records gap %q", r.spelling(), r.ServerTag, r.ServerHI, class, pass, r.Gap)
	}
}

func checkRead(t *testing.T, r *probeRow) {
	read := mustParse(t, r.Tag)
	if means, ok := language.Misspelt(r.Segment); !ok || means != read {
		t.Errorf("the server misreads %s for %s, but subflux offers no better name for it", r.Segment, r.Tag)
	}
	if language.FilenameTag(read) == r.Segment {
		t.Errorf("subflux writes %s for %s, but the server misreads it", r.Segment, r.Tag)
	}
	if g := (language.Policy{}).Grade(read, mustParse(t, r.ServerTag)); g.Class == language.Exact {
		t.Errorf("%s stored as %q grades Exact for %s, but the row records a misread", r.Segment, r.ServerTag, r.Tag)
	}
}

// mustParse parses a recorded tag, "" being no language.
func mustParse(t *testing.T, raw string) language.Tag {
	t.Helper()
	tag, ok := language.Parse(raw)
	if !ok {
		t.Fatalf("the recorded tag %q does not parse", raw)
	}
	return tag
}

func contractSet(t *testing.T, kind mediaserver.AdapterKind, cfg *mediaserver.Config, lib *Library) *mediaserver.Set {
	t.Helper()
	alerts, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatalf("status.New = %v", err)
	}
	read := func(context.Context) ([]string, []media.SourceID) { return slices.Clone(lib.Roots), nil }
	dirs := slices.Concat(lib.Roots, lib.Dirs)
	for _, v := range lib.Videos {
		dirs = append(dirs, filepath.Dir(v.Local))
	}
	dir := Tree(dirs...)
	set, err := mediaserver.NewSet([]mediaserver.AdapterKind{kind}, []mediaserver.Config{*cfg}, mediasource.Deps{Logger: slog.New(slog.DiscardHandler)}, alerts, read, dir, nil)
	if err != nil {
		t.Fatalf("NewSet = %v", err)
	}
	set.Activate()
	if got := set.Servers(); !slices.Equal(got, []string{contractID}) {
		t.Fatalf("Servers = %v, want the contract entry built", got)
	}
	t.Cleanup(func() {
		// t.Context is already cancelled when cleanups run.
		if err := set.Shutdown(context.Background()); err != nil {
			t.Errorf("Shutdown = %v", err)
		}
	})
	return set
}
