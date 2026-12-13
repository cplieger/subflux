package settings

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/filesafe"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"go.yaml.in/yaml/v4"
)

const (
	msgChangedOnDisk = "config.yaml changed on disk; restart to load it"
	msgUnreadAtStart = "config.yaml could not be read when settings loaded; fix it by hand and restart"
	msgTooLarge      = "config.yaml would be larger than 1 MiB"
)

// fileState is the file as one read found it: absent, or present holding
// data. A read that failed knows neither.
type fileState struct {
	data    []byte
	present bool
	known   bool
}

func (f fileState) same(g fileState) bool {
	return f.known && g.known && f.present == g.present && bytes.Equal(f.data, g.data)
}

// writeFile is the one write seam: Save's persist and its restore both call it.
var writeFile = func(ctx context.Context, path string, data []byte) error {
	_, err := filesafe.WriteFile(ctx, path, data, filesafe.WithMode(0o600), filesafe.WithMaxBytes(maxFileBytes))
	return err
}

// Save replaces the file with doc, a whole document as Document answers it,
// each unchanged scalar taken from the stored file, and makes it live. base
// is the Revision the document was read at; another is ErrConflict, checked
// first. A document that does not parse, a check or activation that refuses
// it (a *formschema.RefusedError), or a file changed on disk since this service
// last read or wrote it answers the live snapshot and field errors, the file
// unchanged. Write and activate run to the end whatever ctx does, and only
// Shutdown cancels them; another activate error answers ErrActivation.
func (s *Service) Save(ctx context.Context, doc *yaml.Node, base string) (Snapshot, []formschema.FieldError, error) {
	if err := s.lock(ctx); err != nil {
		return s.Snapshot(), nil, err
	}
	defer s.unlock()
	cur := s.Snapshot()
	if base != cur.Revision() {
		return cur, nil, ErrConflict
	}
	merged, errs := mergeDocument(cur.p.doc, doc)
	if len(errs) > 0 {
		return cur, errs, nil
	}
	data, err := encode(merged)
	if err != nil {
		return cur, nil, err
	}
	if len(data) > maxFileBytes {
		return cur, rootError(msgTooLarge), nil
	}
	if err := ctx.Err(); err != nil {
		return cur, nil, err
	}
	if baseline := readFile(s.path); !baseline.same(s.seen) {
		if !s.seen.known {
			return cur, rootError(msgUnreadAtStart), nil
		}
		return cur, rootError(msgChangedOnDisk), nil
	}
	next := fromBytes(data, s.r)
	active, errs := s.prepare(ctx, cur, next)
	if len(errs) > 0 {
		return cur, errs, nil
	}
	return s.commit(ctx, cur, next, &active)
}

// prepare refuses next, the merged document's snapshot, for its own field
// errors, a change to a BootOnly field, a trusted proxy entry
// proxyRefusals refuses when the save changes server.trusted_proxies, then
// the save check's answer; from Failed or unconfigured the check's prev is
// the zero Active. An unchanged list is let through whatever it holds: a
// refused entry already stored trusts no proxy and stays reported by the
// trusted_proxies_refused condition, so a save of another field, the
// enable-password-login recovery included, is not blocked by it.
func (s *Service) prepare(ctx context.Context, cur, next Snapshot) (Active, []formschema.FieldError) {
	if errs, failed := next.Failure(); failed {
		return Active{}, errs
	}
	active, _ := next.Active()
	if errs := bootOnlyChanges(cur.p.doc, next.p.doc); len(errs) > 0 {
		return Active{}, errs
	}
	if stored, ok := cur.Server(); !ok || !slices.Equal(stored.TrustedProxies(), active.Server.TrustedProxies()) {
		if errs := proxyRefusals(ctx, active.Server.TrustedProxies()); len(errs) > 0 {
			return Active{}, errs
		}
	}
	if s.check != nil {
		prev, ok := cur.Active()
		if !ok {
			prev = Active{}
		}
		if errs := s.check(ctx, prev, active); len(errs) > 0 {
			return Active{}, errs
		}
	}
	return active, nil
}

