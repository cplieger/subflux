package disk

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/cplieger/subflux/internal/store"
	"golang.org/x/sys/unix"
)

// Do writes p down and carries it out. A plan that cannot be done now because of
// the disk is ErrWaits: it stays written down, its text with it, and Settle does it
// later. Any other error means that nothing was changed and the plan has ended.
func (d *Disk) Do(ctx context.Context, p *store.Plan) error {
	if !beside(p.Video, p.Path) {
		return fmt.Errorf("%w: the subtitle is not beside its video", ErrChanged)
	}
	for _, m := range p.Removes {
		if !beside(p.Video, m.Path) {
			return fmt.Errorf("%w: a file to remove is not beside the video", ErrChanged)
		}
	}
	if err := sound(p); err != nil {
		return err
	}
	defer d.alone(filepath.Dir(p.Video))()
	if err := d.free(p); err != nil {
		return err
	}
	if err := d.store.Begin(ctx, p); err != nil {
		return err
	}
	d.step("begun")
	// From here on it runs to its end; a caller that gives up changes nothing.
	return d.carry(context.WithoutCancel(ctx), p)
}

// sound refuses a plan that could not be carried out again after a kill.
func sound(p *store.Plan) error {
	switch {
	case p.Job == store.Delete:
		return nil
	case p.Job != store.Save && p.Job != store.Retime:
		return errors.New("a plan needs a job")
	case len(p.Text) > MaxText:
		return fmt.Errorf("%w: a subtitle is larger than %d bytes", ErrChanged, MaxText)
	case p.After == nil || p.After.SHA256 != Sum(p.Text) || p.After.Path != p.Path || p.After.Size != int64(len(p.Text)):
		return errors.New("the record of a plan does not fit its text")
	}
	return nil
}

// free refuses a save under a name that is taken by a file it does not replace,
// also by one with the same content: that is somebody else's.
func (d *Disk) free(p *store.Plan) error {
	if p.Job != store.Save || slices.ContainsFunc(p.Removes, func(m store.Must) bool { return m.Path == p.Path }) {
		return nil
	}
	at, err := d.open(p.Video)
	if err != nil {
		return nil //nolint:nilerr // the plan waits for the disk
	}
	defer at.close()
	if now, err := at.holds(filepath.Base(p.Path), p.After.SHA256); err == nil && now != nothing {
		return ErrTaken
	}
	return nil
}

// Settle carries out every plan that has not ended, after a start and from time to
// time. It answers how many still wait.
func (d *Disk) Settle(ctx context.Context) (waiting int, err error) {
	list, err := d.store.Plans(ctx)
	if err != nil {
		return 0, err
	}
	for i := range list {
		if err := ctx.Err(); err != nil {
			return waiting + len(list) - i, err
		}
		if d.settle(ctx, list[i].Path) {
			waiting++
		}
	}
	return waiting, nil
}

func (d *Disk) settle(ctx context.Context, path string) (waits bool) {
	defer d.alone(filepath.Dir(path))()
	p, err := d.store.PlanFor(ctx, path)
	if errors.Is(err, store.ErrPlanGone) {
		return false
	}
	if err != nil {
		d.log.Warn("a change that waits could not be read", "error", err)
		return true
	}
	err = d.carry(context.WithoutCancel(ctx), &p)
	switch {
	case errors.Is(err, ErrWaits):
		return true
	case err != nil:
		d.log.Warn("a change that waited was not done", "job", p.Job, "error", err)
	default:
		d.log.Info("a change that waited is done", "job", p.Job)
	}
	return false
}

// carry brings the disk to what p says and ends p. It can be run again from any
// point at which it was cut off.
func (d *Disk) carry(ctx context.Context, p *store.Plan) error {
	why, err := d.act(ctx, p)
	if err != nil {
		d.log.Warn("a change waits for the disk", "job", p.Job, "error", err)
		return fmt.Errorf("%w: %w", ErrWaits, err)
	}
	d.step("acted")
	if err := d.store.End(ctx, p, why == nil); err != nil {
		return fmt.Errorf("%w: %w", ErrWaits, err)
	}
	return why
}

// act does what p says. why is the reason not to do it at all; err is a disk that
// did not let it, so that p has to wait.
func (d *Disk) act(ctx context.Context, p *store.Plan) (why, err error) {
	at, err := d.open(p.Video)
	if errors.Is(err, ErrVideoGone) {
		if p.Job == store.Delete {
			return nil, nil // gone with its folder
		}
		return ErrVideoGone, nil
	}
	if err != nil {
		return nil, err
	}
	defer at.close()
	switch p.Job {
	case store.Save:
		why, err = d.save(ctx, at, p)
	case store.Retime:
		why, err = d.retime(at, p)
	case store.Delete:
		why, err = d.remove(at, p)
	default:
		why = fmt.Errorf("%w: %q is no job", ErrChanged, p.Job)
	}
	if err != nil {
		return nil, err
	}
	if err := at.Remove(stageOf(p)); err != nil {
		return nil, plain(err)
	}
	return why, nil
}

