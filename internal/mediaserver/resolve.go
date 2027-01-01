package mediaserver

import (
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/cplieger/go/core/pathinside"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Folder is one library folder as the server sees it. Library is the
// adapter's own handle for the library holding it, opaque to the core.
type Folder struct {
	Path    ServerText
	Library string
}

// Target is a video as one server sees it, resolved for one call: its server
// path, and every library whose folder contains that path by component, the
// deepest folder first.
type Target struct {
	Path   ServerText
	Owners []Folder
}

// Dir reads subflux's own directories for the second pairing round. It
// must be comparable: the reads in flight are keyed by it.
type Dir interface {
	ReadDir(name string) ([]fs.DirEntry, error)
	Stat(name string) (fs.FileInfo, error)
}

// OSDir is Dir over the local file system.
var OSDir Dir = osDir{}

type osDir struct{}

func (osDir) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(name) }
func (osDir) Stat(name string) (fs.FileInfo, error)      { return os.Stat(name) }

// physical is one server folder path with every library reporting it, and
// number, from 1, its first place in the list the server reported.
type physical struct {
	path   ServerText
	segs   []string
	owners []Folder
	number int
}

// pairing is a unit of subflux's own folders and the server folder it pairs.
type pairing struct {
	unit   string
	folder ServerText
}

// ambiguity is a unit no folder can be chosen for: either folders holds the
// two or more server folders it matches equally, or units holds the
// subflux folders, itself included, that match its one folder equally.
type ambiguity struct {
	unit    string
	folders []ServerText
	units   []string
}

// resolution is one server's path mapping for one call: the configured
// mapper, or the pairing derived from subflux's roots and the server's
// folders.
type resolution struct {
	mapper *mediasource.Mapper
	// unreadable names a folder of subflux's that derivation could not read,
	// and known is false when subflux's roots are not known (no root, or a
	// source in unknown has not answered). Either leaves derivation undecided.
	unreadable string
	unknown    []media.SourceID
	// folders are the valid reported folders, deepest first; dropped counts
	// the reported folders that broke the path rule.
	folders   []physical
	pairs     []pairing
	ambiguous []ambiguity
	// unpaired are the server folders, neither paired nor inside a paired
	// folder, that make the server uncertain.
	unpaired []ServerText
	// empty are the roots the second round found no folder in; unmatched
	// the roots and second-round units no library holds, and with a
	// configured mapping each mapping's local path no library holds inside a
	// partial root, one only some of whose mapped ranges a library holds.
	empty     []string
	unmatched []string
	partial   []string
	dropped   int
	known     bool
}

// lookupKind is what a resolution answers for one local path.
type lookupKind int

const (
	lookupTarget lookupKind = iota
	lookupNotHeld
	lookupRefused
	lookupAmbiguous
	lookupUncertain
	lookupRootsUnknown
)

type lookup struct {
	// err is the mapper's refusal for lookupRefused, nil when the path broke
	// the path rule before any mapping.
	err    error
	amb    ambiguity
	target Target
	kind   lookupKind
}

// resolve maps a server's reported folders against subflux's roots, or
// through mappings when the entry lists any (From the server's path, To the
// local one). It sends no request; dir is read only to derive the pairing.
func resolve(roots []string, unknown []media.SourceID, reported []Folder, dir Dir, mappings []mediasource.PathMapping) *resolution {
	r := &resolution{}
	r.folders, r.dropped = physicals(reported)
	roots = validRoots(roots)
	r.known = len(roots) > 0 && len(unknown) == 0
	r.unknown = slices.Sorted(slices.Values(unknown))
	r.unknown = slices.Compact(r.unknown)
	if len(mappings) > 0 {
		m := mediasource.NewMapper(swapped(mappings))
		r.mapper = &m
		if r.known {
			r.checkMapped(roots, mappings)
		}
		return r
	}
	if r.known {
		r.derive(roots, dir)
	}
	return r
}

// decided reports whether a lookup can answer a target: always with a
// configured mapping, else once derivation ran over known, readable roots.
func (r *resolution) decided() bool {
	return r.mapper != nil || r.known && r.unreadable == ""
}

// uncertain reports whether derivation left a server folder it can't
// account for. A server no unit pairs with at all and with no ambiguity is
// not uncertain: every video is not held, which the caller reports instead.
func (r *resolution) uncertain() bool {
	return len(r.unpaired) > 0 && (len(r.pairs) > 0 || len(r.ambiguous) > 0)
}

