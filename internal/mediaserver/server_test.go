package mediaserver_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediaserver/jellyfin"
	"github.com/cplieger/subflux/internal/mediaserver/plex"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
)

// These tests run the Set over each real adapter and its real library
// client, against a fake server answering with recorded answers. Every
// request the fake received is asserted, described by method, route and
// key or path.

const (
	// serverID names no server type, so a text naming one came from
	// somewhere else.
	serverID = "living-room"
	// sentinel is the credential, and the reason phrase and body of every
	// failure the fake writes: no text subflux writes may carry it.
	sentinel = "SECRET-SENTINEL"
	// localMedia is subflux's local media root in the recorded layout.
	localMedia = "/mnt/media"
)

// realKind is one real adapter with what its fake server needs.
type realKind struct {
	kind mediaserver.AdapterKind
	// prefix is the recorded layout's server media root, and folders the
	// recorded library list of that layout.
	prefix, folders string
	// lib is the handle of each recorded library folder under prefix: a
	// Plex section key, a Jellyfin library id.
	lib map[string]string
	// moved is a recorded library list cut to the libraries of libs, each
	// moved to its folders.
	moved func(t testing.TB, name string, libs map[string][]string) recording
	// refreshed is what a Refresh of path sends after the folder read, its
	// owners being libs, and refreshErr what the default answers make it
	// return.
	refreshed  func(path string, libs ...string) []string
	refreshErr error
	describe   func(r *http.Request, body []byte) string
	defaults   func(t testing.TB, f *fakeServer)
	name       string
	secret     string
}

func realKinds() []realKind {
	return []realKind{
		{
			name: "plex", kind: plex.Kind, secret: "token", describe: describePlex,
			prefix: "/data/plexmedia", folders: "plex/testdata/sections/sections-probe.json",
			lib:   map[string]string{"movies": "1", "tv": "2", "x/Movies": "3", "y/Movies": "4"},
			moved: plexSections, refreshed: plexSearched, refreshErr: mediaserver.ErrNotHeld,
			defaults: func(t testing.TB, f *fakeServer) {
				for _, key := range []string{"1", "2", "3", "4", "5", "6"} {
					f.serveRoute("GET /library/sections/"+key+"/all", load(t, "plex/testdata/search/counted-zero.json"))
				}
			},
		},
		{
			name: "jellyfin", kind: jellyfin.Kind, secret: "api_key", describe: describeJellyfin,
			prefix: "/srv/jfmedia", folders: "jellyfin/testdata/answers/virtual-folders-probe.json",
			lib:   map[string]string{"movies": jfLib(1), "tv": jfLib(4), "x/Movies": jfLib(3), "y/Movies": jfLib(2)},
			moved: jellyfinLibraries, refreshed: jellyfinUpdated,
			defaults: func(t testing.TB, f *fakeServer) {
				f.serveRoute("POST /Library/Media/Updated", load(t, "jellyfin/testdata/answers/media-updated-videofile.json"))
				f.serveRoute("GET /Items", load(t, "jellyfin/testdata/answers/items-by-name-no-hit.json"))
			},
		},
	}
}

// jfLib is the placeholder id of the recorded Jellyfin library n.
func jfLib(n int) string { return fmt.Sprintf("%032x", 0x100+n) }

// probeDir is subflux's local tree in the recorded layout, where the Kids
// library the server nests in movies is a directory holding a film too; any
// other path is read from disk.
type probeDir struct{ kids string }

func newProbeDir(t testing.TB) probeDir {
	kids := t.TempDir()
	if err := os.Mkdir(kids+"/Film (2020)", 0o755); err != nil {
		t.Fatal(err)
	}
	return probeDir{kids: kids}
}

func (d probeDir) path(name string) string {
	if name == localMedia+"/movies/Kids" {
		return d.kids
	}
	return name
}

func (d probeDir) ReadDir(name string) ([]fs.DirEntry, error) {
	return mediaserver.OSDir.ReadDir(d.path(name))
}

func (d probeDir) Stat(name string) (fs.FileInfo, error) { return mediaserver.OSDir.Stat(d.path(name)) }

// probeRoots are the roots Sonarr and Radarr report for the recorded layout.
func probeRoots(extra ...string) []string {
	return append([]string{localMedia + "/movies", localMedia + "/tv", localMedia + "/x/Movies", localMedia + "/y/Movies"}, extra...)
}

// wantLikely: the server is told of a video in a matched folder though another of its
// folders is unknown, and the alert about that one stands. A server that has nothing at the
// place answers with the unknown folder, named by its number.
func wantLikely(t *testing.T, k realKind, r *rig, video, numbers string) {
	t.Helper()
	err := r.set.Refresh(t.Context(), serverID, video)
	if k.refreshErr == nil && err != nil {
		t.Errorf("Refresh = %v, want the server told", err)
	}
	if k.refreshErr != nil {
		wantCause(t, err, mediaserver.CauseUncertain,
			"media server living-room: refresh failed: living-room has library folders subflux cannot match to its own ("+numbers+" its video library folders); set path_mappings for this server")
	}
	if text, raised := alert(r.st, serverID); !raised || text != status.StateUnusable {
		t.Errorf("alert %q raised %v, want the unknown folder's", text, raised)
	}
}

