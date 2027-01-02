package app

import (
	"bufio"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

var english, _ = language.Parse("en")

const everyList = "/api/lists/now?kind=library&kind=searches&kind=history&kind=setup&kind=status&kind=backups"

// TestPagesHear: after each kind of change the live line has another version of the
// lists that show it.
func TestPagesHear(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := sourcesBoot(t, nil)
	b.jar = jar // a person may ask as often as a page does
	owner(t, b)
	at := func() map[string]any {
		_, doc := askAPI(t, b, everyList, "")
		at, _ := doc["at"].(map[string]any)
		return at
	}
	if got := slices.Sorted(maps.Keys(at())); len(got) != 6 {
		t.Fatalf("the line tells of %q, want six lists", got)
	}
	root := mediasource.Root{
		Native: mediasource.NativeRef{ID: "9", Kind: media.Movie}, Title: "Dune", Scheme: media.TMDB,
		External: media.ExternalIDs{TMDB: 438631}, Year: 2021,
	}
	key, _ := media.Choose(media.Movie, root.External, media.Numbering{Scheme: media.TMDB})
	for _, c := range []struct {
		does string
		do   func()
		want string
	}{
		{"a source is added", func() { addSource(t, b.Store, "films", "radarr", "http://127.0.0.1:9") }, wirespec.ListSetup},
		{"the source reports a film", func() {
			if _, err := b.Store.BeginRead("films", statedb.Scope{}).Report(t.Context(), &root, []mediasource.Item{{Native: "1", Title: "Dune", VideoPath: "/media/Dune.mkv"}}); err != nil {
				t.Fatal(err)
			}
		}, wirespec.ListLibrary},
		{"a site refuses a subtitle", func() {
			if err := b.Store.RecordAttempts(t.Context(), []statedb.Download{{At: time.Now(), Items: []media.Key{key}, Refusal: "different_cut"}}); err != nil {
				t.Fatal(err)
			}
		}, wirespec.ListHistory},
		{"the search says why it took nothing", func() {
			row, _, err := statedbtest.ItemRow(t.Context(), b.Store, key)
			if err == nil {
				err = b.Store.NoteRefusal(t.Context(), row.Inst, english, language.Standard, "different_cut")
			}
			if err != nil {
				t.Fatal(err)
			}
		}, wirespec.ListLibrary},
		{"something needs a look", func() { b.Status.Report(status.CodeAdminSocket, "", true, nil) }, wirespec.ListStatus},
		{"a language is chosen", func() {
			saveSection(t, b, "/api/settings/languages", "", `{"default":[{"tag":"en","variants":["standard"],"hi_counts":true}],"tagged":[],"rules":[],"close_varieties":false}`)
		}, wirespec.ListSetup},
		{"the searches are halted", func() {
			if code, doc := sendAPI(t, b, http.MethodPost, "/api/searches/pause", "", ""); code != http.StatusNoContent {
				t.Fatalf("halting = %d %v", code, doc)
			}
		}, wirespec.ListSearches},
		{"a backup is made", func() {
			firstBackup(t, b)
			code, made := sendAPI(t, b, http.MethodPost, "/api/backups/make", "", "")
			if code != http.StatusAccepted {
				t.Fatalf("a backup = %d %v", code, made)
			}
			at := "/api/backups/attempts/" + made["attempt"].(string)
			if !eventually(func() bool { _, made = askAPI(t, b, at, ""); return made["ended"] != nil }) {
				t.Errorf("the backup does not end: %v", made)
			}
		}, wirespec.ListBackups},
	} {
		before := at()
		c.do()
		if !eventually(func() bool { return at()[c.want] != before[c.want] }) {
			t.Errorf("%s: the list %q stays at %v", c.does, c.want, before[c.want])
		}
	}
}

// listen opens the line of what changes, with key or else as the person of b, and reads
// its first words.
func listen(t *testing.T, b *booted, key string) *bufio.Scanner {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+b.addr+strings.Replace(everyList, "now", "live", 1), http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	client := bundleClient(t, b)
	client.Timeout = 0
	if key != "" {
		client.Jar = nil
		req.Header.Set("Authorization", "Bearer "+key)
	} else {
		req.Header.Set("Account-Expect", b.hint)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	lines := bufio.NewScanner(resp.Body)
	if !lines.Scan() || resp.StatusCode != http.StatusOK {
		t.Fatalf("the line = %d %q, %v", resp.StatusCode, lines.Text(), lines.Err())
	}
	return lines
}

// TestLiveLineEnds: a page that listens does not hold up the end of subflux.
func TestLiveLineEnds(t *testing.T) {
	b := sourcesBoot(t, nil)
	owner(t, b)
	listen(t, b, apiKey(t, b, access.RightView))
	begun := time.Now()
	b.cancel()
	if err := b.wait(t); err != nil || time.Since(begun) > httpGrace {
		t.Errorf("Run = %v after %v, want an end well before the grace of %v", err, time.Since(begun), httpGrace)
	}
}

// TestLiveLineEndsWithTheSignIn: an open line tells what changes until the sign-in or the
// key behind it is taken away, and ends then.
func TestLiveLineEndsWithTheSignIn(t *testing.T) {
	b := sourcesBoot(t, nil)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b.jar = jar
	owner(t, b)
	key := apiKey(t, b, access.RightView)
	lines := map[string]*bufio.Scanner{"the person": listen(t, b, ""), "the key": listen(t, b, key)}
	before := map[string]any{}
	for who, line := range lines {
		before[who] = statusAt(t, line)
	}
	b.Status.Report(status.CodeAdminSocket, "", true, nil)
	for who, line := range lines {
		line.Scan() // past what was read before
		for statusAt(t, line) == before[who] {
			line.Scan()
		}
	}
	onServer(t, b, "temporary-password", "somebody@home") // ends the sign-ins and the keys
	for who, line := range lines {
		ended := make(chan struct{})
		go func() {
			for line.Scan() {
			}
			close(ended)
		}()
		select {
		case <-ended:
		case <-time.After(waitBudget):
			t.Errorf("the line of %s is still open", who)
		}
	}
}

// statusAt reads line on until it names a version of the status, and answers that.
func statusAt(t *testing.T, line *bufio.Scanner) any {
	t.Helper()
	for more := true; more; more = line.Scan() {
		data, _ := strings.CutPrefix(line.Text(), "data:")
		var doc struct {
			At map[string]any `json:"at"`
		}
		if json.Unmarshal([]byte(data), &doc) == nil && doc.At[wirespec.ListStatus] != nil {
			return doc.At[wirespec.ListStatus]
		}
	}
	t.Fatalf("the line has ended by itself: %v", line.Err())
	return nil
}
