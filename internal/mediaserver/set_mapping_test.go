package mediaserver_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
)

// tree makes each directory under a fresh temporary root and answers the
// root, so a root's second-round units are real directories.
func tree(t *testing.T, dirs ...string) string {
	t.Helper()
	base := t.TempDir()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return base
}

func pingServer(t *testing.T, e *env, f *fake, c mediaserver.Config) (mediaserver.MappingReport, error) {
	t.Helper()
	return mediaserver.PingServer(t.Context(), []mediaserver.AdapterKind{fakeKind(map[string]*fake{c.ID: f})}, mediasource.Deps{}, c, e.roots.read, e.dir)
}

// TestPingServerReport: the connection test resolves the server's folders
// against subflux's roots as every call does, failing for a mapping no call
// could use and answering the pairs and unmatched folders otherwise; a
// Refresh under each root resolves as the report says.
func TestPingServerReport(t *testing.T) {
	two := tree(t, "a/Movies", "b/Movies", "b/TV", "media/movies", "media/tv")
	cases := []struct {
		name      string
		roots     []string
		libs      []string
		maps      []mediasource.PathMapping
		cause     mediaserver.Cause
		text      string
		refreshed map[string]string // local video -> server path, "" for not held
	}{
		{
			name: "no root pairs", roots: []string{"/media/Films"}, libs: []string{"/data/movies"}, cause: mediaserver.CauseNoMatch,
			text: "media server plex: connection test failed: none of subflux's folders match a library on plex; set path_mappings",
		},
		{
			name: "one root holding two libraries", roots: []string{two + "/media"}, libs: []string{"/data/movies", "/data/tv"},
			text: "Connected. subflux's " + two + "/media/movies is plex's /data/movies; subflux's " + two + "/media/tv is plex's /data/tv.",
			refreshed: map[string]string{
				two + "/media/movies/F/F.mkv":  "/data/movies/F/F.mkv",
				two + "/media/tv/S/S01E01.mkv": "/data/tv/S/S01E01.mkv",
			},
		},
		{
			name: "a root no library holds", roots: []string{"/srv/movies", "/srv/music"}, libs: []string{"/data/movies"},
			text:      "Connected. subflux's /srv/movies is plex's /data/movies. These folders match no library on plex: /srv/music. Set path_mappings if the server holds them.",
			refreshed: map[string]string{"/srv/movies/F/F.mkv": "/data/movies/F/F.mkv", "/srv/music/A/a.mkv": ""},
		},
		{
			name: "a unit no library holds", roots: []string{two + "/a/Movies", two + "/b"}, libs: []string{"/data/Movies", "/data/TV"},
			text: "Connected. subflux's " + two + "/a/Movies is plex's /data/Movies; subflux's " + two + "/b/TV is plex's /data/TV. " +
				"These folders match no library on plex: " + two + "/b/Movies. Set path_mappings if the server holds them.",
			refreshed: map[string]string{
				two + "/a/Movies/Film/Film.mkv": "/data/Movies/Film/Film.mkv",
				two + "/b/TV/S/S01E01.mkv":      "/data/TV/S/S01E01.mkv",
				two + "/b/Movies/Film/Film.mkv": "",
			},
		},
		{
			name: "ambiguous", roots: []string{"/l/a/Movies", "/l/b/Movies"}, libs: []string{"/s/x/Movies", "/s/y/Movies"}, cause: mediaserver.CauseAmbiguous,
			text: "media server plex: connection test failed: two of plex's library folders, numbers 1 and 2 among its video library folders, match subflux's folder /l/a/Movies; set path_mappings for this server",
		},
		{
			name: "uncertain", roots: []string{"/incoming/Movies"}, libs: []string{"/srv/Archive", "/srv/Movies"}, cause: mediaserver.CauseUncertain,
			text: "media server plex: connection test failed: plex has library folders subflux can't match to its own (number 1 among its video library folders); set path_mappings for this server",
		},
		{
			name: "no roots", libs: []string{"/data/movies"},
			text: "Connected. subflux doesn't know its own folders yet, because no media source reports a folder, so the mapping isn't checked.",
		},
		{
			name: "configured, no roots", libs: []string{"/data/movies"},
			maps:      []mediasource.PathMapping{{From: "/data/movies", To: "/m/movies"}},
			text:      "Connected. subflux doesn't know its own folders yet, because no media source reports a folder, so the mapping isn't checked.",
			refreshed: map[string]string{"/m/movies/F/F.mkv": "/data/movies/F/F.mkv"},
		},
		{
			name: "configured inside a broad root", roots: []string{"/media"}, libs: []string{"/srv/Films"},
			maps:      []mediasource.PathMapping{{From: "/srv/Films", To: "/media/Films"}},
			text:      "Connected. subflux's /media/Films is plex's /srv/Films. Only part of these folders matches a library on plex: /media.",
			refreshed: map[string]string{"/media/Films/F/F.mkv": "/srv/Films/F/F.mkv", "/media/Other/F.mkv": ""},
		},
		{
			name: "configured subtree a library holds only through the mapping", roots: []string{"/media"}, libs: []string{"/media/Films"},
			maps:  []mediasource.PathMapping{{From: "/elsewhere", To: "/media/Films"}},
			cause: mediaserver.CauseNoMatch,
			text:  "media server plex: connection test failed: none of subflux's folders match a library on plex; set path_mappings",
		},
		{
			name: "configured range no library holds", roots: []string{"/media"}, libs: []string{"/media/TV"},
			maps:      []mediasource.PathMapping{{From: "/srv/Films", To: "/media/Films"}},
			text:      "Connected. subflux's /media is plex's /media. Only part of these folders matches a library on plex: /media. These folders match no library on plex: /media/Films. Set path_mappings if the server holds them.",
			refreshed: map[string]string{"/media/TV/S/S01E01.mkv": "/media/TV/S/S01E01.mkv", "/media/Films/F/F.mkv": ""},
		},
		{
			name: "configured", roots: []string{"/m/movies", "/m/other"}, libs: []string{"/data/movies"},
			maps:      []mediasource.PathMapping{{From: "/data/movies", To: "/m/movies"}},
			text:      "Connected. subflux's /m/movies is plex's /data/movies. These folders match no library on plex: /m/other. Set path_mappings if the server holds them.",
			refreshed: map[string]string{"/m/movies/F/F.mkv": "/data/movies/F/F.mkv", "/m/other/F/F.mkv": ""},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.roots.set(c.roots)
			f := &fake{}
			f.setLibs(c.libs...)
			rep, err := pingServer(t, e, f, cfg("plex", "http://a", c.maps...))
			if c.cause != mediaserver.CauseOther {
				if se := serverErr(t, err); se.Cause != c.cause || err.Error() != c.text {
					t.Errorf("PingServer = %v, want %q", err, c.text)
				}
				return
			}
			if err != nil {
				t.Fatalf("PingServer = %v, want a pass", err)
			}
			if got := rep.Text(); got != c.text {
				t.Errorf("Text = %q, want %q", got, c.text)
			}
			if rep.Known != (len(c.roots) > 0) {
				t.Errorf("Known = %v", rep.Known)
			}
			s := e.active(t, map[string]*fake{"plex": f}, nil, cfg("plex", "http://a", c.maps...))
			for local, want := range c.refreshed {
				before := len(f.calls())
				err := s.Refresh(t.Context(), "plex", local)
				got := f.calls()[before:]
				switch {
				case want == "" && (!errors.Is(err, mediaserver.ErrNotHeld) || len(got) != 0):
					t.Errorf("Refresh(%s) = %v, sent %v; want not held, as the report says", local, err, got)
				case want != "" && (err != nil || !slices.Equal(got, []string{want})):
					t.Errorf("Refresh(%s) = %v, sent %v; want %s, as the report says", local, err, got, want)
				}
			}
		})
	}
	for name, maps := range map[string][]mediasource.PathMapping{
		"roots not answered":             nil,
		"configured, roots not answered": {{From: "/data/movies", To: "/m/movies"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.roots.set([]string{"/m/movies"}, "radarr")
			f := &fake{}
			f.setLibs("/data/movies")
			rep, err := pingServer(t, e, f, cfg("plex", "http://a", maps...))
			want := "Connected. subflux doesn't know all its own folders yet (radarr hasn't answered), so the mapping isn't checked."
			if err != nil || rep.Known || rep.Text() != want {
				t.Errorf("PingServer = %q %v known %v, want %q", rep.Text(), err, rep.Known, want)
			}
		})
	}
	t.Run("failed read", func(t *testing.T) {
		f := &fake{}
		f.setLibs(`D:\Media`)
		if _, err := pingServer(t, newEnv(t), f, cfg("plex", "http://a")); serverErr(t, err).Cause != mediaserver.CauseNoFolder {
			t.Errorf("PingServer = %v, want no usable folder", err)
		}
	})
	t.Run("failed setup", func(t *testing.T) {
		if _, err := pingServer(t, newEnv(t), &fake{}, cfg("plex", "bad")); serverErr(t, err).Cause != mediaserver.CauseSetup {
			t.Errorf("PingServer = %v, want the setup failure", err)
		}
	})
}

