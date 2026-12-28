package archive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/testchild"
)

const boundCaseEnv = "SUBFLUX_ARCHIVE_BOUND"

// boundCases are what a process under boundSelf does with its seconds of the
// processor, and what it says at its end; nothing for one that lives. A build
// with the race check ends with 66 for want of memory.
var boundCases = map[string]struct {
	do      func()
	seconds uint64
	ends    []string
	means   error
}{
	"little": {func() {}, 60, []string{""}, nil},
	"time": {func() {
		for i := 0; ; i++ {
			sink = append(sink[:0], byte(i))
		}
	}, 1, []string{"exit status 5"}, errRARTime},
	"memory": {func() {
		for range 16 {
			kept = append(kept, make([]byte, 64<<20))
		}
	}, 60, []string{"exit status 2", "exit status 66"}, errRARFault},
}

var (
	sink []byte
	kept [][]byte
)

func runBoundChild(name string) int {
	if err := boundSelf(boundCases[name].seconds); err != nil {
		return 3
	}
	boundCases[name].do()
	return 0
}

// TestBoundSelf: the system ends a process that takes more time or memory than
// the reading of a rar may, and its end is a refusal of the rar.
func TestBoundSelf(t *testing.T) {
	for name, c := range boundCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
			cmd.Env = append(os.Environ(), boundCaseEnv+"="+name, "GORACE="+testchild.GORACE())
			said := ""
			err := cmd.Run()
			if err != nil {
				said = err.Error()
			}
			if ctx.Err() != nil {
				t.Fatal("the process was still there after a minute")
			}
			if !slices.Contains(c.ends, said) {
				t.Errorf("the process ended with %q, want %q", said, c.ends)
			}
			if c.means == nil || said == "exit status 66" {
				return
			}
			if got := childError(err, nil, nil); !errors.Is(got, c.means) || !httpclient.IsPermanent(got) {
				t.Errorf("childError = %v, want the refusal %v", got, c.means)
			}
		})
	}
}

// TestRARProcessIsBound: the process that reads a rar has its limits before it
// reads the first byte.
func TestRARProcessIsBound(t *testing.T) {
	cmd := rarCommand(t.Context(), nil)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = cmd.Wait()
	})
	limit := func(name string) string {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/limits", cmd.Process.Pid))
		if err != nil {
			t.Fatal(err)
		}
		_, rest, _ := strings.Cut(string(b), name)
		return strings.Join(strings.Fields(rest)[:2], " ")
	}
	for end := time.Now().Add(time.Minute); limit("Max cpu time") != "10 11"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("processor time %q after a minute, want 10 seconds", limit("Max cpu time"))
		}
	}
	if got := limit("Max address space"); strings.Contains(got, "unlimited") {
		t.Errorf("address space %q, want a limit", got)
	}
}

// TestRARReaderEnds: what says nothing about the file is no refusal of it.
func TestRARReaderEnds(t *testing.T) {
	sample := readFixture(t, "test.rar")
	t.Run("the caller goes away", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Open(ctx, sample); !errors.Is(err, context.Canceled) || httpclient.IsPermanent(err) {
			t.Errorf("Open = %v, want the caller's own end and no refusal of the file", err)
		}
	})
	t.Run("the caller says why", func(t *testing.T) {
		ctx, cancel := context.WithDeadlineCause(t.Context(), time.Now(), ErrReader)
		defer cancel()
		if _, err := Open(ctx, sample); !errors.Is(err, ErrReader) {
			t.Errorf("Open = %v, want the cause of the caller's end", err)
		}
	})
	t.Run("another one is read", func(t *testing.T) {
		rarTurn <- struct{}{}
		defer func() { <-rarTurn }()
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if _, err := Open(ctx, sample); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Open = %v, want it to wait for its turn until its caller's end", err)
		}
	})
	for script, want := range map[string]struct {
		is        error
		permanent bool
	}{
		"exit 1": {ErrReader, false}, // the limits could not be set
		"exit 2": {errRARFault, true},
		"echo runtime: failed to create new OS thread >&2; exit 2": {ErrReader, false},
		"exit 4":        {errNoContainer, false},
		"kill -KILL $$": {ErrReader, false}, // the system had no memory left
	} {
		t.Run(script, func(t *testing.T) {
			var said bytes.Buffer
			cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
			cmd.Stderr = &said
			if got := childError(cmd.Run(), nil, said.Bytes()); !errors.Is(got, want.is) || httpclient.IsPermanent(got) != want.permanent {
				t.Errorf("childError = %v, permanent %v; want %v, %v", got, httpclient.IsPermanent(got), want.is, want.permanent)
			}
		})
	}
	t.Run("it does not start", func(t *testing.T) {
		err := exec.CommandContext(t.Context(), "/nowhere/subflux").Run()
		if got := childError(err, nil, nil); !errors.Is(got, ErrReader) || httpclient.IsPermanent(got) {
			t.Errorf("childError = %v, want ErrReader and no refusal", got)
		}
	})
}