// lookup answers the local video path's target. An ambiguous unit's answer
// comes before the server's uncertainty, since it is the more specific. An uncertain
// answer has the target of a video in a pair, which the unknown folder can still prove
// wrong.
func (r *resolution) lookup(local string) lookup {
	if r.mapper != nil {
		mapped, err := r.mapper.Map(local)
		if err != nil {
			return lookup{kind: lookupRefused, err: err}
		}
		return r.held(ServerText(mapped))
	}
	if !mediasource.ValidPath(local) {
		return lookup{kind: lookupRefused}
	}
	if !r.decided() {
		return lookup{kind: lookupRootsUnknown}
	}
	unit, folder, amb := r.deepest(local)
	switch {
	case amb >= 0:
		return lookup{kind: lookupAmbiguous, amb: r.ambiguous[amb]}
	case unit == "" && r.uncertain():
		return lookup{kind: lookupUncertain}
	case unit == "":
		return lookup{kind: lookupNotHeld}
	}
	path := folder
	if rel := strings.TrimPrefix(local, unit); rel != "" {
		path = folder.join(rel)
	}
	if !path.valid() {
		return lookup{kind: lookupRefused}
	}
	l := r.held(path)
	if r.uncertain() {
		l.kind = lookupUncertain
	}
	return l
}

// deepest answers the deepest paired unit containing local with its folder,
// and the index of an ambiguous unit deeper still, -1 when none is.
func (r *resolution) deepest(local string) (unit string, folder ServerText, amb int) {
	amb = -1
	for _, p := range r.pairs {
		if pathinside.Root(p.unit).Contains(local) && len(p.unit) > len(unit) {
			unit, folder = p.unit, p.folder
		}
	}
	for i, a := range r.ambiguous {
		if pathinside.Root(a.unit).Contains(local) && len(a.unit) > len(unit) {
			unit, amb = a.unit, i
		}
	}
	return unit, folder, amb
}

// held answers the server path's owners, not held when no folder contains it.
func (r *resolution) held(path ServerText) lookup {
	var owners []Folder
	for _, f := range r.folders {
		if f.path.holds(path) {
			owners = append(owners, f.owners...)
		}
	}
	if len(owners) == 0 {
		return lookup{kind: lookupNotHeld}
	}
	return lookup{kind: lookupTarget, target: Target{Path: path, Owners: owners}}
}

// checkMapped records, for each root, every range the mapping gives it: the
// root, and each mapping's local path inside it. A range is a pair with its
// server path when a folder holds some of it that no range inside it takes.
// A root none of whose ranges pairs is unmatched; one only some of whose
// ranges pair is partial, each of its lone inner ranges unmatched.
func (r *resolution) checkMapped(roots []string, mappings []mediasource.PathMapping) {
	for _, root := range roots {
		ranges := []string{root}
		for _, m := range mappings {
			if m.To != root && pathinside.Root(root).Contains(m.To) {
				ranges = append(ranges, m.To)
			}
		}
		slices.Sort(ranges[1:])
		var lone []string
		for _, rg := range ranges {
			if server, ok := r.served(rg, ranges); ok {
				r.pairs = append(r.pairs, pairing{unit: rg, folder: server})
			} else {
				lone = append(lone, rg)
			}
		}
		switch {
		case len(lone) == len(ranges):
			r.unmatched = append(r.unmatched, root)
		case len(lone) > 0:
			r.partial = append(r.partial, root)
			r.unmatched = append(r.unmatched, slices.DeleteFunc(lone, func(rg string) bool { return rg == root })...)
		}
	}
}

// served answers the server path of rg, one of ranges, and whether a folder
// holds some of rg that no range inside rg takes: a folder containing that
// path, or one inside it whose local path no deeper range contains.
func (r *resolution) served(rg string, ranges []string) (ServerText, bool) {
	mapped, err := r.mapper.Map(rg)
	if err != nil {
		return "", false
	}
	server := ServerText(mapped)
	deeper := func(local ServerText) bool {
		return slices.ContainsFunc(ranges, func(in string) bool { return in != rg && pathinside.Root(rg).Contains(in) && local.inside(in) })
	}
	for _, f := range r.folders {
		if f.path.holds(server) {
			return server, true
		}
		if rel, ok := f.path.below(server); ok && !deeper(rel.under(rg)) {
			return server, true
		}
	}
	return server, false
}