// TestPartialRootsWait: a source whose roots aren't read yet leaves derived
// mapping undecided: no request after the folder read, no alert, and the
// connection test says which source; a configured mapping is unaffected.
func TestPartialRootsWait(t *testing.T) {
	e := newEnv(t)
	e.roots.set([]string{"/a/Movies"}, "down")
	f := &fake{}
	f.setLibs("/data/Movies", "/data/TV")
	mapped := &fake{}
	mapped.setLibs("/data/Movies", "/data/TV")
	s := e.active(t, map[string]*fake{"plex": f, "mapped": mapped}, nil,
		cfg("plex", "http://a"), cfg("mapped", "http://b", mediasource.PathMapping{From: "/data/Movies", To: "/a/Movies"}))
	const video = "/a/Movies/Film/Film.mkv"

	err := s.Refresh(t.Context(), "plex", video)
	if se := serverErr(t, err); se.Cause != mediaserver.CauseRootsUnknown || se.Answered || !httpclient.IsTransient(err) ||
		err.Error() != "media server plex: refresh failed: subflux doesn't know its own folders yet" {
		t.Errorf("Refresh = %v, want the transient roots-unknown error", err)
	}
	if got := f.calls(); len(got) != 0 {
		t.Errorf("refreshed %v with roots unknown, want nothing", got)
	}
	if err := s.Ping(t.Context(), "plex"); err != nil {
		t.Errorf("Ping = %v, want the read's success", err)
	}
	if text, raised := alert(e.st, "plex"); raised {
		t.Errorf("alert %q raised with roots unknown", text)
	}
	rep, err := pingServer(t, e, f, cfg("plex", "http://a"))
	if want := "Connected. subflux doesn't know all its own folders yet (down hasn't answered), so the mapping isn't checked."; err != nil || rep.Text() != want {
		t.Errorf("PingServer = %q %v, want %q", rep.Text(), err, want)
	}
	if err := s.Refresh(t.Context(), "mapped", video); err != nil || !slices.Equal(mapped.calls(), []string{"/data/Movies/Film/Film.mkv"}) {
		t.Errorf("configured Refresh = %v, sent %v; want the mapped path", err, mapped.calls())
	}

	e.roots.set([]string{"/a/Movies", "/b/TV"})
	if err := s.Refresh(t.Context(), "plex", video); err != nil || !slices.Equal(f.calls(), []string{"/data/Movies/Film/Film.mkv"}) {
		t.Errorf("Refresh once every source answered = %v, sent %v; want /data/Movies/Film/Film.mkv", err, f.calls())
	}
}