// TestDeriveProbeLayout: over each real adapter, the recorded layout's
// videos map to the paths the server recorded for them, byte for byte; a
// library holding nothing subflux writes leaves the server certain, an
// unmatched video library makes it uncertain and holds back no video of a
// matched one, and the two pairing rounds hold as the resolver's own tests
// say, with no request after the folder read for a video the mapping refuses.
func TestDeriveProbeLayout(t *testing.T) {
	for _, k := range realKinds() {
		t.Run(k.name, func(t *testing.T) {
			files := probeFiles(t, k.name)
			// layout is a recorded library list the server stays certain
			// over, with the roots it needs beyond the recorded layout's and
			// every owning library of each recorded folder that has more
			// than the recorded one.
			type layout struct {
				name, folders string
				extra         []string
				owners        map[string][]string
			}
			certain := []layout{{name: "recorded layout", folders: k.folders}}
			switch k.name {
			case "plex":
				certain = append(certain, layout{
					name: "music and photo sections too", folders: "plex/testdata/sections/sections-kinds.json",
					owners: map[string][]string{"movies": {"1/movie", "5/movie"}},
				})
			case "jellyfin":
				certain = append(certain, layout{
					name: "music and book libraries too", folders: "jellyfin/testdata/answers/virtual-folders-kinds.json",
					extra: []string{localMedia + "/mixed"},
				})
			}
			for _, c := range certain {
				t.Run(c.name, func(t *testing.T) {
					f := newFakeServer(t, k)
					f.serveRoute(foldersRoute(k), load(t, c.folders))
					r := newRig(t, f, probeRoots(c.extra...), newProbeDir(t))
					for _, file := range files {
						rel := strings.TrimPrefix(file, k.prefix+"/")
						folder := libFolder(rel)
						owners := c.owners[folder]
						if owners == nil {
							owners = []string{k.lib[folder] + "/" + sectionType(folder)}
						}
						err := r.set.Refresh(t.Context(), serverID, localMedia+"/"+rel)
						if !errors.Is(err, k.refreshErr) {
							t.Errorf("%s: Refresh answered %v, want %v", rel, err, k.refreshErr)
						}
						f.wantAsked(t, append([]string{"folders"}, k.refreshed(file, owners...)...)...)
					}
				})
			}
			if k.name == "jellyfin" {
				t.Run("a home videos library none of subflux's folders matches", func(t *testing.T) {
					f := newFakeServer(t, k)
					f.serveRoute(foldersRoute(k), load(t, "jellyfin/testdata/answers/virtual-folders-photos.json"))
					r := newRig(t, f, probeRoots(localMedia+"/mixed"), mediaserver.OSDir)
					const film = "/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
					wantLikely(t, k, r, localMedia+film, "number 1 among")
					f.wantAsked(t, append([]string{"folders"}, k.refreshed(k.prefix+film, k.lib["movies"]+"/movie")...)...)
				})
			}
			t.Run("one root holding every folder", func(t *testing.T) {
				root := tree(t, "movies", "tv", "x/Movies", "y/Movies")
				f := newFakeServer(t, k)
				f.serveRoute(foldersRoute(k), load(t, k.folders))
				r := newRig(t, f, []string{root}, mediaserver.OSDir)
				rel := strings.TrimPrefix(files[0], k.prefix+"/")
				wantLikely(t, k, r, root+"/"+rel, "numbers 2 and 3 among")
				f.wantAsked(t, append([]string{"folders"}, k.refreshed(files[0], k.lib[libFolder(rel)]+"/"+sectionType(libFolder(rel)))...)...)
			})
			t.Run("two rounds", func(t *testing.T) {
				b := tree(t, "Movies", "TV")
				f := newFakeServer(t, k)
				f.serveRoute(foldersRoute(k), k.moved(t, k.folders, map[string][]string{k.lib["movies"]: {"/data/Movies"}, k.lib["tv"]: {"/data/TV"}}))
				r := newRig(t, f, []string{"/a/Movies", b}, mediaserver.OSDir)
				for _, c := range []struct{ local, target, lib string }{
					{"/a/Movies/Film/Film.mkv", "/data/Movies/Film/Film.mkv", k.lib["movies"] + "/movie"},
					{b + "/TV/Show/Season 01/Show - S01E01.mkv", "/data/TV/Show/Season 01/Show - S01E01.mkv", k.lib["tv"] + "/show"},
				} {
					if err := r.set.Refresh(t.Context(), serverID, c.local); !errors.Is(err, k.refreshErr) {
						t.Errorf("%s: Refresh answered %v, want %v", c.local, err, k.refreshErr)
					}
					f.wantAsked(t, append([]string{"folders"}, k.refreshed(c.target, c.lib)...)...)
				}
				if err := r.set.Refresh(t.Context(), serverID, b+"/Movies/Film/Film.mkv"); !errors.Is(err, mediaserver.ErrNotHeld) {
					t.Errorf("a video under the unpaired %s/Movies: Refresh answered %v, want ErrNotHeld", b, err)
				}
				f.wantAsked(t, "folders")
			})
			t.Run("round two never takes a contested folder", func(t *testing.T) {
				c := tree(t, "Movies")
				f := newFakeServer(t, k)
				f.serveRoute(foldersRoute(k), k.moved(t, k.folders, map[string][]string{k.lib["movies"]: {"/data/Movies"}}))
				r := newRig(t, f, []string{"/a/Movies", "/b/Movies", c}, mediaserver.OSDir)
				err := r.set.Refresh(t.Context(), serverID, c+"/Movies/Film/Film.mkv")
				wantCause(t, err, mediaserver.CauseAmbiguous,
					"media server living-room: refresh failed: subflux's folders /a/Movies, /b/Movies and "+c+"/Movies all match living-room's library folder number 1 among its video library folders; set path_mappings for this server")
				f.wantAsked(t, "folders")
			})
		})
	}
}

// TestDeriveAmbiguous: subflux's a/Movies and b/Movies against the server's
// x/Movies and y/Movies match equally, so neither Refresh nor Labels sends
// a request after the folder read; path_mappings sends them.
func TestDeriveAmbiguous(t *testing.T) {
	for _, k := range realKinds() {
		t.Run(k.name, func(t *testing.T) {
			f := newFakeServer(t, k)
			f.serveRoute(foldersRoute(k), load(t, k.folders))
			r := newRig(t, f, []string{localMedia + "/movies", localMedia + "/tv", "/local/a/Movies", "/local/b/Movies"}, mediaserver.OSDir)
			const local = "/local/a/Movies/Shared Film (2019)/Shared Film (2019).mkv"
			const reason = "two of living-room's library folders, numbers 2 and 3 among its video library folders, match subflux's folder /local/a/Movies; set path_mappings for this server"
			wantCause(t, r.set.Refresh(t.Context(), serverID, local), mediaserver.CauseAmbiguous, "media server living-room: refresh failed: "+reason)
			f.wantAsked(t, "folders")
			if got := r.labels(t, local); got.Err != "media server living-room: labels failed: "+reason {
				t.Errorf("Labels answered %+v, want the ambiguity", got)
			}
			f.wantAsked(t, "folders")

			// The positive control: with path_mappings naming x/Movies, the
			// same video is asked for through the same fake.
			m := newRig(t, f, nil, mediaserver.OSDir, mediasource.PathMapping{From: k.prefix + "/x/Movies", To: "/local/a/Movies"})
			const film = "/x/Movies/Shared Film (2019)/Shared Film (2019).mkv"
			if err := m.set.Refresh(t.Context(), serverID, local); !errors.Is(err, k.refreshErr) {
				t.Errorf("Refresh with path_mappings answered %v, want %v", err, k.refreshErr)
			}
			f.wantAsked(t, append([]string{"folders"}, k.refreshed(k.prefix+film, k.lib["x/Movies"]+"/movie")...)...)
			m.labels(t, local)
			search := map[string]string{
				"plex":     "search 3 type=1 " + k.prefix + film,
				"jellyfin": "search " + jfLib(3) + " Movie Shared Film",
			}[k.name]
			f.wantAsked(t, "folders", search)
		})
	}
}

