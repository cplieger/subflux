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
}{
	"little": {func() {}, 60, []string{""}},
	"time": {func() {
		for i := 0; ; i++ {
			sink = append(sink[:0], byte(i))
		}
	}, 1, []string{"signal: killed"}},
	"memory": {func() {
		for range 16 {
			kept = append(kept, make([]byte, 64<<20))
		}
	}, 60, []string{"exit status 2", "exit status 66"}},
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
// the reading of a rar may.
func TestBoundSelf(t *testing.T) {
	for name, c := range boundCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
			cmd.Env = append(os.Environ(), boundCaseEnv+"="+name, "GORACE="+testchild.GORACE())
			said := ""
			if err := cmd.Run(); err != nil {
				said = err.Error()
			}
			if ctx.Err() != nil {
				t.Fatal("the process was still there after a minute")
			}
			if !slices.Contains(c.ends, said) {
				t.Errorf("the process ended with %q, want %q", said, c.ends)
			}
		})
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
		"exit 1":        {ErrReader, false}, // the limits could not be set
		"exit 2":        {errRARFault, true},
		"exit 4":        {errNoContainer, false},
		"kill -KILL $$": {ErrReader, false}, // the system had no memory left
	} {
		t.Run(script, func(t *testing.T) {
			err := exec.CommandContext(t.Context(), "sh", "-c", script).Run()
			if got := childError(err, nil); !errors.Is(got, want.is) || httpclient.IsPermanent(got) != want.permanent {
				t.Errorf("childError = %v, permanent %v; want %v, %v", got, httpclient.IsPermanent(got), want.is, want.permanent)
			}
		})
	}
	t.Run("it does not start", func(t *testing.T) {
		err := exec.CommandContext(t.Context(), "/nowhere/subflux").Run()
		if got := childError(err, nil); !errors.Is(got, ErrReader) || httpclient.IsPermanent(got) {
			t.Errorf("childError = %v, want ErrReader and no refusal", got)
		}
	})
}

// TestRARBounds: the members of one rar are bounded together.
func TestRARBounds(t *testing.T) {
	big := bytes.Repeat([]byte("a line of text\n"), maxMember/16)
	var files []rarFile
	for i := range maxRARContent/len(big) + 2 {
		files = append(files, rarFile{name: fmt.Sprintf("%02d.srt", i), content: big})
	}
	ms, err := readRAR(rar5(false, files...))
	if err != nil || len(ms) != len(files) {
		t.Fatalf("readRAR = %d members, %v; want %d", len(ms), err, len(files))
	}
	total := 0
	for _, m := range ms {
		total += len(m.Data)
	}
	if last := ms[len(ms)-1]; total > maxRARContent || last.Why == "" || ms[0].Why != "" {
		t.Errorf("%d bytes kept, the last member %q; want at most %d and a reason", total, last.Why, maxRARContent)
	}
	long := strings.Repeat("n", 60000)
	files = nil
	for i := range maxRARNames/len(long) + 2 {
		files = append(files, rarFile{name: fmt.Sprintf("%02d%s.srt", i, long), content: []byte("x")})
	}
	if _, err := readRAR(rar5(false, files...)); !httpclient.IsPermanent(err) {
		t.Errorf("readRAR with %d long names = %v, want a refusal", len(files), err)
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
