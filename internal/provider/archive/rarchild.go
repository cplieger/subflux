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
	"strconv"
	"syscall"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
)

// A rar is read in a process of its own, so the system bounds the time and the
// memory it takes.

// rarChild is the first argument of that process, which is this program again.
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
)

var (
	errRARFault = errtext.New("it is damaged, or needs more memory than a subtitle archive may")
	errRARTime  = errtext.New("it needs more time than a subtitle archive may")
)

func init() {
	if os.Args[0] == rarChild {
		os.Exit(rarMain(os.Stdin, os.Stdout))
	}
}

// rarMain is the process: it reads the rar in and writes its members to out.
func rarMain(in io.Reader, out io.Writer) int {
	// Where the container runs out of memory, the system ends this process first.
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)
	if err := boundSelf(rarSeconds); err != nil {
		return exitBroken
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return exitBroken
	}
	ms, err := readRAR(data)
	switch {
	case errors.Is(err, errNoContainer):
		return exitNoContainer
	case err != nil:
		if _, werr := io.WriteString(out, errtext.Line(err)); werr != nil {
			return exitBroken
		}
		return exitRefused
	}
	if err := gob.NewEncoder(out).Encode(ms); err != nil {
		return exitBroken
	}
	return 0
}

// boundSelf sets the limits of the process, seconds of the processor among
// them. The system ends it past them.
func boundSelf(seconds uint64) error {
	size, err := addressSpace()
	if err != nil {
		return err
	}
	return errors.Join(
		syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: size + rarMemory, Max: size + rarMemory}),
		syscall.Setrlimit(syscall.RLIMIT_CPU, &syscall.Rlimit{Cur: seconds, Max: seconds}),
	)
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

// inChild gives the rar data to the process and answers what it writes. The
// process gets none of this one's environment, which can hold a password.
func inChild(ctx context.Context, data []byte) ([]byte, error) {
	select {
	case rarTurn <- struct{}{}:
		defer func() { <-rarTurn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	bounded, cancel := context.WithTimeout(ctx, rarWait)
	defer cancel()
	cmd := exec.CommandContext(bounded, "/proc/self/exe")
	cmd.Args = []string{rarChild}
	cmd.Env = []string{}
	cmd.Stdin = bytes.NewReader(data)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, childError(err, out)
}

// childError is what the end of the process says of the rar. Only a refusal of
// its own, a fault and its whole time used up do: a machine with much to do or
// too little memory can end it as well.
func childError(err error, out []byte) error {
	exit, ended := errors.AsType[*exec.ExitError](err)
	switch {
	case !ended:
	case exit.ExitCode() == exitNoContainer:
		return errNoContainer
	case exit.ExitCode() == exitRefused:
		return refuse(nil, errtext.Say("%s", errtext.Own(string(out))))
	case exit.ExitCode() == exitFault:
		return refuse(errRARFault, errtext.Say("could not read the rar"))
	case exit.UserTime()+exit.SystemTime() >= (rarSeconds-1)*time.Second:
		return refuse(errRARTime, errtext.Say("could not read the rar"))
	}
	return errtext.Errorf("%w: %w", ErrReader, err)
}