// TestDeriveUncertainWrongTarget: subflux's /incoming/Movies against the
// server's /srv/Archive and /srv/Movies, where /srv/Movies holds a
// Film/Film.mkv of its own. Names alone pair /incoming/Movies with
// /srv/Movies, so the server reads that item again, which harms nothing, and
// stays uncertain: its labels count for no video before path_mappings name
// the folder.
func TestDeriveUncertainWrongTarget(t *testing.T) {
	const local, other = "/incoming/Movies/Film/Film.mkv", "/srv/Movies/Film/Film.mkv"
	for _, k := range realKinds() {
		t.Run(k.name, func(t *testing.T) {
			f := newFakeServer(t, k)
			f.serveRoute(foldersRoute(k), k.moved(t, k.folders, map[string][]string{k.lib["movies"]: {"/srv/Archive"}, k.lib["x/Movies"]: {"/srv/Movies"}}))
			if k.name == "plex" {
				f.serveRoute("GET /library/sections/3/all", plexFile(t, load(t, "plex/testdata/search/movie-hit.json"), other))
				f.serveRoute("PUT /library/metadata/3/refresh", load(t, "plex/testdata/refresh/refresh-held.json"))
			}
			r := newRig(t, f, []string{"/incoming/Movies"}, mediaserver.OSDir)
			const reason = "living-room has library folders subflux cannot match to its own (number 1 among its video library folders); set path_mappings for this server"
			want := map[string][]string{
				"plex":     {"folders", "search 3 type=1 " + other, "refresh 3"},
				"jellyfin": {"folders", "search " + jfLib(3) + " Movie Film", "updated " + other + " Modified"},
			}[k.name]
			if err := r.set.Refresh(t.Context(), serverID, local); err != nil {
				t.Errorf("Refresh = %v, want the likely item read again", err)
			}
			f.wantAsked(t, want...)
			if text, raised := alert(r.st, serverID); !raised || text != status.StateUnusable {
				t.Errorf("alert %q raised %v, want the unknown folder's", text, raised)
			}
			if got := r.labels(t, local); got.Err != "media server living-room: labels failed: "+reason {
				t.Errorf("Labels answered %+v, want the uncertain mapping", got)
			}
			f.wantAsked(t, "folders")

			// The positive control: with path_mappings, /srv/Movies's item is
			// asked for through the same fake.
			m := newRig(t, f, []string{"/incoming/Movies"}, mediaserver.OSDir, mediasource.PathMapping{From: "/srv/Movies", To: "/incoming/Movies"})
			if err := m.set.Refresh(t.Context(), serverID, local); err != nil {
				t.Errorf("Refresh with path_mappings answered %v, want nil", err)
			}
			f.wantAsked(t, want...)
		})
	}
}

// TestOwnersIdenticalAndNested: two libraries over one folder, and a
// library nested in another's folder, both own the target, deepest first,
// whether the mapping is derived or configured. Plex searches each owning
// section and refreshes each key once; Jellyfin reports the path once and
// searches each owning library for its labels.
func TestOwnersIdenticalAndNested(t *testing.T) {
	const kids = "/movies/Kids/Film (2020)/Film (2020).mkv"
	t.Run("plex", func(t *testing.T) {
		const shared = "/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
		const server = "/data/plexmedia"
		for _, mode := range []struct {
			name  string
			roots []string
			maps  []mediasource.PathMapping
		}{
			{name: "derived", roots: probeRoots()},
			{name: "configured", roots: probeRoots(), maps: []mediasource.PathMapping{{From: server, To: localMedia}}},
		} {
			t.Run(mode.name, func(t *testing.T) {
				k := realKinds()[0]
				f := newFakeServer(t, k)
				f.serveRoute(foldersRoute(k), load(t, "plex/testdata/sections/sections-owners.json"))
				r := newRig(t, f, mode.roots, newProbeDir(t), mode.maps...)

				// Sections 1 and 5 over one folder each list their own item.
				a, b := load(t, "plex/testdata/search/shared-folder-a.json"), load(t, "plex/testdata/search/shared-folder-b.json")
				f.serve(a)
				f.serve(b)
				f.serveRoute("PUT /library/metadata/3/refresh", load(t, "plex/testdata/refresh/refresh-held.json"))
				f.serveRoute("PUT /library/metadata/18/refresh", load(t, "plex/testdata/refresh/refresh-held.json"))
				if err := r.set.Refresh(t.Context(), serverID, localMedia+shared); err != nil {
					t.Errorf("Refresh answered %v, want nil", err)
				}
				f.wantAsked(t, "folders", "search 1 type=1 "+server+shared, "search 5 type=1 "+server+shared, "refresh 3", "refresh 18")

				// A key both sections list gets one refresh.
				f.serve(a)
				f.serve(a.as(b.line()))
				if err := r.set.Refresh(t.Context(), serverID, localMedia+shared); err != nil {
					t.Errorf("Refresh answered %v, want nil", err)
				}
				f.wantAsked(t, "folders", "search 1 type=1 "+server+shared, "search 5 type=1 "+server+shared, "refresh 3")

				// The nested Kids section is searched first.
				if err := r.set.Refresh(t.Context(), serverID, localMedia+kids); !errors.Is(err, mediaserver.ErrNotHeld) {
					t.Errorf("Refresh answered %v, want ErrNotHeld", err)
				}
				f.wantAsked(t, "folders", "search 6 type=1 "+server+kids, "search 1 type=1 "+server+kids, "search 5 type=1 "+server+kids)
			})
		}
	})
	t.Run("jellyfin", func(t *testing.T) {
		const shared = "/shared/Film (2020)/Film (2020).mkv"
		for _, mode := range []struct {
			name          string
			movies, other string
			roots         []string
			maps          []mediasource.PathMapping
		}{
			{name: "derived", movies: localMedia, other: localMedia, roots: probeRoots(localMedia+"/mixed", localMedia+"/photos", localMedia+"/shared")},
			{
				name: "configured", movies: localMedia, other: "/mnt/other", roots: probeRoots(),
				maps: []mediasource.PathMapping{{From: "/srv/jfmedia", To: localMedia}, {From: "/media", To: "/mnt/other"}},
			},
		} {
			t.Run(mode.name, func(t *testing.T) {
				k := realKinds()[1]
				f := newFakeServer(t, k)
				f.serveRoute(foldersRoute(k), load(t, "jellyfin/testdata/answers/virtual-folders-owners.json"))
				r := newRig(t, f, mode.roots, newProbeDir(t), mode.maps...)
				for _, c := range []struct {
					local, target string
					libs          []string // the owners, deepest first
				}{
					{local: mode.other + shared, target: "/media" + shared, libs: []string{jfLib(0xa), jfLib(0xb)}},
					{local: mode.movies + kids, target: "/srv/jfmedia" + kids, libs: []string{jfLib(9), jfLib(1)}},
				} {
					if err := r.set.Refresh(t.Context(), serverID, c.local); err != nil {
						t.Errorf("%s: Refresh answered %v, want nil", c.local, err)
					}
					f.wantAsked(t, "folders", "search "+c.libs[0]+" Movie Film", "search "+c.libs[1]+" Movie Film", "updated "+c.target+" Modified")
					if got := r.labels(t, c.local); got.Err != "media server living-room: labels failed: found no item named Film at this path" {
						t.Errorf("%s: Labels answered %+v, want the name miss", c.local, got)
					}
					f.wantAsked(t, "folders", "search "+c.libs[0]+" Movie Film", "search "+c.libs[1]+" Movie Film")
				}
			})
		}
	})
}