// TestRoundTwoReadFails: a root the second round can't read leaves the
// mapping undecided, holding an uncertain record as it was; an absent or
// empty root is uncertain instead, the empty one named in the text.
func TestRoundTwoReadFails(t *testing.T) {
	base := tree(t, "a/Movies", "b")
	b := base + "/b"
	video := base + "/a/Movies/Film/Film.mkv"
	e := newEnv(t, base+"/a/Movies", b)
	denied := errDir{errs: map[string]error{}}
	e.dir = &denied
	f := &fake{}
	f.setLibs("/data/Movies", "/data/TV")
	s := e.active(t, map[string]*fake{"plex": f}, nil, cfg("plex", "http://a"))
	empty := "media server plex can't be used: plex has library folders subflux can't match to its own (number 2 among its video library folders); set path_mappings for this server; " +
		"subflux's folder " + b + " holds no folders; if it is a mount that is offline, it clears once the mount is back"

	if err := s.Refresh(t.Context(), "plex", video); serverErr(t, err).Cause != mediaserver.CauseUncertain {
		t.Fatalf("Refresh over an empty root = %v, want uncertain", err)
	}
	if text, raised := alert(e.st, "plex"); !raised || text != empty {
		t.Fatalf("alert %q %v, want %q", text, raised, empty)
	}
	rep, err := pingServer(t, e, f, cfg("plex", "http://a"))
	if !mediaserver.IsAmbiguous(err) || !slices.Contains(rep.Unmatched, b) {
		t.Errorf("PingServer = %+v %v, want uncertain with %s unmatched", rep, err, b)
	}

	denied.errs[b] = fs.ErrPermission
	err = s.Refresh(t.Context(), "plex", video)
	if se := serverErr(t, err); se.Cause != mediaserver.CauseRootsUnknown || !httpclient.IsTransient(err) ||
		err.Error() != "media server plex: refresh failed: subflux can't read its folder "+b {
		t.Errorf("Refresh over an unreadable root = %v, want roots unknown naming %s", err, b)
	}
	if got := f.calls(); len(got) != 0 {
		t.Errorf("refreshed %v, want nothing while undecided", got)
	}
	if err := s.Ping(t.Context(), "plex"); err != nil {
		t.Errorf("Ping = %v, want the read's success", err)
	}
	if text, raised := alert(e.st, "plex"); !raised || text != empty {
		t.Errorf("alert %q %v, want the held uncertain record untouched", text, raised)
	}
	rep, err = pingServer(t, e, f, cfg("plex", "http://a"))
	if want := "Connected. subflux can't read its folder " + b + ", so the mapping isn't checked."; err != nil || rep.Text() != want {
		t.Errorf("PingServer = %q %v, want %q", rep.Text(), err, want)
	}

	delete(denied.errs, b)
	if err := os.Mkdir(b+"/TV", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Ping(t.Context(), "plex"); err != nil {
		t.Errorf("Ping = %v, want a certain server", err)
	}
	if text, raised := alert(e.st, "plex"); raised {
		t.Errorf("alert %q kept once %s holds TV", text, b)
	}
	if err := s.Refresh(t.Context(), "plex", video); err != nil || !slices.Equal(f.calls(), []string{"/data/Movies/Film/Film.mkv"}) {
		t.Errorf("Refresh = %v, sent %v; want /data/Movies/Film/Film.mkv", err, f.calls())
	}

	t.Run("a link to a directory pairs", func(t *testing.T) {
		if err := os.Remove(b + "/TV"); err != nil {
			t.Fatal(err)
		}
		target := tree(t, "shows")
		if err := os.Symlink(target+"/shows", b+"/TV"); err != nil {
			t.Fatal(err)
		}
		if err := s.Refresh(t.Context(), "plex", b+"/TV/S/S01E01.mkv"); err != nil || f.calls()[len(f.calls())-1] != "/data/TV/S/S01E01.mkv" {
			t.Errorf("Refresh under the link = %v, sent %v; want /data/TV/S/S01E01.mkv", err, f.calls())
		}
	})
	for name, prepare := range map[string]func(t *testing.T){
		"absent": func(t *testing.T) {
			if err := os.RemoveAll(b); err != nil {
				t.Fatal(err)
			}
		},
		"dot directory and a file": func(t *testing.T) {
			if err := os.RemoveAll(b); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(b+"/.snapshots", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(b+"/TV", nil, 0o644); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			prepare(t)
			if err := s.Refresh(t.Context(), "plex", video); serverErr(t, err).Cause != mediaserver.CauseUncertain {
				t.Errorf("Refresh = %v, want uncertain, never roots unknown", err)
			}
		})
	}
}