// commit writes next's file, activates it and makes it live, on a context
// only Shutdown cancels: a disconnect then cannot leave the file and the live
// settings apart.
func (s *Service) commit(ctx context.Context, cur, next Snapshot, active *Active) (Snapshot, []formschema.FieldError, error) {
	sctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(s.stop, cancel)()
	if err := writeFile(sctx, s.path, next.p.file.data); err != nil {
		return cur, nil, errtext.Errorf("could not write config.yaml: %w", err)
	}
	if s.activate != nil {
		if err := s.activate(sctx, *active); err != nil {
			s.restore()
			if refused, ok := errors.AsType[*formschema.RefusedError](err); ok {
				slog.Warn("the save was refused on activation; config.yaml is restored", "path", s.path, "fields", fieldText(refused.Fields))
				return cur, refused.Fields, nil
			}
			return cur, nil, errtext.Errorf("%w: %w", ErrActivation, err)
		}
	}
	s.seen = next.p.file
	s.cur.Store(next.p)
	s.diverged.Store(false)
	s.signal()
	return next, nil, nil
}

// restore puts back s.seen, the file before the write, taking no context so a
// cancelled Save still restores: the bytes rewritten, or the file removed and
// its directory synced. When that fails the file holds settings that are not
// live: the re-read file becomes the baseline, so the next Save is not
// refused as a hand edit, and Diverged reports it.
func (s *Service) restore() {
	var err error
	if s.seen.present {
		err = writeFile(context.Background(), s.path, s.seen.data)
	} else {
		err = removeFile(s.path)
	}
	if err == nil {
		return
	}
	slog.Error("config.yaml could not be restored after a failed save; it holds settings that are not live", "error", errtext.Line(err), "error_type", errtext.Type(err))
	s.seen = readFile(s.path)
	s.diverged.Store(true)
	s.signal()
}

func removeFile(path string) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if rerr := filesafe.RemoveFileInRoot(root, filepath.Base(path)); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		return rerr
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync()
}

// readFile reads the file as Save's baseline.
func readFile(path string) fileState {
	data, err := filesafe.ReadBounded(context.Background(), path, maxFileBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fileState{known: true}
	case err != nil:
		return fileState{}
	}
	return fileState{data: data, present: true, known: true}
}

// storedSection is an expanded copy of the stored document's first section
// named name, nil when it has none; a name left unresolved stays as written.
func storedSection(doc *yaml.Node, name string) *yaml.Node {
	if doc == nil {
		return nil
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if k, ok := sectionName(doc.Content[i]); ok && k == name {
			v := deepCopy(doc.Content[i+1])
			_ = expand(v, name)
			return v
		}
	}
	return nil
}

func rootError(msg string) []formschema.FieldError {
	return []formschema.FieldError{{Code: errcode.FieldMalformed, Message: msg}}
}

// encode is n as file text, two-space indented and never line-wrapped.
// WithV3Defaults keeps v3's sequence indent and quoting; its 80-column wrap
// would fold a long value on every Save. It dumps a copy: v4's Dump clears the
// inferable tags of the tree it is given (internal/libyaml/desolver.go).
func encode(n *yaml.Node) ([]byte, error) {
	var b bytes.Buffer
	d, err := yaml.NewDumper(&b, yaml.WithV3Defaults(), yaml.WithIndent(2), yaml.WithLineWidth(-1))
	if err != nil {
		return nil, errtext.Errorf("could not encode the settings document: %w", err)
	}
	if err := d.Dump(deepCopy(n)); err != nil {
		return nil, errtext.Errorf("could not encode the settings document: %w", err)
	}
	if err := d.Close(); err != nil {
		return nil, errtext.Errorf("could not encode the settings document: %w", err)
	}
	return b.Bytes(), nil
}

// reread is n as a file holding it would read back, its tags resolved from
// the text, so expansion and the owners' parsers see what a Save would load.
func reread(n *yaml.Node) (*yaml.Node, error) {
	data, err := encode(n)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, errtext.Errorf("could not reread the settings document: %w", err)
	}
	return doc.Content[0], nil
}