// derive pairs the roots with the folders in two rounds: the roots against
// every folder, then the subdirectories of each root round 1 left unpaired
// and not ambiguous against the folders round 1 left the same, so a
// subdirectory never contests a root's pair.
func (r *resolution) derive(roots []string, dir Dir) {
	one := pairRound(roots, r.folders, indices(len(r.folders)), nil)
	expand := slices.DeleteFunc(slices.Clone(roots), one.settled)
	left := slices.DeleteFunc(indices(len(r.folders)), one.taken)
	two, children := round{}, map[string][]string{}
	// A round-2 unit can pair or contest only a folder round 1 left, so with
	// none left the roots are not read and an unreadable one stops nothing.
	if len(expand) > 0 && (len(left) > 0 || len(one.contested) > 0) {
		units, ok := r.expand(roots, expand, dir, children)
		if !ok {
			return
		}
		two = pairRound(units, r.folders, left, one.contested)
	}
	pairs := slices.SortedFunc(slices.Values(slices.Concat(one.pairs, two.pairs)), func(a, b pairing) int { return cmp.Compare(a.unit, b.unit) })
	r.ambiguous = slices.SortedFunc(slices.Values(slices.Concat(one.ambiguous, two.ambiguous)), func(a, b ambiguity) int { return cmp.Compare(a.unit, b.unit) })
	for _, root := range expand {
		lone := slices.DeleteFunc(slices.Clone(children[root]), two.settled)
		if len(lone) == len(children[root]) {
			r.unmatched = append(r.unmatched, root)
		} else {
			r.unmatched = append(r.unmatched, lone...)
		}
	}
	for _, f := range r.folders {
		ok, unreadable := accounted(pairs, roots, f.path, dir)
		if unreadable != "" {
			r.unreadable = unreadable
			return
		}
		if !ok {
			r.unpaired = append(r.unpaired, f.path)
		}
	}
	r.pairs = pairs
	slices.Sort(r.unpaired)
}

// accounted reports whether a pair accounts for the server folder: its own
// pair's, or one nested in a paired folder whose place under that pair's
// unit is a directory of subflux's holding an entry and none of its roots.
// An empty directory there may be the mount point another root left in the
// paired share, and one that is a root is that root relocated, so only
// path_mappings can say which. unreadable is the folder of subflux's that
// could not be read, never a path built from the server's folder.
func accounted(pairs []pairing, roots []string, folder ServerText, dir Dir) (ok bool, unreadable string) {
	var deepest *pairing
	for i := range pairs {
		p := &pairs[i]
		if p.folder == folder {
			return true, ""
		}
		if p.folder.holds(folder) && (deepest == nil || len(p.folder) > len(deepest.folder)) {
			deepest = p
		}
	}
	if deepest == nil {
		return false, ""
	}
	rel, _ := folder.below(deepest.folder)
	local := rel.under(deepest.unit)
	fi, err := dir.Stat(local.Unredacted())
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR), errors.Is(err, syscall.ENAMETOOLONG):
		return false, ""
	case err != nil:
		return false, deepest.unit
	case !fi.IsDir():
		return false, ""
	}
	return ownContent(dir, local, fi, roots, deepest.unit)
}

// ownContent reports whether the directory local, whose Stat is fi, holds
// an entry and is none of subflux's roots; unreadable is unit or the root
// that could not be read.
func ownContent(dir Dir, local ServerText, fi fs.FileInfo, roots []string, unit string) (ok bool, unreadable string) {
	entries, err := dir.ReadDir(local.Unredacted())
	if err != nil {
		return false, unit
	}
	if !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return !strings.HasPrefix(e.Name(), ".") }) {
		return false, ""
	}
	for _, root := range roots {
		ri, err := dir.Stat(root)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return false, root
		}
		if os.SameFile(fi, ri) {
			return false, ""
		}
	}
	return true, ""
}

// expand reads each root in expand for the second round's units, recording
// each root's units in children and the roots that held none; a unit that is
// itself a root is left to round 1. False when a root could not be read.
func (r *resolution) expand(roots, expand []string, dir Dir, children map[string][]string) ([]string, bool) {
	seen := map[string]bool{}
	for _, root := range roots {
		seen[root] = true
	}
	var units []string
	for _, root := range expand {
		subs, err := subdirs(dir, root)
		if err != nil {
			r.unreadable = root
			return nil, false
		}
		for _, s := range subs {
			if !seen[s] {
				seen[s] = true
				units = append(units, s)
				children[root] = append(children[root], s)
			}
		}
		if len(children[root]) == 0 {
			r.empty = append(r.empty, root)
		}
	}
	slices.Sort(units)
	return units, true
}

// round is one pairing round's outcome.
type round struct {
	// contested maps each folder index left unpaired by a tie to the units
	// in that tie.
	contested map[int][]string
	byUnit    map[string]bool // units paired or ambiguous
	byFolder  map[int]bool    // folders paired or contested
	pairs     []pairing
	ambiguous []ambiguity
}

