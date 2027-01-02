package status

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/subflux/internal/enumtext"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

// JobID is a job's opaque id: the 32 lowercase hex digits Begin assigns.
type JobID string

// Kind is what a job does.
type Kind uint8

// The job kinds; the zero Kind is none of them.
const (
	Scan Kind = iota + 1
	Import
	ItemScan
	Download
	Sync
	Backup
)

// State is where a job is in its life.
type State uint8

// The job states; the zero State is none of them.
const (
	Queued State = iota + 1
	Running
	Done
)

// Outcome is how a Done job ended; it is None until then.
type Outcome uint8

// The outcomes.
const (
	None Outcome = iota
	Succeeded
	Failed
	Cancelled
	Partial
	Interrupted
)

// The sentinels the job calls return.
var (
	ErrJobUnrecorded  = errtext.New("the job was not recorded")
	ErrJobCapacity    = errtext.New("the job records are full")
	ErrNotCancellable = errtext.New("the job cannot be cancelled")
	ErrUnknownJob     = errtext.New("the job is unknown")
	ErrJobNotOwned    = errtext.New("the job belongs to another user")
)

// Cause is why a job ended as it did: a code word or an error's line, which
// only errtext builds.
type Cause = errtext.Text

// Job is one unit of work as observers and the persister see it.
type Job struct {
	Started time.Time
	Ended   time.Time
	ID      JobID
	Scope   string
	Phase   string
	Cause   Cause
	// Source is the media source a scan job reads, "" for every other job.
	Source media.SourceID
	// Owner is the starting principal's user ID, BypassOwner for the bypass
	// principal, SystemOwner only for scheduled work (OwnerOf).
	Owner       int64
	Done, Total int
	Found       int // subtitles a search has saved
	// Rest is what the persister stores beside a new record in the same save:
	// statedb.Resync or nothing. It is not part of the record and never read
	// back.
	Rest    any
	Rev     uint64
	Kind    Kind
	State   State
	Outcome Outcome
	// Cancellable is derived by Update: a stop handle and State != Done.
	Cancellable bool
}

type liveJob struct {
	stop func()
	job  Job
	// durable is false from a job's Done transition until its terminal
	// record is stored; retention never evicts such a job.
	durable  bool
	saving   bool
	attempts int
}

