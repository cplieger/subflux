package archive

import (
	"bufio"
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
)

// A rar is read in a process of its own, so the system bounds the time and the
// memory it takes.

// rarChild is the name of that process, which is this program again. Its one
// argument are the members to read, none for a list of their names.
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
	exitBroken      = 1
	exitFault       = 2
	exitRefused     = 3
	exitNoContainer = 4
	exitTime        = 5
)

var (
	errRARFault = errtext.New("it is damaged, or needs more memory than a subtitle archive may")
	errRARTime  = errtext.New("it needs more time than a subtitle archive may")
)

func init() {
	if os.Args[0] == rarChild {
		os.Exit(rarMain(os.Args[1], os.Stdin, os.Stdout))
	}
}

// rarMain is the process: it reads the rar in and writes to out the names of
// its members, or the contents of those that which names.
func rarMain(which string, in io.Reader, out io.Writer) int {
	// Where the container runs out of memory, the system ends this process first.
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)
	if err := boundSelf(rarSeconds); err != nil {
		return exitBroken
	}
	var members []int
	for f := range strings.FieldsSeq(which) {
		i, err := strconv.Atoi(f)
		if err != nil {
			return exitBroken
		}
		members = append(members, i)
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return exitBroken
	}
	var answer any
	if len(members) == 0 {
		answer, err = rarNames(data)
	} else {
		answer, err = rarContents(data, members)
	}
	switch {
	case errors.Is(err, errNoContainer):
		return exitNoContainer
	case err != nil:
		if _, werr := io.WriteString(out, errtext.Line(err)); werr != nil {
			return exitBroken
		}
		return exitRefused
	}
	if err := gob.NewEncoder(out).Encode(answer); err != nil {
		return exitBroken
	}
	return 0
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
	return 0, errtext.New("the size of the process is not known")
}

// rarCommand is the process that reads the members which. It gets none of this
// one's environment, which can hold a password.
func rarCommand(ctx context.Context, which []int) *exec.Cmd {
	arg := make([]string, len(which))
	for k, i := range which {
		arg[k] = strconv.Itoa(i)
	}
	cmd := exec.CommandContext(ctx, "/proc/self/exe")
	cmd.Args = []string{rarChild, strings.Join(arg, " ")}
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

// inChild gives the rar data to the process and answers what it writes. The
// wait for the turn is as long as those before it take, rarWait each, and the
// search runs no more than a few at once.
func inChild(ctx context.Context, data []byte, which []int) ([]byte, error) {
	select {
	case rarTurn <- struct{}{}:
		defer func() { <-rarTurn }()
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	bounded, cancel := context.WithTimeout(ctx, rarWait)
	defer cancel()
	out, said := capped{max: maxRARAnswer}, capped{max: 4096}
	cmd := rarCommand(bounded, which)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), &out, &said
	err := cmd.Run()
	switch {
	case err == nil && !out.over:
		return out.b.Bytes(), nil
	case ctx.Err() != nil:
		return nil, context.Cause(ctx)
	case bounded.Err() != nil:
		return nil, errtext.Errorf("%w within %s", ErrReader, errtext.Own(rarWait.String()))
	case err == nil:
		return nil, errtext.Errorf("%w that is short enough", ErrReader)
	}
	return nil, childError(err, out.b.Bytes(), said.b.Bytes())
}

// noThread is what the Go runtime says before it ends with exitFault because
// the container lets it start no thread more.
var noThread = []byte("new OS thread")

// childError is what the end of the process, which wrote out and said, says of
// the rar. Being killed says nothing: a machine with too little memory does it.
func childError(err error, out, said []byte) error {
	exit, ended := errors.AsType[*exec.ExitError](err)
	switch {
	case !ended:
		return errtext.Errorf("%w: it did not run: %w", ErrReader, err)
	case exit.ExitCode() == exitNoContainer:
		return errNoContainer
	case exit.ExitCode() == exitRefused:
		return refuse(nil, errtext.Say("%s", errtext.Own(string(out))))
	case exit.ExitCode() == exitFault && !bytes.Contains(said, noThread):
		return refuse(errRARFault, errtext.Say("could not read the rar"))
	case exit.ExitCode() == exitTime:
		return refuse(errRARTime, errtext.Say("could not read the rar"))
	}
	return errtext.Errorf("%w: it ended with %s", ErrReader, errtext.Own(exit.String()))
}