// TestEnvironmentProxyIgnored: with HTTP_PROXY set and a media host
// outside NO_PROXY, each real adapter dials the host itself and its proxy
// sees no request, while a client on http.DefaultTransport's policy does
// reach it. net/http reads the proxy environment once per process, so the
// check runs in a fresh test process.
func TestEnvironmentProxyIgnored(t *testing.T) {
	if os.Getenv(proxyProbe) != "" {
		probeEnvironmentProxy(t)
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestEnvironmentProxyIgnored$", "-test.v")
	cmd.Env = append(os.Environ(), proxyProbe+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("--- PASS: TestEnvironmentProxyIgnored")) {
		t.Errorf("the proxy probe = %v:\n%s", err, out)
	}
}

const proxyProbe = "SUBFLUX_TEST_PROXY_PROBE"

func probeEnvironmentProxy(t *testing.T) {
	var asked atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(proxy.Close)
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	const media = "http://media.invalid:8096"
	stock := http.DefaultTransport.(*http.Transport).Clone()
	if resp, err := (&http.Client{Transport: stock}).Get(media + "/"); err == nil {
		_ = resp.Body.Close()
	}
	if asked.Load() == 0 {
		t.Fatal("the stock transport's request missed the proxy, so the probe proves nothing")
	}
	for _, k := range []mediaserver.AdapterKind{plex.Kind, jellyfin.Kind} {
		asked.Store(0)
		a, err := k.New(mediaserver.Config{ID: serverID, Type: k.Type, URL: media, APIKey: masked.NewSecret(sentinel)}, mediasource.Deps{Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		_, err = a.Folders(ctx)
		cancel()
		if err == nil {
			t.Errorf("%s: Folders of an unresolvable host passed", k.Type)
		}
		if n := asked.Load(); n != 0 {
			t.Errorf("%s: the environment's proxy got %d requests, want none", k.Type, n)
		}
	}
}

// TestEchoedCredentialInFolder: a server echoing its credential in a valid
// library folder no pair accounts for gets the uncertain error, whose text,
// log line and alert name the folder by its number alone, and a passing
// connection test's report redacts it from a paired folder.
func TestEchoedCredentialInFolder(t *testing.T) {
	const local = localMedia + "/elsewhere/Probe Movie (2020)/Probe Movie (2020).mkv" // in no matched folder
	echoed := "/srv/" + sentinel + "/movies"
	for _, k := range realKinds() {
		t.Run(k.name, func(t *testing.T) {
			f := newFakeServer(t, k)
			f.serveRoute(foldersRoute(k), k.moved(t, k.folders, map[string][]string{
				k.lib["movies"]: {k.prefix + "/movies"}, k.lib["x/Movies"]: {"/srv/" + sentinel + "/Archive"},
			}))
			r := newRig(t, f, []string{localMedia + "/movies"}, mediaserver.OSDir)
			// The server lists movies first and x/Movies second.
			const reason = "living-room has library folders subflux cannot match to its own (number 2 among its video library folders); set path_mappings for this server"
			wantCause(t, r.set.Refresh(t.Context(), serverID, local), mediaserver.CauseUncertain, "media server living-room: refresh failed: "+reason)
			if got := r.labels(t, local); got.Err != "media server living-room: labels failed: "+reason {
				t.Errorf("Labels answered %+v, want the uncertain mapping", got)
			}
			if err := r.set.Ping(t.Context(), serverID); err == nil {
				t.Error("Ping passed an uncertain mapping")
			}
			if text, ok := alert(r.st, serverID); !ok || text != status.StateUnusable {
				t.Errorf("alert %q raised %v, want the uncertain mapping by number", text, ok)
			}
			_, err := mediaserver.PingServer(t.Context(), r.kinds, r.deps, r.cfg, r.roots.read, mediaserver.OSDir)
			wantCause(t, err, mediaserver.CauseUncertain, "media server living-room: connection test failed: "+reason)

			f.serveRoute(foldersRoute(k), k.moved(t, k.folders, map[string][]string{k.lib["movies"]: {echoed}}))
			rep, err := mediaserver.PingServer(t.Context(), r.kinds, r.deps, r.cfg, r.roots.read, mediaserver.OSDir)
			want := "Connected. subflux's " + localMedia + "/movies is living-room's /srv/[redacted]/movies."
			if err != nil || rep.Text() != want {
				t.Errorf("PingServer = %q, %v; want %q", rep.Text(), err, want)
			}
			if lines := r.logs.lines(); slices.ContainsFunc(lines, named) {
				t.Errorf("logs %q carry the credential or a server type", lines)
			}
		})
	}
}

// TestNestedFolderNamesNoServerText: a folder nested in a paired one whose
// place under subflux's folder can't be a directory (a file on the way, a
// name too long) is unpaired, and no error, alert or report carries the
// server's nested text, an echoed credential included.
func TestNestedFolderNamesNoServerText(t *testing.T) {
	for _, k := range realKinds() {
		for name, nested := range map[string]string{
			"a file on the way": "/movies/notes.txt/" + sentinel,
			"a name too long":   "/movies/" + sentinel + strings.Repeat("a", 300),
		} {
			t.Run(k.name+" "+name, func(t *testing.T) {
				root := t.TempDir()
				if err := os.MkdirAll(root+"/movies", 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(root+"/movies/notes.txt", nil, 0o644); err != nil {
					t.Fatal(err)
				}
				f := newFakeServer(t, k)
				f.serveRoute(foldersRoute(k), k.moved(t, k.folders, map[string][]string{k.lib["movies"]: {k.prefix + "/movies", k.prefix + nested}}))
				r := newRig(t, f, []string{root + "/movies"}, mediaserver.OSDir)
				video := root + "/elsewhere/Probe Movie (2020)/Probe Movie (2020).mkv" // in no matched folder
				const reason = "living-room has library folders subflux cannot match to its own (number 2 among its video library folders); set path_mappings for this server"
				wantCause(t, r.set.Refresh(t.Context(), serverID, video), mediaserver.CauseUncertain, "media server living-room: refresh failed: "+reason)
				if err := r.set.Ping(t.Context(), serverID); err == nil || strings.Contains(err.Error(), sentinel) {
					t.Errorf("Ping = %v, want the uncertain mapping without the server's text", err)
				}
				if got := r.labels(t, video); strings.Contains(got.Err, sentinel) || strings.Contains(got.Err, "notes.txt") {
					t.Errorf("Labels answered %+v, carrying the server's text", got)
				}
				rep, err := mediaserver.PingServer(t.Context(), r.kinds, r.deps, r.cfg, r.roots.read, mediaserver.OSDir)
				wantCause(t, err, mediaserver.CauseUncertain, "media server living-room: connection test failed: "+reason)
				if text := rep.Text(); strings.Contains(text, sentinel) || strings.Contains(text, "notes.txt") {
					t.Errorf("report %q carries the server's text", text)
				}
				if text, _ := alert(r.st, serverID); strings.Contains(text, sentinel) {
					t.Errorf("alert %q carries the credential", text)
				}
			})
		}
	}
}

// TestFoldersRefuseNonPOSIX: a library folder that is no clean absolute
// POSIX path, such as a Windows server's D:\Media, is dropped with a WARN
// that names no folder, and a server reporting only such folders fails
// Ping and PingServer.
func TestFoldersRefuseNonPOSIX(t *testing.T) {
	for _, k := range realKinds() {
		t.Run(k.name, func(t *testing.T) {
			f := newFakeServer(t, k)
			f.serveRoute(foldersRoute(k), k.moved(t, k.folders, map[string][]string{
				k.lib["movies"]: {`D:\Media`, k.prefix + "/movies"}, k.lib["tv"]: nil, k.lib["x/Movies"]: nil, k.lib["y/Movies"]: nil,
			}))
			r := newRig(t, f, probeRoots(), mediaserver.OSDir)
			const held = "/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
			if err := r.set.Refresh(t.Context(), serverID, localMedia+held); !errors.Is(err, k.refreshErr) {
				t.Errorf("Refresh answered %v, want %v", err, k.refreshErr)
			}
			f.wantAsked(t, append([]string{"folders"}, k.refreshed(k.prefix+held, k.lib["movies"]+"/movie")...)...)
			warn := `level=WARN msg=media_server.folders.refused detail="the media server reports library folders subflux cannot use, which it skips" media_server_id=living-room folders=1`
			if lines := r.logs.lines(); !slices.Contains(lines, warn) || slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, `D:`) }) {
				t.Errorf("logs %q, want %q and no folder named", lines, warn)
			}

			f.serveRoute(foldersRoute(k), k.moved(t, k.folders, map[string][]string{
				k.lib["movies"]: {`D:\Media`}, k.lib["tv"]: {`D:\TV`}, k.lib["x/Movies"]: {`E:\x\Movies`}, k.lib["y/Movies"]: {"Movies"},
			}))
			const noFolder = "media server living-room: folder read failed: the server reports no library folder subflux can use"
			wantCause(t, r.set.Ping(t.Context(), serverID), mediaserver.CauseNoFolder, noFolder)
			f.wantAsked(t, "folders")
			_, err := mediaserver.PingServer(t.Context(), r.kinds, r.deps, r.cfg, r.roots.read, mediaserver.OSDir)
			wantCause(t, err, mediaserver.CauseNoFolder, noFolder)
			f.wantAsked(t, "folders")
			if text, ok := alert(r.st, serverID); !ok || text != status.StateUnreachable {
				t.Errorf("alert %q raised %v, want the no-folder alert", text, ok)
			}
		})
	}
}

// TestFoldersReadPerCall: a library the server adds between two Refresh
// calls is used by the second, since every call reads the folders.
func TestFoldersReadPerCall(t *testing.T) {
	for _, k := range realKinds() {
		t.Run(k.name, func(t *testing.T) {
			f := newFakeServer(t, k)
			f.serveRoute(foldersRoute(k), k.moved(t, k.folders, map[string][]string{k.lib["movies"]: nil, k.lib["x/Movies"]: nil, k.lib["y/Movies"]: nil}))
			r := newRig(t, f, probeRoots(), mediaserver.OSDir)
			const episode = "/tv/Probe Show/Season 01/Probe Show - S01E01.mkv"
			if err := r.set.Refresh(t.Context(), serverID, localMedia+episode); !errors.Is(err, mediaserver.ErrNotHeld) {
				t.Errorf("before the show library: Refresh answered %v, want ErrNotHeld", err)
			}
			f.wantAsked(t, "folders")
			f.serveRoute(foldersRoute(k), load(t, k.folders))
			if err := r.set.Refresh(t.Context(), serverID, localMedia+episode); !errors.Is(err, k.refreshErr) {
				t.Errorf("after the show library: Refresh answered %v, want %v", err, k.refreshErr)
			}
			f.wantAsked(t, append([]string{"folders"}, k.refreshed(k.prefix+episode, k.lib["tv"]+"/show")...)...)
		})
	}
}

// TestErrorTextNeutral: a server answering 503, then 401, with the reason
// phrase and body SECRET-SENTINEL, which is also the credential, on
// Refresh, Ping, PingServer and Labels: no returned text, log line or alert
// carries it or names a server type, each reads its cause's own text, and
// the error is still transient or not and still holds the library's type.
func TestErrorTextNeutral(t *testing.T) {
	const local = localMedia + "/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
	for _, k := range realKinds() {
		for code, state := range map[int]string{http.StatusServiceUnavailable: status.StateUnreachable, http.StatusUnauthorized: status.StateKeyRefused} {
			t.Run(fmt.Sprintf("%s %d", k.name, code), func(t *testing.T) {
				f := newFakeServer(t, k)
				f.serveRoute(foldersRoute(k), load(t, k.folders))
				r := newRig(t, f, probeRoots(), mediaserver.OSDir)
				answered := fmt.Sprintf("the server answered %d %s", code, http.StatusText(code))
				libType := "*" + map[string]string{"plex": "plexapi", "jellyfin": "jellyapi"}[k.name] + ".StatusError"
				check := func(name string, err error, want string) {
					t.Helper()
					se := wantCause(t, err, mediaserver.CauseStatus, want)
					if se != nil && (se.Code != code || !se.Answered) {
						t.Errorf("%s: code %d answered %v, want %d answered", name, se.Code, se.Answered, code)
					}
					if got := httpclient.IsTransient(err); got != (code == http.StatusServiceUnavailable) {
						t.Errorf("%s: IsTransient %v for %d", name, got, code)
					}
					if !holds(err, libType) {
						t.Errorf("%s: %v holds no %s", name, err, libType)
					}
				}

				f.fail = func(string) int { return code }
				readFailed := "media server living-room: folder read failed: " + answered
				check("Ping", r.set.Ping(t.Context(), serverID), readFailed)
				_, err := mediaserver.PingServer(t.Context(), r.kinds, r.deps, r.cfg, r.roots.read, mediaserver.OSDir)
				check("PingServer", err, readFailed)
				check("Refresh", r.set.Refresh(t.Context(), serverID, local), readFailed)
				if got := r.labels(t, local); got.Err != readFailed {
					t.Errorf("Labels answered %+v, want %q", got, readFailed)
				}
				r.wantAlert(t, state)

				// The folder read answers; the requests after it fail.
				f.fail = func(asked string) int {
					if asked == "folders" {
						return 0
					}
					return code
				}
				check("Refresh after the folder read", r.set.Refresh(t.Context(), serverID, local), "media server living-room: refresh failed: "+answered)
				if got, want := r.labels(t, local), "media server living-room: labels failed: "+answered; got.Err != want {
					t.Errorf("Labels answered %+v, want %q", got, want)
				}
				if code == http.StatusUnauthorized {
					r.wantAlert(t, status.StateRefreshFailed)
				} else {
					r.wantAlert(t, "")
				}
				for _, l := range r.logs.lines() {
					if strings.Contains(l, sentinel) || strings.Contains(l, "mediaserver:") && named(l) {
						t.Errorf("log line %q carries the sentinel or names a server type", l)
					}
				}
			})
		}
	}
}

// fakeServer is one server of a real adapter's kind, answering each request
// with the recorded answer given for its request line or, failing that,
// for its route, and logging each request as the kind's describe puts it.
// A request with no answer fails the test.
type fakeServer struct {
	t        testing.TB
	srv      *httptest.Server
	describe func(r *http.Request, body []byte) string
	// fail, when set, answers each described request with its status,
	// written with the reason phrase and body sentinel; 0 lets it through.
	fail   func(asked string) int
	lines  map[string][]recording
	routes map[string]recording
	asked  []string
	kind   realKind
	mu     sync.Mutex
}

func newFakeServer(t testing.TB, k realKind) *fakeServer {
	f := &fakeServer{t: t, describe: k.describe, kind: k, lines: map[string][]recording{}, routes: map[string]recording{}}
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	k.defaults(t, f)
	return f
}

// serve answers a once, to its own request line, before any route answer.
func (f *fakeServer) serve(a recording) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lines[a.line()] = append(f.lines[a.line()], a)
}

