//go:build linux

package archive

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/epmarker"
)

const boundCaseEnv = "SUBFLUX_ARCHIVE_BOUND"

// boundCases are what a process under boundSelf does with its seconds of the
// processor, what it says at its end, nothing for one that lives, and what that
// says of a rar. A build with the race check ends with 66 for want of memory.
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

func TestMain(m *testing.M) {
	name := os.Getenv(boundCaseEnv)
	if name == "" {
		os.Exit(m.Run())
	}
	if err := boundSelf(boundCases[name].seconds); err != nil {
		os.Exit(3)
	}
	boundCases[name].do()
}

func TestBoundSelf(t *testing.T) {
	for name, c := range boundCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
			cmd.Env = append(os.Environ(), boundCaseEnv+"="+name)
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
			if got := childError(err, nil, nil); !errors.Is(got, c.means) {
				t.Errorf("childError = %v, want %v", got, c.means)
			}
		})
	}
}

// TestRARProcessIsBound: the process that reads a rar has its limits before it
// reads the first byte.
func TestRARProcessIsBound(t *testing.T) {
	cmd := rarCommand(t.Context(), epmarker.Any())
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

// TestExtractRAR: the process gives what the reading in this one does, a
// subtitle or the reason there is none.
func TestExtractRAR(t *testing.T) {
	data := loadRARFixture(t)
	for name, want := range map[string]epmarker.Target{
		"any": epmarker.Any(), "the second": episode(1, 2), "none of them": episode(99, 99),
	} {
		t.Run(name, func(t *testing.T) {
			here, herr := extractWith(rarMembers, data, want)
			there, terr := extractRAR(data, want)
			if !bytes.Equal(here, there) || fmt.Sprint(herr) != fmt.Sprint(terr) || errors.Is(terr, ErrReader) {
				t.Errorf("in its own process %q, %v; here %q, %v", there, terr, here, herr)
			}
		})
	}
	if got, err := extractRAR(greedyRAR(), epmarker.Any()); got != nil || err == nil {
		t.Errorf("one that asks for 4 GiB = %q, %v; want no answer from it", got, err)
	}
	rarTurn <- struct{}{}
	read := make(chan struct{})
	go func() {
		defer close(read)
		_, _ = Extract(data, epmarker.Any())
	}()
	select {
	case <-read:
		t.Error("Extract read a rar without waiting for its turn, so not in the process that has limits")
	case <-time.After(200 * time.Millisecond):
	}
	<-rarTurn
	<-read
	cut := append([]byte("Rar!\x1a\x07\x01\x00"), bytes.Repeat([]byte{0xff}, 40)...)
	if got, err := extractRAR(cut, epmarker.Any()); got != nil || err == nil || errors.Is(err, ErrReader) {
		t.Errorf("a broken one = %q, %v; want a refusal of it", got, err)
	}
}

// TestRARReaderEnds: what says nothing about the file is no refusal of it.
func TestRARReaderEnds(t *testing.T) {
	for script, want := range map[string]error{
		"exit 1": ErrReader, // the limits could not be set
		"exit 2": errRARFault,
		"echo runtime: failed to create new OS thread >&2; exit 2": ErrReader,
		"exit 4":        ErrNotArchive,
		"kill -KILL $$": ErrReader, // the system had no memory left
	} {
		t.Run(script, func(t *testing.T) {
			said := capped{max: 4096}
			cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
			cmd.Stderr = &said
			if got := childError(cmd.Run(), nil, said.b.Bytes()); !errors.Is(got, want) {
				t.Errorf("childError = %v, want %v", got, want)
			}
		})
	}
	err := exec.CommandContext(t.Context(), "/nowhere/subflux").Run()
	if got := childError(err, nil, nil); !errors.Is(got, ErrReader) {
		t.Errorf("one that does not start = %v, want ErrReader", got)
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
	if !c.over || c.b.String() != "abcd" {
		t.Errorf("kept %q, over %v; want what fits", c.b.String(), c.over)
	}
}

// greedyRAR is a RAR 5 file header that asks for a window of 4 GiB, by the
// format's technical note (https://www.rarlab.com/technote.htm): signature, main
// header, file header with its bytes, end header.
func greedyRAR() []byte {
	const window = 1<<7 | 0x40 | 15<<10 // method 1, solid, 128 KiB << 15
	content := bytes.Repeat([]byte{0x55}, 64)
	file := append(vints(0, uint64(len(content)), 0x20, window, 1, 5), "a.srt"...)
	out := rarBlock([]byte("Rar!\x1a\x07\x01\x00"), 1, 0, nil, vints(4), nil)
	out = rarBlock(out, 2, 2, vints(uint64(len(content))), file, content)
	return rarBlock(out, 5, 0, nil, vints(0), nil)
}

func rarBlock(out []byte, typ, flags uint64, sizes, body, data []byte) []byte {
	h := append(append(vints(typ, flags), sizes...), body...)
	h = append(vints(uint64(len(h))), h...)
	out = binary.LittleEndian.AppendUint32(out, crc32.ChecksumIEEE(h))
	return append(append(out, h...), data...)
}

func vints(vs ...uint64) (b []byte) {
	for _, v := range vs {
		b = binary.AppendUvarint(b, v)
	}
	return b
}