// Begin records job and makes it live: it assigns ID, Rev 1 and Queued and
// inserts the record before returning, so the caller runs the work only
// after a nil error. ErrJobCapacity passes through; any other failure is
// ErrJobUnrecorded and wraps the store's error.
func (s *Store) Begin(ctx context.Context, job Job, stop func()) (Job, error) {
	if !validKind(job.Kind) {
		slog.Error("job.kind.invalid", "kind", int(job.Kind))
		return Job{}, ErrJobUnrecorded
	}
	job.ID = newJobID()
	job.Rev = 1
	job.State = Queued
	job.Outcome = None
	job.Done = 0
	job.Phase, job.Cause = "", Cause{}
	job.Started = time.Now()
	job.Ended = time.Time{}
	job.Cancellable = stop != nil

	switch err := s.p.InsertJob(ctx, job, DefaultLimits); {
	case errors.Is(err, ErrJobCapacity):
		if job.Owner == SystemOwner {
			slog.Error("job.records.full", "detail", "the system's job records are full of unfinished jobs", "kind", job.Kind.String())
		}
		return Job{}, ErrJobCapacity
	case err != nil:
		slog.Error("job.record.failed", "kind", job.Kind.String(), "error", errtext.Line(err), "", errtext.Detail(err))
		return Job{}, errtext.Errorf("%w: %w", ErrJobUnrecorded, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	job.Rest = nil
	s.live[job.ID] = &liveJob{job: job, stop: stop, durable: true}
	s.bump()
	return job, nil
}

// Answer is job id as the answer of the call ctx belongs to, which asked for
// what that job already does; a call sent again gets the same one.
func (s *Store) Answer(ctx context.Context, id JobID) (Job, error) {
	j, found, err := s.Get(ctx, id)
	if err == nil && !found {
		return Job{}, ErrUnknownJob
	}
	if err == nil {
		err = s.p.AnswerJob(ctx, j)
	}
	if err != nil {
		slog.Error("job.answer.failed", "error", errtext.Line(err), "", errtext.Detail(err))
		return Job{}, errtext.Errorf("%w: %w", ErrJobUnrecorded, err)
	}
	return j, nil
}

// Get answers the live job, then the stored record.
func (s *Store) Get(ctx context.Context, id JobID) (Job, bool, error) {
	s.mu.Lock()
	if l, ok := s.live[id]; ok {
		j := l.job
		s.mu.Unlock()
		return j, true, nil
	}
	s.mu.Unlock()
	j, ok, err := s.p.GetJob(ctx, id)
	if err != nil {
		return Job{}, false, errtext.Errorf("could not read the job: %w", err)
	}
	return j, ok, nil
}

// Update applies fn to a copy of the live job and keeps what callers may not
// change: ID, Kind, Scope, Owner, Started, Rev and Cancellable, which is
// derived as a stop handle and State != Done. A transition to Done needs an
// Outcome other than None (else Failed, with ERROR), sets Ended, drops the
// stop handle and is final; it stores the terminal record before returning,
// retried by Run on failure. An unknown or Done job is left alone.
func (s *Store) Update(id JobID, fn func(*Job)) {
	s.mu.Lock()
	l, ok := s.live[id]
	if !ok || l.job.State == Done {
		s.mu.Unlock()
		return
	}
	prev := l.job
	next := prev
	fn(&next)
	next.ID, next.Kind, next.Scope, next.Owner, next.Started = prev.ID, prev.Kind, prev.Scope, prev.Owner, prev.Started
	next.Rev = prev.Rev + 1
	if !validState(next.State) {
		slog.Error("job.state.invalid", "job_id", string(id), "state", int(next.State))
		next.State = prev.State
	}
	terminal := next.State == Done
	if terminal {
		if next.Outcome == None || next.Outcome > Interrupted {
			slog.Error("job.outcome.invalid", "job_id", string(id), "outcome", int(next.Outcome))
			next.Outcome = Failed
		}
		next.Ended = time.Now()
		l.stop = nil
		l.durable = false
		l.attempts = 0
		s.unsaved[id] = true
	} else {
		next.Outcome = None
		next.Ended = time.Time{}
	}
	next.Cancellable = l.stop != nil && !terminal
	l.job = next
	s.bump()
	s.mu.Unlock()
	if terminal {
		s.persist(id)
	}
}

// Cancel calls a live job's stop handle for its starter or an admin; the
// job's own work then ends it. A job that is not live is ErrUnknownJob; one
// another owner started, or any job for a by.Owner of SystemOwner (no
// principal's), is ErrJobNotOwned unless by is an admin; a Done job, or one
// started without a handle, is ErrNotCancellable.
func (s *Store) Cancel(id JobID, by Caller) error {
	s.mu.Lock()
	l, ok := s.live[id]
	if !ok {
		s.mu.Unlock()
		return ErrUnknownJob
	}
	if !by.Admin && (by.Owner == SystemOwner || l.job.Owner != by.Owner) {
		s.mu.Unlock()
		return ErrJobNotOwned
	}
	stop := l.stop
	cancellable := l.job.Cancellable
	s.mu.Unlock()
	if !cancellable || stop == nil {
		return ErrNotCancellable
	}
	stop()
	return nil
}

// liveJobs lists the live jobs keep accepts, newest started first, ties by
// ID; s.mu is held.
func (s *Store) liveJobs(keep func(*Job) bool) []Job {
	jobs := make([]Job, 0, len(s.live))
	for _, l := range s.live {
		if keep(&l.job) {
			jobs = append(jobs, l.job)
		}
	}
	slices.SortFunc(jobs, func(a, b Job) int { return jobOrder(&a, b.Started, b.ID) })
	return jobs
}

func newJobID() JobID {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return JobID(hex.EncodeToString(b[:]))
}

func validKind(k Kind) bool    { return k >= Scan && k <= Backup }
func validState(st State) bool { return st >= Queued && st <= Done }

var (
	kindNames    = []string{Scan: "scan", Import: "import", ItemScan: "item_scan", Download: "download", Sync: "sync", Backup: "backup"}
	stateNames   = []string{Queued: "queued", Running: "running", Done: "done"}
	outcomeNames = []string{None: "none", Succeeded: "succeeded", Failed: "failed", Cancelled: "cancelled", Partial: "partial", Interrupted: "interrupted"}
	healthNames  = []string{OK: "ok", Degraded: "degraded", Disabled: "disabled"}
)

// String is k's text form, or "kind(<n>)" for a value no constant names.
func (k Kind) String() string { return nameOf(kindNames, k, "kind") }

// String is st's text form, or "state(<n>)" for a value no constant names.
func (st State) String() string { return nameOf(stateNames, st, "state") }

// String is o's text form, or "outcome(<n>)" for a value no constant names.
func (o Outcome) String() string { return nameOf(outcomeNames, o, "outcome") }

// MarshalText writes the kind's snake_case name; a value no constant names
// is an error.
func (k Kind) MarshalText() ([]byte, error) {
	return enumtext.Marshal(kindNames, "kind", k)
}

// UnmarshalText reads a kind's snake_case name, refusing every other text.
func (k *Kind) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(kindNames, "kind", b, k)
}

// Values lists the words MarshalText writes.
func (Kind) Values() []string { return enumtext.Values(kindNames) }

// MarshalText writes the state's snake_case name; a value no constant names
// is an error.
func (st State) MarshalText() ([]byte, error) {
	return enumtext.Marshal(stateNames, "state", st)
}

// UnmarshalText reads a state's snake_case name, refusing every other text.
func (st *State) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(stateNames, "state", b, st)
}