// serveRoute answers a to every request for route, "METHOD /path", whatever
// its query.
func (f *fakeServer) serveRoute(route string, a recording) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[route] = a
}

// wantAsked asserts the requests since the last call, as described.
func (f *fakeServer) wantAsked(t testing.TB, want ...string) {
	t.Helper()
	f.mu.Lock()
	got := f.asked
	f.asked = nil
	f.mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("the server was asked\n  %q\nwant\n  %q", got, want)
	}
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	asked := f.describe(r, body)
	line := r.Method + " " + r.URL.RequestURI()
	f.mu.Lock()
	f.asked = append(f.asked, asked)
	fail := f.fail
	var a recording
	var ok bool
	if q := f.lines[line]; len(q) > 0 {
		a, ok, f.lines[line] = q[0], true, q[1:]
	} else {
		a, ok = f.routes[r.Method+" "+r.URL.Path]
	}
	f.mu.Unlock()
	if fail != nil {
		if code := fail(asked); code != 0 {
			f.writeFailure(w, code)
			return
		}
	}
	if !ok {
		f.t.Errorf("the server was asked %s, which it has no answer for", line)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	for k, v := range a.Headers {
		w.Header().Set(k, v)
	}
	w.WriteHeader(a.Status)
	_, _ = io.WriteString(w, a.Body)
}