// TestRARBounds: the names are bounded together, and so are the contents that
// are read at once; a member there was no room for is said to be one.
func TestRARBounds(t *testing.T) {
	big := bytes.Repeat([]byte("a line of text\n"), maxMember/16)
	fit := maxRARContent / len(big)
	var files []rarFile
	var all []int
	for i := range fit + 1 {
		files = append(files, rarFile{name: fmt.Sprintf("%02d.srt", i), content: big})
		all = append(all, i)
	}
	files = append(files, rarFile{name: "small.srt", content: []byte(srt)})
	cs, err := rarContents(rar5(false, files...), append(all, fit+1))
	if err != nil || len(cs) != len(files) {
		t.Fatalf("rarContents = %d members, %v; want %d", len(cs), err, len(files))
	}
	for i, c := range cs {
		if want := i == fit; c.TooMuch != want || !want && !bytes.Equal(c.Data, files[i].content) {
			t.Errorf("member %d: %d bytes, too much %v; want too much %v", i, len(c.Data), c.TooMuch, want)
		}
	}
	long := strings.Repeat("n", 60000)
	files = nil
	for i := range maxRARNames/len(long) + 2 {
		files = append(files, rarFile{name: fmt.Sprintf("%02d%s.srt", i, long), content: []byte("x")})
	}
	if _, err := rarNames(rar5(false, files...)); !httpclient.IsPermanent(err) {
		t.Errorf("rarNames with %d long names = %v, want a refusal", len(files), err)
	}
}

// TestRARReadsNoFurther: what lies behind the wanted member is not looked at.
func TestRARReadsNoFurther(t *testing.T) {
	rar := rar5(false, rarFile{name: "a.srt", content: []byte("first")}, rarFile{name: "b.srt", content: []byte(srt)})
	cut := rar[:bytes.Index(rar, []byte("b.srt"))]
	if _, err := rarNames(cut); err == nil {
		t.Fatal("rarNames of half a rar has no error")
	}
	if cs, err := rarContents(cut, []int{0}); err != nil || string(cs[0].Data) != "first" {
		t.Errorf("rarContents = %+v, %v; want the first member", cs, err)
	}
}

// TestRARLoad: Load reads the members it is told, whatever their order, and
// drops the others.
func TestRARLoad(t *testing.T) {
	files := []rarFile{{name: "a.srt", content: []byte("first")}, {name: "b.srt", content: []byte("second")}, {name: "c.srt", content: []byte(srt)}}
	a, err := Open(t.Context(), rar5(false, files...))
	if err != nil {
		t.Fatal(err)
	}
	for _, which := range [][]int{{2, 0}, {1}} {
		if err := a.Load(t.Context(), which...); err != nil {
			t.Fatal(err)
		}
		for i := range files {
			b, err := a.Read(i)
			if want := slices.Contains(which, i); (err == nil) != want || want && !bytes.Equal(b, files[i].content) {
				t.Errorf("Read(%d) after Load(%v) = %q, %v", i, which, b, err)
			}
		}
	}
	if err := a.Load(t.Context(), 3); !httpclient.IsPermanent(err) {
		t.Errorf("Load of a member there is not = %v, want a refusal", err)
	}
}

// TestAnswerCapped: what the process writes past the cap is not kept.
func TestAnswerCapped(t *testing.T) {
	c := capped{max: 4}
	for _, s := range []string{"ab", "cde", "f"} {
		if n, err := c.Write([]byte(s)); n != len(s) || err != nil {
			t.Errorf("Write(%q) = %d, %v", s, n, err)
		}
	}
	if !c.over || c.b.String() != "ab" {
		t.Errorf("kept %q, over %v; want the first write alone", c.b.String(), c.over)
	}
}

// TestPlainTextNeedsNoReader: a subtitle that is no archive starts nothing.
func TestPlainTextNeedsNoReader(t *testing.T) {
	rarTurn <- struct{}{}
	defer func() { <-rarTurn }()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := Open(ctx, []byte(srt)); !errors.Is(err, ErrNotArchive) {
		t.Errorf("Open of a plain subtitle = %v, want ErrNotArchive at once", err)
	}
}