func (o *round) settled(unit string) bool { return o.byUnit[unit] }
func (o *round) taken(folder int) bool    { return o.byFolder[folder] }

func (o *round) add(a ambiguity) {
	o.ambiguous = append(o.ambiguous, a)
	o.byUnit[a.unit] = true
}

// pairer runs one round over its units and folders; earlier holds the
// folders an earlier round contested.
type pairer struct {
	earlier    map[int][]string
	folderBest map[int][]int
	round
	units   []string
	folders []physical
}

// pairRound pairs each unit and candidate folder that are each other's
// unique best, with a score above 0. A tie on either side is ambiguous, and
// a unit whose best is a folder an earlier round contested is ambiguous too.
func pairRound(units []string, folders []physical, candidates []int, earlier map[int][]string) round {
	p := &pairer{
		contested:  map[int][]string{},
		byUnit:     map[string]bool{},
		byFolder:   map[int]bool{},
		earlier:    earlier,
		folderBest: map[int][]int{},
		units:      units,
		folders:    folders,
	}
	usegs := make([][]string, len(units))
	for i, u := range units {
		usegs[i] = segments(u)
	}
	pool := slices.Sorted(slices.Values(slices.Concat(candidates, slices.Collect(maps.Keys(earlier)))))
	for _, f := range candidates {
		p.folderBest[f] = bestOf(len(units), func(u int) int { return score(usegs[u], folders[f].segs) })
	}
	for u := range units {
		best := bestOf(len(pool), func(j int) int { return score(usegs[u], folders[pool[j]].segs) })
		for i, j := range best {
			best[i] = pool[j]
		}
		p.place(u, best)
	}
	for _, f := range candidates {
		if fb := p.folderBest[f]; len(fb) > 1 {
			p.contested[f] = append(p.contested[f], p.names(fb)...)
		}
	}
	for f, us := range p.contested {
		if p.byFolder[f] {
			delete(p.contested, f)
			continue
		}
		slices.Sort(us)
		p.contested[f] = slices.Compact(us)
		p.byFolder[f] = true
	}
	return p.round
}

// place settles unit u against its best folders.
func (p *pairer) place(u int, best []int) {
	name := p.units[u]
	if i := slices.IndexFunc(best, func(f int) bool { _, ok := p.earlier[f]; return ok }); i >= 0 {
		f := best[i]
		ties := slices.Sorted(slices.Values(append(slices.Clone(p.earlier[f]), name)))
		p.add(ambiguity{unit: name, folders: []ServerText{p.folders[f].path}, units: ties})
		return
	}
	switch {
	case len(best) > 1:
		paths := make([]ServerText, len(best))
		for i, f := range best {
			paths[i] = p.folders[f].path
			p.contested[f] = append(p.contested[f], name)
		}
		p.add(ambiguity{unit: name, folders: paths})
	case len(best) == 1:
		f := best[0]
		switch fb := p.folderBest[f]; {
		case len(fb) == 1 && fb[0] == u:
			p.pairs = append(p.pairs, pairing{unit: name, folder: p.folders[f].path})
			p.byFolder[f] = true
			p.byUnit[name] = true
		case len(fb) > 1 && slices.Contains(fb, u):
			p.add(ambiguity{unit: name, folders: []ServerText{p.folders[f].path}, units: p.names(fb)})
		}
	}
}

func (p *pairer) names(us []int) []string {
	out := make([]string, len(us))
	for i, u := range us {
		out[i] = p.units[u]
	}
	return out
}

// bestOf answers the indices below n sharing the top score, when it is above 0.
func bestOf(n int, scoreOf func(int) int) []int {
	top := 0
	var at []int
	for i := range n {
		s := scoreOf(i)
		if s > top {
			top, at = s, at[:0]
		}
		if s == top && s > 0 {
			at = append(at, i)
		}
	}
	return at
}