// writeFailure writes code with the reason phrase and body sentinel, which
// net/http's own writer can't, with the kind's own headers.
func (f *fakeServer) writeFailure(w http.ResponseWriter, code int) {
	conn, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		f.t.Errorf("hijack: %v", err)
		return
	}
	defer conn.Close()
	header := "Server: Kestrel\r\n"
	if f.kind.name == "plex" {
		header = "X-Plex-Protocol: 1.0\r\n"
	}
	_, _ = fmt.Fprintf(buf, "HTTP/1.1 %d %s\r\n%sContent-Type: text/plain\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		code, sentinel, header, len(sentinel), sentinel)
	_ = buf.Flush()
}

// foldersRoute is the route of k's library list.
func foldersRoute(k realKind) string {
	if k.name == "plex" {
		return "GET /library/sections"
	}
	return "GET /Library/VirtualFolders"
}

func describePlex(r *http.Request, _ []byte) string {
	p := r.URL.Path
	switch key, rest, _ := strings.Cut(strings.TrimPrefix(p, "/library/sections/"), "/"); {
	case r.Method == http.MethodGet && p == "/library/sections":
		return "folders"
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/library/sections/") && rest == "all":
		return fmt.Sprintf("search %s type=%s %s", key, r.URL.Query().Get("type"), r.URL.Query().Get("file"))
	}
	if key, ok := strings.CutPrefix(p, "/library/metadata/"); ok {
		if key, ok := strings.CutSuffix(key, "/refresh"); ok && r.Method == http.MethodPut {
			return "refresh " + key
		}
		if r.Method == http.MethodGet {
			return "metadata " + key
		}
	}
	return r.Method + " " + r.URL.RequestURI()
}