// Values lists the words MarshalText writes.
func (State) Values() []string { return enumtext.Values(stateNames) }

// MarshalText writes the outcome's snake_case name, None as "none"; a value
// no constant names is an error.
func (o Outcome) MarshalText() ([]byte, error) {
	return enumtext.Marshal(outcomeNames, "outcome", o)
}

// UnmarshalText reads an outcome's snake_case name, refusing every other
// text.
func (o *Outcome) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(outcomeNames, "outcome", b, o)
}

// Values lists the words MarshalText writes.
func (Outcome) Values() []string { return enumtext.Values(outcomeNames) }

// MarshalText writes the health's snake_case name; a value no constant names
// is an error.
func (h Health) MarshalText() ([]byte, error) {
	return enumtext.Marshal(healthNames, "health", h)
}

// UnmarshalText reads a health's snake_case name, refusing every other text.
func (h *Health) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(healthNames, "health", b, h)
}

// Values lists the words MarshalText writes.
func (Health) Values() []string { return enumtext.Values(healthNames) }

// MarshalText writes the id as is; anything but 32 lowercase hex digits is an
// error, so no id Begin did not assign reaches the wire.
func (id JobID) MarshalText() ([]byte, error) {
	if !validJobID(string(id)) {
		return nil, errtext.New("the job id is invalid")
	}
	return []byte(id), nil
}

// UnmarshalText reads 32 lowercase hex digits, refusing every other text.
func (id *JobID) UnmarshalText(b []byte) error {
	if !validJobID(string(b)) {
		return errtext.New("the job id is invalid")
	}
	*id = JobID(b)
	return nil
}

func validJobID(s string) bool {
	return len(s) == 32 && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'f')
	})
}

func nameOf[T ~uint8](names []string, v T, what string) string {
	if int(v) < len(names) && names[v] != "" {
		return names[v]
	}
	return what + "(" + strconv.Itoa(int(v)) + ")"
}