func indices(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// subdirs answers root's immediate subdirectories, a symbolic link resolved
// by Stat counting as its own path, and names starting with "." skipped. A
// root that is absent or not a directory has none; any other read failure is
// returned, since the subdirectories it hides could change the pairing.
func subdirs(dir Dir, root string) ([]string, error) {
	entries, err := dir.ReadDir(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if fi, serr := dir.Stat(root); serr == nil && !fi.IsDir() {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(root, e.Name())
		ok, err := isDir(dir, p, e)
		if err != nil {
			return nil, err
		}
		if ok && mediasource.ValidPath(p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// isDir reports whether entry e at p is a directory, following a symbolic
// link; a dangling link is not one.
func isDir(dir Dir, p string, e fs.DirEntry) (bool, error) {
	if e.Type()&fs.ModeSymlink == 0 {
		return e.IsDir(), nil
	}
	fi, err := dir.Stat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	return fi.IsDir(), nil
}

// physicals groups the reported folders by path, dropping any that breaks
// the path rule, and orders them deepest first.
func physicals(reported []Folder) (out []physical, dropped int) {
	at := map[ServerText]int{}
	for n, f := range reported {
		if !f.Path.valid() {
			dropped++
			continue
		}
		i, ok := at[f.Path]
		if !ok {
			i = len(out)
			at[f.Path] = i
			out = append(out, physical{path: f.Path, segs: f.Path.segments(), number: n + 1})
		}
		if !slices.Contains(out[i].owners, f) {
			out[i].owners = append(out[i].owners, f)
		}
	}
	slices.SortStableFunc(out, func(a, b physical) int {
		return cmp.Or(cmp.Compare(len(b.segs), len(a.segs)), cmp.Compare(a.path, b.path))
	})
	return out, dropped
}

// numbers answers each server folder's number in the reported list.
func (r *resolution) numbers(paths []ServerText) []int {
	out := make([]int, 0, len(paths))
	for _, p := range paths {
		if i := slices.IndexFunc(r.folders, func(f physical) bool { return f.path == p }); i >= 0 {
			out = append(out, r.folders[i].number)
		}
	}
	slices.Sort(out)
	return out
}

// validRoots answers the roots meeting the path rule, sorted, once each.
func validRoots(roots []string) []string {
	out := slices.DeleteFunc(slices.Clone(roots), func(p string) bool { return !mediasource.ValidPath(p) })
	slices.Sort(out)
	return slices.Compact(out)
}

// segments splits a clean absolute path into its names; "/" has none.
func segments(p string) []string {
	if p == "/" {
		return nil
	}
	return strings.Split(p[1:], "/")
}

// score is the number of trailing segments a and b share, so a repeated
// name earlier in either path never counts.
func score(a, b []string) int {
	n := 0
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	return n
}

// MappingReport is a passing connection test's account of the path
// mapping: each of subflux's roots (or second-round units, or mapped
// ranges) with the server folder it is, the ones no library holds, the
// roots a library holds only in part, and why the mapping wasn't checked
// when Known is false. A server folder is redacted of the entry's secrets
// and bounded, since the server reported it.
type MappingReport struct {
	Server     string
	Unreadable string
	Pairs      []Pair
	Unmatched  []string
	Partial    []string
	Unanswered []media.SourceID
	Known      bool
}

// Pair is one of subflux's folders and the server folder it is.
type Pair struct{ Local, Server string }

func (r *resolution) report(server string, secrets []string) MappingReport {
	rep := MappingReport{Server: server, Unreadable: r.unreadable, Unanswered: r.unknown, Known: r.known && r.unreadable == ""}
	for _, p := range r.pairs {
		rep.Pairs = append(rep.Pairs, Pair{Local: p.unit, Server: bound(p.folder.Unredacted(), secrets)})
	}
	rep.Unmatched = slices.Clone(r.unmatched)
	rep.Partial = slices.Clone(r.partial)
	return rep
}

// Text is the connection test's line for the report.
func (r *MappingReport) Text() string {
	switch {
	case r.Unreadable != "":
		return "Connected. subflux cannot read its folder " + r.Unreadable + ", so the mapping is not checked."
	case !r.Known && len(r.Unanswered) == 1:
		return "Connected. subflux does not know all its own folders yet (" + string(r.Unanswered[0]) + " has not answered), so the mapping is not checked."
	case !r.Known && len(r.Unanswered) > 1:
		ids := make([]string, len(r.Unanswered))
		for i, id := range r.Unanswered {
			ids[i] = string(id)
		}
		return "Connected. subflux does not know all its own folders yet (" + and(ids) + " have not answered), so the mapping is not checked."
	case !r.Known:
		return "Connected. subflux does not know its own folders yet, because no media source reports a folder, so the mapping is not checked."
	}
	pairs := make([]string, len(r.Pairs))
	for i, p := range r.Pairs {
		pairs[i] = "subflux's " + p.Local + " is " + r.Server + "'s " + p.Server
	}
	text := "Connected. " + strings.Join(pairs, "; ") + "."
	if len(r.Partial) > 0 {
		text += " Only part of these folders matches a library on " + r.Server + ": " + strings.Join(r.Partial, ", ") + "."
	}
	if len(r.Unmatched) > 0 {
		text += " These folders match no library on " + r.Server + ": " + strings.Join(r.Unmatched, ", ") + ". Set path_mappings if the server holds them."
	}
	return text
}