func describeJellyfin(r *http.Request, body []byte) string {
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/Library/VirtualFolders":
		return "folders"
	case r.Method == http.MethodPost && r.URL.Path == "/Library/Media/Updated":
		var b struct {
			Updates []struct{ Path, UpdateType string }
		}
		if err := json.Unmarshal(body, &b); err != nil {
			return "updated with an unreadable body"
		}
		var out []string
		for _, u := range b.Updates {
			out = append(out, u.Path+" "+u.UpdateType)
		}
		return "updated " + strings.Join(out, "; ")
	case r.Method == http.MethodGet && r.URL.Path == "/Items" && q.Has("SearchTerm"):
		return fmt.Sprintf("search %s %s %s", q.Get("ParentId"), q.Get("IncludeItemTypes"), q.Get("SearchTerm"))
	case r.Method == http.MethodGet && r.URL.Path == "/Items" && q.Has("Ids"):
		return "items " + q.Get("Ids")
	}
	return r.Method + " " + r.URL.RequestURI()
}

// plexSearched is a Plex Refresh's search in each owning section, sections
// being "<key>/<type>", for a file no item holds.
func plexSearched(path string, sections ...string) []string {
	out := make([]string, len(sections))
	for i, s := range sections {
		key, typ, _ := strings.Cut(s, "/")
		out[i] = fmt.Sprintf("search %s type=%s %s", key, map[string]string{"movie": "1", "show": "4"}[typ], path)
	}
	return out
}

// jellyfinUpdated is a Jellyfin Refresh of path whose name search in each
// owning library, libs being "<id>/<movie or show>", finds no item: the
// searches, then the one report of the path.
func jellyfinUpdated(file string, libs ...string) []string {
	var out []string
	for _, l := range libs {
		id, typ, _ := strings.Cut(l, "/")
		out = append(out, jellyfinSearch(id, typ, file))
	}
	return append(out, "updated "+file+" Modified")
}

// jellyfinSearch is the name search for file in the library id of typ
// "movie" or "show" in the recorded layouts: a movie by its folder, the
// year dropped; a show by the folder above its season.
func jellyfinSearch(id, typ, file string) string {
	if typ == "show" {
		return "search " + id + " Series " + path.Base(path.Dir(path.Dir(file)))
	}
	name, _, _ := strings.Cut(path.Base(path.Dir(file)), " (")
	return "search " + id + " Movie " + name
}

// recording is one recorded answer in plexapi's or jellyapi's shape: the
// request line and what was asked, then the answer.
type recording struct {
	Headers map[string]string `json:"headers"`
	Request string            `json:"request"`
	Body    string            `json:"body"`
	Status  int               `json:"status"`
}

// load reads the recording at name, relative to this package.
func load(t testing.TB, name string) recording {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var a recording
	if err := json.Unmarshal(b, &a); err != nil {
		t.Fatal(err)
	}
	return a
}

// line is the request line a was recorded for.
func (a recording) line() string {
	method, rest, _ := strings.Cut(a.Request, " ")
	uri, _, _ := strings.Cut(rest, " ")
	return method + " " + strings.TrimRight(uri, ":;,")
}

// as is a served for another request line.
func (a recording) as(line string) recording {
	a.Request = line + ": " + a.Request
	return a
}

// edited is a with its JSON body changed by edit.
func edited[T any](t testing.TB, a recording, edit func(*T)) recording {
	t.Helper()
	var body T
	if err := json.Unmarshal([]byte(a.Body), &body); err != nil {
		t.Fatal(err)
	}
	edit(&body)
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	a.Body = string(b)
	return a
}

// plexSections is a recorded section list cut to the sections keyed in
// libs, each with libs' folders as its locations, nil keeping its own.
func plexSections(t testing.TB, name string, libs map[string][]string) recording {
	t.Helper()
	return edited(t, load(t, name), func(b *map[string]map[string]any) {
		mc := (*b)["MediaContainer"]
		var kept []any
		for _, d := range mc["Directory"].([]any) {
			dir := d.(map[string]any)
			paths, ok := libs[dir["key"].(string)]
			if !ok {
				continue
			}
			if paths != nil {
				var locs []any
				for i, p := range paths {
					locs = append(locs, map[string]any{"id": i + 1, "path": p})
				}
				dir["Location"] = locs
			}
			kept = append(kept, dir)
		}
		mc["Directory"], mc["size"] = kept, len(kept)
	})
}