func (d *Disk) save(ctx context.Context, at *place, p *store.Plan) (why, err error) {
	name := filepath.Base(p.Path)
	now, err := at.holds(name, p.After.SHA256)
	if err != nil {
		return nil, err
	}
	if now != this {
		mode, why, err := d.still(ctx, at, p)
		if why != nil || err != nil {
			return why, err
		}
		if why, err := d.publish(at, p, name, mode); why != nil || err != nil {
			return why, err
		}
	}
	d.step("published")
	for _, m := range p.Removes {
		if m.Path != p.Path {
			if err := at.removeOnly(m); err != nil {
				return nil, err
			}
			d.step("removed")
		}
	}
	return nil, nil
}

// still asks once more whether the video is the one the subtitle was chosen for.
func (d *Disk) still(ctx context.Context, at *place, p *store.Plan) (mode fs.FileMode, why, err error) {
	v, mode, err := at.version(p.Video)
	switch {
	case errors.Is(err, ErrVideoGone):
		return 0, ErrVideoGone, nil
	case err != nil:
		return 0, nil, err
	case !v.Same(p.After.Version):
		return 0, ErrOtherVideo, nil
	}
	switch err := d.store.StillHeld(ctx, p); {
	case err == nil:
		return mode, nil, nil
	case errors.Is(err, store.ErrClash), errors.Is(err, store.ErrOtherEpisode):
		return 0, err, nil
	default: // also a video that no source lists now, as after an update: it waits until one does
		return 0, nil, err
	}
}

// publish puts the text under name, which must be free, or hold the file that p
// replaces.
func (d *Disk) publish(at *place, p *store.Plan, name string, mode fs.FileMode) (why, wait error) {
	stage := stageOf(p)
	// Whoever may read the video may read its subtitle.
	if err := at.Write(stage, p.Text, mode&0o666|0o600); err != nil {
		return nil, plain(err)
	}
	d.step("staged")
	for _, m := range p.Removes {
		if m.Path != p.Path {
			continue
		}
		now, err := at.holds(name, m.SHA256)
		if err != nil {
			return nil, err
		}
		if now == this { // in one step, so that there is always one of the two
			if err := at.root.Rename(stage, name); err != nil {
				return nil, plain(err)
			}
			return nil, plain(at.Sync())
		}
	}
	err := at.moveInto(stage, name)
	if errors.Is(err, fs.ErrExist) {
		return ErrTaken, nil
	}
	if err != nil {
		return nil, plain(err)
	}
	return nil, plain(at.Sync())
}

// retime replaces the file while it still holds what the caller saw.
func (d *Disk) retime(at *place, p *store.Plan) (why, wait error) {
	name := filepath.Base(p.Path)
	switch now, err := at.holds(name, p.After.SHA256); {
	case err != nil:
		return nil, err
	case now == this:
		return nil, nil
	}
	switch now, err := at.holds(name, p.SHA256); {
	case err != nil:
		return nil, err
	case now != this:
		return ErrChanged, nil
	}
	info, err := at.root.Stat(name)
	if err != nil {
		return nil, plain(err)
	}
	if err := at.Write(name, p.Text, info.Mode().Perm()); err != nil {
		return nil, plain(err)
	}
	d.step("published")
	return nil, nil
}

func (d *Disk) remove(at *place, p *store.Plan) (why, err error) {
	switch now, err := at.holds(filepath.Base(p.Path), p.SHA256); {
	case err != nil:
		return nil, err
	case now == nothing:
		return nil, nil
	case now == another:
		return ErrChanged, nil
	}
	if err := at.Remove(filepath.Base(p.Path)); err != nil {
		return nil, plain(err)
	}
	d.step("removed")
	return nil, nil
}

// removeOnly removes the file of m while it holds what m says; another stays.
func (p *place) removeOnly(m store.Must) error {
	name := filepath.Base(m.Path)
	now, err := p.holds(name, m.SHA256)
	if err != nil || now != this {
		return err
	}
	return plain(p.Remove(name))
}

// moveInto renames from to to and never replaces a file. Some network disks know
// no such rename: there a hard link does the same, and where that is missing too,
// a look and a plain rename.
func (p *place) moveInto(from, to string) error {
	dir, err := p.root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	fd := int(dir.Fd())
	err = unix.Renameat2(fd, from, fd, to, unix.RENAME_NOREPLACE)
	if !lacks(err, syscall.EINVAL, syscall.ENOSYS, syscall.EOPNOTSUPP) {
		return err
	}
	err = p.root.Link(from, to)
	if err == nil {
		return p.root.Remove(from)
	}
	if !lacks(err, syscall.EPERM, syscall.EOPNOTSUPP, syscall.EXDEV, syscall.ENOSYS) {
		return err
	}
	if _, err := p.root.Lstat(to); err == nil {
		return os.ErrExist
	} else if !missing(err) {
		return err
	}
	return p.root.Rename(from, to)
}

func lacks(err error, codes ...syscall.Errno) bool {
	for _, c := range codes {
		if errors.Is(err, c) {
			return true
		}
	}
	return false
}
