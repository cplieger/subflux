package archive

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/cplieger/subflux/internal/epmarker"
)

// A rar is read in a process of its own, so the system bounds the time and the
// memory it takes.

// rarChild is the name of that process, which is this program again. Its
// arguments are the season and the episode, 0 and 0 for any.
const rarChild = "subflux-rar"

// A pack of some dozen subtitles is read in milliseconds.
const (
	rarSeconds = 10        // of the processor
	rarMemory  = 512 << 20 // above what the program has at its start
)

// rarWait is the same by the clock, for a machine that has much to do.
const rarWait = 6 * rarSeconds * time.Second

// rarTurn lets one rar be read at a time, so many bad ones take no more than one.
var rarTurn = make(chan struct{}, 1)

// The exit codes of the process: its answer is on its standard output, for
// exitRefused the reason. The Go runtime ends it with 2, at a fault of the reader
// and for want of memory.
const (
	exitBroken     = 1
	exitFault      = 2
	exitRefused    = 3
	exitNotArchive = 4
	exitTime       = 5
)

// ErrReader says that the reader of rar files did not get to an answer, which
// says nothing about the file: another try may read it.
var ErrReader = errors.New("the reader of rar files gave no answer")

var (
	errRARFault = errors.New("could not read the rar: it is damaged, or needs more memory than a subtitle archive may")
	errRARTime  = errors.New("could not read the rar: it needs more time than a subtitle archive may")
)

func init() {
	if os.Args[0] == rarChild && len(os.Args) == 3 {
		os.Exit(rarMain(os.Args[1], os.Args[2], os.Stdin, os.Stdout))
	}
}

// rarMain is the process: it reads the rar in and writes the subtitle of the
// episode to out, or why there is none.
func rarMain(season, episode string, in io.Reader, out io.Writer) int {
	// Where the container runs out of memory, the system ends this process first.
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)
	if err := boundSelf(rarSeconds); err != nil {
		return exitBroken
	}
	s, serr := strconv.Atoi(season)
	e, eerr := strconv.Atoi(episode)
	data, err := io.ReadAll(in)
	if errors.Join(serr, eerr, err) != nil {
		return exitBroken
	}
	content, err := extractWith(rarMembers, data, epmarker.For(epmarker.Marker{Season: s, Episode: e}))
	code := 0
	switch {
	case errors.Is(err, ErrNotArchive):
		return exitNotArchive
	case err != nil:
		content, code = []byte(err.Error()), exitRefused
		content = content[:min(len(content), maxExtractSize)]
	}
	if _, err := out.Write(content); err != nil {
		return exitBroken
	}
	return code
}

// boundSelf sets the limits of the process, seconds of the processor among
// them. Past those it ends with exitTime, and a second later the system ends it.
func boundSelf(seconds uint64) error {
	size, err := addressSpace()
	if err != nil {
		return err
	}
	expired := make(chan os.Signal, 1)
	signal.Notify(expired, syscall.SIGXCPU)
	go func() {
		<-expired
		os.Exit(exitTime)
	}()
	return errors.Join(
		lower(syscall.RLIMIT_AS, size+rarMemory, size+rarMemory),
		lower(syscall.RLIMIT_CPU, seconds, seconds+1),
	)
}

// lower sets a limit of the process, or keeps the one it has where that is
// lower: only root may raise it again.
func lower(what int, soft, hard uint64) error {
	var has syscall.Rlimit
	if err := syscall.Getrlimit(what, &has); err != nil {
		return err
	}
	return syscall.Setrlimit(what, &syscall.Rlimit{Cur: min(soft, has.Max), Max: min(hard, has.Max)})
}

// addressSpace is what the process has mapped.
func addressSpace() (uint64, error) {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, err
	}
	sc := bufio.NewScanner(bytes.NewReader(status))
	for sc.Scan() {
		if f := bytes.Fields(sc.Bytes()); len(f) == 3 && string(f[0]) == "VmSize:" {
			kb, err := strconv.ParseUint(string(f[1]), 10, 64)
			return kb << 10, err
		}
	}
	return 0, errors.New("the size of the process is not known")
}

// rarCommand is the process that reads a rar for want. It gets none of this
// one's environment, which can hold a password.
func rarCommand(ctx context.Context, want epmarker.Target) *exec.Cmd {
	m := want.Marker()
	cmd := exec.CommandContext(ctx, "/proc/self/exe")
	cmd.Args = []string{rarChild, strconv.Itoa(m.Season), strconv.Itoa(m.Episode)}
	cmd.Env = []string{}
	cmd.WaitDelay = time.Second
	return cmd
}

// capped keeps what is written to it, but nothing past max.
type capped struct {
	b    bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	fit := min(len(p), c.max-c.b.Len())
	c.over = c.over || fit < len(p)
	_, _ = c.b.Write(p[:fit]) // never fails
	return len(p), nil
}

// extractRAR has a process read data for want. The wait for the turn is as long
// as those before it take, rarWait each.
func extractRAR(data []byte, want epmarker.Target) ([]byte, error) {
	if !bytes.Contains(data, []byte("Rar!\x1a\x07")) {
		return nil, ErrNotArchive
	}
	rarTurn <- struct{}{}
	defer func() { <-rarTurn }()
	ctx, cancel := context.WithTimeout(context.Background(), rarWait)
	defer cancel()
	out, said := capped{max: maxExtractSize}, capped{max: 4096}
	cmd := rarCommand(ctx, want)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), &out, &said
	err := cmd.Run()
	switch {
	case err == nil && !out.over:
		return out.b.Bytes(), nil
	case ctx.Err() != nil:
		return nil, fmt.Errorf("%w within %s", ErrReader, rarWait)
	case err == nil:
		return nil, fmt.Errorf("%w that is short enough", ErrReader)
	}
	return nil, childError(err, out.b.Bytes(), said.b.Bytes())
}

// noThread is what the Go runtime says before it ends with exitFault because
// the container lets it start no thread more.
var noThread = []byte("new OS thread")

// childError is what the end of the process, which wrote out and said, says of
// the rar. Being killed says nothing: a machine with too little memory does it.
func childError(err error, out, said []byte) error {
	var exit *exec.ExitError
	switch {
	case !errors.As(err, &exit):
		return fmt.Errorf("%w: it did not run: %w", ErrReader, err)
	case exit.ExitCode() == exitNotArchive:
		return ErrNotArchive
	case exit.ExitCode() == exitRefused:
		return errors.New(string(out))
	case exit.ExitCode() == exitFault && !bytes.Contains(said, noThread):
		return errRARFault
	case exit.ExitCode() == exitTime:
		return errRARTime
	}
	return fmt.Errorf("%w: it ended with %s", ErrReader, exit)
}