// jellyfinLibraries is a recorded library list cut to the libraries whose
// ids libs holds, each with libs' folders as its locations, nil keeping its
// own.
func jellyfinLibraries(t testing.TB, name string, libs map[string][]string) recording {
	t.Helper()
	return edited(t, load(t, name), func(b *[]map[string]any) {
		*b = slices.DeleteFunc(*b, func(l map[string]any) bool {
			paths, ok := libs[l["ItemId"].(string)]
			if ok && paths != nil {
				l["Locations"] = paths
			}
			return !ok
		})
	})
}

// plexFile is a recorded search or metadata answer with every part's file
// set to file.
func plexFile(t testing.TB, a recording, file string) recording {
	t.Helper()
	return edited(t, a, func(b *map[string]map[string]any) {
		for _, m := range (*b)["MediaContainer"]["Metadata"].([]any) {
			for _, md := range m.(map[string]any)["Media"].([]any) {
				for _, p := range md.(map[string]any)["Part"].([]any) {
					p.(map[string]any)["file"] = file
				}
			}
		}
	})
}

// probeFiles are the server paths the recorded layout's videos have on
// kind's server.
func probeFiles(t testing.TB, kind string) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/probe/" + kind + "-paths.json")
	if err != nil {
		t.Fatal(err)
	}
	var p struct{ Files []string }
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Files) != 9 {
		t.Fatalf("%d recorded files, want 9", len(p.Files))
	}
	return p.Files
}

// libFolder is the recorded library folder a path below the media root is
// in: movies, tv, x/Movies or y/Movies.
func libFolder(rel string) string {
	first, rest, _ := strings.Cut(rel, "/")
	if first == "x" || first == "y" {
		next, _, _ := strings.Cut(rest, "/")
		return first + "/" + next
	}
	return first
}

// sectionType is the recorded library folder's content: show for tv.
func sectionType(folder string) string {
	if folder == "tv" {
		return "show"
	}
	return "movie"
}

// rig is an active Set of one entry, serverID, over a real adapter reaching
// a fake server, with its alerts and its log lines.
type rig struct {
	set   *mediaserver.Set
	st    *status.Store
	logs  *logLines
	roots *roots
	deps  mediasource.Deps
	kinds []mediaserver.AdapterKind
	cfg   mediaserver.Config
}

func newRig(t testing.TB, f *fakeServer, list []string, dir mediaserver.Dir, maps ...mediasource.PathMapping) *rig {
	t.Helper()
	lines := &logLines{}
	r := &rig{
		st: newStore(t), logs: lines, roots: rootsOf(list...),
		deps:  mediasource.Deps{Logger: slog.New(slog.NewTextHandler(lines, &slog.HandlerOptions{Level: slog.LevelDebug, ReplaceAttr: noTime}))},
		kinds: []mediaserver.AdapterKind{plex.Kind, jellyfin.Kind},
		cfg:   realConfig(t, f, maps...),
	}
	s, err := mediaserver.NewSet(r.kinds, []mediaserver.Config{r.cfg}, r.deps, r.st, r.roots.read, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Activate()
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	r.set = s
	return r
}

// realConfig is f's entry, its credential sentinel.
func realConfig(t testing.TB, f *fakeServer, maps ...mediasource.PathMapping) mediaserver.Config {
	t.Helper()
	return mediaserver.Config{ID: serverID, Type: f.kind.kind.Type, URL: f.srv.URL, APIKey: masked.NewSecret(sentinel), PathMappings: maps}
}

// labels is the entry's ServerLabels for local.
func (r *rig) labels(t testing.TB, local string) mediaserver.ServerLabels {
	t.Helper()
	got, err := r.set.Labels(t.Context(), local)
	if err != nil || len(got) != 1 {
		t.Fatalf("Labels answered %+v, %v; want one entry", got, err)
	}
	return got[0]
}

// wantAlert asserts the entry's media_server state, "" for none raised.
func (r *rig) wantAlert(t testing.TB, want string) {
	t.Helper()
	text, ok := alert(r.st, serverID)
	if text != want || ok != (want != "") {
		t.Errorf("alert %q raised %v, want %q", text, ok, want)
	}
}

// wantCause asserts err is a *ServerError of cause whose text is want, in
// its error and its log line, and that no text names a server type or
// carries the sentinel. It answers the error, nil when it is none.
func wantCause(t testing.TB, err error, cause mediaserver.Cause, want string) *mediaserver.ServerError {
	t.Helper()
	se, ok := errors.AsType[*mediaserver.ServerError](err)
	if !ok {
		t.Errorf("error %v (%T), want a *mediaserver.ServerError", err, err)
		return nil
	}
	if se.Cause != cause {
		t.Errorf("cause %d, want %d", se.Cause, cause)
	}
	if got := err.Error(); got != want || named(got) {
		t.Errorf("error text\n  %q\nwant\n  %q", got, want)
	}
	if got := errtext.Line(err); !strings.HasPrefix(want, strings.TrimSuffix(got, "…")) || named(got) {
		t.Errorf("log text %q, want %q", got, want)
	}
	return se
}

// serverType matches a server type's name as a word, so a folder such as
// /data/plexmedia does not.
var serverType = regexp.MustCompile(`(?i)\b(plex|jellyfin|emby)\b`)

// named reports whether s carries the sentinel or names a server type.
func named(s string) bool {
	return strings.Contains(s, sentinel) || serverType.MatchString(s)
}

// holds reports whether err's chain holds an error of the type named typ.
func holds(err error, typ string) bool {
	if err == nil {
		return false
	}
	if fmt.Sprintf("%T", err) == typ {
		return true
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return holds(u.Unwrap(), typ)
	case interface{ Unwrap() []error }:
		return slices.ContainsFunc(u.Unwrap(), func(e error) bool { return holds(e, typ) })
	}
	return false
}

// logLines collects a text handler's lines.
type logLines struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logLines) lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(l.b.Bytes()))
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}

func noTime(_ []string, a slog.Attr) slog.Attr {
	if a.Key == slog.TimeKey {
		return slog.Attr{}
	}
	return a
}
