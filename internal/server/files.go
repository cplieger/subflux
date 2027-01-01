package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirespec"
)

func (s *server) files() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("files.get", s.getFile),
		httpwire.BindProducer("files.content", s.fileContent),
		httpwire.Bind("files.timing.save", s.saveTiming),
		httpwire.Bind("files.render", s.render),
		httpwire.Bind("files.delete", s.deleteFile),
		httpwire.Bind("files.delete_many", s.deleteFiles),
		httpwire.Bind("files.never_again", s.neverAgain),
		httpwire.Bind("files.correct_name", s.correctName),
		httpwire.Bind("files.choose", s.chooseFile),
		httpwire.BindProducer("instances.preview", s.preview),
	}
}

// found is the subtitle name beside inst as it is now.
func (s *server) found(ctx context.Context, inst statedb.InstanceID, name wirespec.FileName) (f mediawrite.Found, err error) {
	inv, err := s.Writer.List(ctx, inst, mediawrite.ListOptions{UnmanagedExpect: true})
	if err != nil {
		return f, err
	}
	i := slices.IndexFunc(inv.Files, func(f mediawrite.Found) bool { return f.Name == string(name) })
	if i < 0 && slices.Contains(inv.Writing, string(name)) {
		return f, mediawrite.ErrPathPending
	}
	if i < 0 {
		return f, refused("file_missing", "no subtitle of this name lies beside the video")
	}
	return inv.Files[i], nil
}

// file is found, once it is still the version its caller saw.
func (s *server) file(ctx context.Context, inst statedb.InstanceID, name wirespec.FileName, version wirespec.Version) (mediawrite.Found, error) {
	f, err := s.found(ctx, inst, name)
	switch {
	case err != nil:
		return f, err
	case f.Expect == (mediawrite.Expectation{}):
		return f, refused("file_unreadable", "subflux cannot read this subtitle")
	case wirespec.FileTag(f.Expect) != version:
		return f, mediawrite.ErrExpectation
	}
	return f, nil
}

func (s *server) getFile(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, none, none]) (doc wirespec.FileDoc, err error) {
	f, err := s.found(ctx, c.Params.Instance, c.Params.Name)
	if err != nil {
		return doc, err
	}
	ours, err := s.Store.Files(ctx, c.Params.Instance)
	return known(&f, ours), err
}

// fileContent sends the file as one to save: what is in it comes from a stranger, so no
// browser may show it as a page of subflux.
func (s *server) fileContent(w http.ResponseWriter, r *http.Request, c httpwire.Call[wirespec.FileParams, none, none, none]) error {
	f, err := s.found(r.Context(), c.Params.Instance, c.Params.Name)
	if err == nil && f.Expect == (mediawrite.Expectation{}) {
		err = refused("file_unreadable", "subflux cannot read this subtitle")
	}
	var b []byte
	if err == nil {
		b, err = s.Writer.Bytes(r.Context(), f.File, f.Expect)
	}
	if err != nil {
		return refuse(w, r, err, mediawrite.Owner)
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment; filename="+strconv.QuoteToASCII(f.Name)+"; filename*=UTF-8''"+strings.ReplaceAll(url.QueryEscape(f.Name), "+", "%20"))
	h.Set("Content-Length", strconv.Itoa(len(b)))
	h.Set("X-Content-Type-Options", "nosniff")
	_, err = w.Write(b)
	return err
}

// known is f with what ours, the store's records beside its video, says of it.
func known(f *mediawrite.Found, ours []statedb.FileRecord) wirespec.FileDoc {
	if i := slices.IndexFunc(ours, func(r statedb.FileRecord) bool { return f.Managed && r.Name == f.Name }); i >= 0 {
		return fileDoc(f, &ours[i])
	}
	return fileDoc(f, nil)
}

func (s *server) saveTiming(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, wirespec.TimingRequest, none]) (doc wirespec.FileDoc, err error) {
	tm, err := wirespec.ToTiming(c.Body.Timing)
	if err != nil {
		return doc, err
	}
	f, err := s.file(ctx, c.Params.Instance, c.Params.Name, wirespec.Version(c.IfMatch))
	if err == nil {
		doc, err = s.retime(ctx, f.File, f.Expect, tm, nil, statedb.VideoStamp{})
	}
	return s.again(ctx, c.Params.Instance, c.Params.Name, c.IfMatch, doc, err)
}

// again is doc and err, the answer of a save of the subtitle name under tag, but
// for a save that had landed before: it was sent again after its answer was lost,
// and gets the file as it is now.
func (s *server) again(ctx context.Context, inst statedb.InstanceID, name wirespec.FileName, tag string, doc wirespec.FileDoc, err error) (wirespec.FileDoc, error) {
	attempt := httpwire.Attempt(ctx)
	if attempt == "" || !errors.Is(err, mediawrite.ErrExpectation) {
		return doc, err
	}
	ours, ferr := s.Store.Files(ctx, inst)
	if ferr != nil || !slices.ContainsFunc(ours, func(r statedb.FileRecord) bool {
		return r.Name == string(name) && r.By == statedb.Seen{Tag: tag, Attempt: attempt}
	}) {
		return doc, err
	}
	f, ferr := s.found(ctx, inst, name)
	if ferr != nil {
		return doc, err
	}
	return known(&f, ours), nil
}

func (s *server) retime(ctx context.Context, ref mediawrite.FileRef, e mediawrite.Expectation, tm timing.Timing, o *timing.Outcome, video statedb.VideoStamp) (doc wirespec.FileDoc, err error) {
	rec, err := s.Writer.Retime(ctx, ref, e, tm, o, video)
	if err != nil {
		return doc, err
	}
	s.log().Info("subtitle.file.timed", "instance_id", rec.Inst, "file", rec.Name, "account_id", s.Caller(ctx).Owner)
	if f, err := s.found(ctx, rec.Inst, wirespec.FileName(rec.Name)); err == nil {
		return fileDoc(&f, &rec), nil
	}
	return fileDoc(&mediawrite.Found{ // it is saved, though the folder cannot be read just now
		File: mediawrite.RefOf(rec), Name: rec.Name, Tag: rec.Tag, Flags: rec.Flags, Ordinal: rec.Ordinal, Managed: true,
		Expect: mediawrite.Expectation{Generation: rec.Generation, SHA256: rec.Identity.SHA256},
	}, &rec), nil
}

func (s *server) render(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, wirespec.RenderRequest, none]) (doc wirespec.RenderDoc, err error) {
	tm, err := wirespec.ToTiming(c.Body.Timing)
	if err != nil {
		return doc, err
	}
	f, err := s.file(ctx, c.Params.Instance, c.Params.Name, c.Body.Version)
	if err != nil {
		return doc, err
	}
	now, err := s.Writer.Current(ctx, f.File, f.Expect)
	if err != nil {
		return doc, err
	}
	vtt, err := timing.RenderVTT(now.Cues, tm, time.Duration(c.Body.FromMs)*time.Millisecond)
	return wirespec.RenderDoc{VTT: string(vtt)}, err
}

func (s *server) deleteFile(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, none, none]) (none, error) {
	return none{}, s.remove(ctx, c.Params.Instance, c.Params.Name, wirespec.Version(c.IfMatch))
}

func (s *server) remove(ctx context.Context, inst statedb.InstanceID, name wirespec.FileName, version wirespec.Version) error {
	f, err := s.file(ctx, inst, name, version)
	if err != nil {
		return err
	}
	return s.deleted(ctx, &f, false)
}

// deleted deletes f and says so in the log, with who asked for it.
func (s *server) deleted(ctx context.Context, f *mediawrite.Found, forGood bool) error {
	if err := s.Writer.Delete(ctx, f.File, f.Expect); err != nil {
		return err
	}
	s.log().Info("subtitle.file.deleted", "instance_id", f.File.Inst(), "file", f.Name, "never_again", forGood, "account_id", s.Caller(ctx).Owner)
	return nil
}

// eachOnce refuses a file that a call names twice, since the second would be told that
// the first has changed it.
func eachOnce(items []wirespec.FileAt) error {
	var twice []errcode.Field
	seen := make(map[wirespec.FileRefDoc]bool, len(items))
	for i, f := range items {
		if seen[f.ID] {
			twice = append(twice, errcode.Field{Path: fmt.Sprintf("items[%d].id", i), Code: errcode.FieldDuplicate})
		}
		seen[f.ID] = true
	}
	if len(twice) > 0 {
		return &httpwire.Error{Code: httpwire.CodeInvalidBody, Message: refusedFields, Fields: twice}
	}
	return nil
}

func (s *server) deleteFiles(ctx context.Context, c httpwire.Call[none, none, wirespec.DeleteFilesRequest, none]) (doc wirespec.DeletedFilesDoc, err error) {
	if err := eachOnce(c.Body.Items); err != nil {
		return doc, err
	}
	doc.Items = make([]wirespec.DeletedFileDoc, len(c.Body.Items))
	for i, f := range c.Body.Items {
		doc.Items[i].ID = f.ID
		why := s.remove(ctx, f.ID.InstanceID, f.ID.Name, f.Tag)
		if why == nil {
			continue
		}
		refusal, ok := refusalOf(why, mediawrite.Owner)
		if !ok { // the caller hears of those before it, and the log why
			s.log().Error("subtitle.file.undeleted", "instance_id", f.ID.InstanceID, "file", f.ID.Name, "error", errtext.Line(why), "", errtext.Detail(why))
			refusal = &httpwire.Error{Code: httpwire.CodeInternalError, Message: "subflux could not delete this file; its log says why"}
		}
		doc.Items[i].Error = &wirespec.RefusalDoc{Code: refusal.Code, Message: refusal.Message}
	}
	return doc, nil
}

// neverAgain bars the file's subtitle before it goes, so that no search between the two
// brings it back.
func (s *server) neverAgain(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, none, none]) (none, error) {
	inst := c.Params.Instance
	f, err := s.file(ctx, inst, c.Params.Name, wirespec.Version(c.IfMatch))
	if err != nil {
		return none{}, err
	}
	if err := s.Store.Bar(ctx, inst, f.Name); err != nil {
		return none{}, err
	}
	if err := s.deleted(ctx, &f, true); err != nil {
		return none{}, err
	}
	return none{}, s.Store.EnqueueWork(ctx, []statedb.InstanceID{inst}, statedb.Item)
}

func (s *server) chooseFile(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, wirespec.ChooseFileRequest, none]) (none, error) {
	inst, name, file := c.Params.Instance, string(c.Params.Name), string(c.Body.File)
	if (file == "") != c.Body.None {
		return none{}, &httpwire.Error{Code: httpwire.CodeInvalidBody, Message: "send file or none, and not both", Fields: []errcode.Field{{Path: "file", Code: errcode.FieldUnion}}}
	}
	inv, err := s.Writer.List(ctx, inst, mediawrite.ListOptions{})
	if err != nil {
		return none{}, err
	}
	i := slices.IndexFunc(inv.Unclear, func(u mediawrite.Unclear) bool { return u.Name == name })
	if i < 0 {
		return none{}, refused("file_missing", "subflux knows which file is this subtitle, or has none of this name")
	}
	seen := inv.Unclear[i].Expect
	if wirespec.FileTag(seen) != wirespec.Version(c.IfMatch) {
		return none{}, mediawrite.ErrExpectation
	}
	for j := range inv.Unclear {
		// None of the files is subflux's: then none is another record's of that text either.
		if u := &inv.Unclear[j]; j == i || file == "" && u.Expect.SHA256 == seen.SHA256 {
			if err := s.Writer.Choose(ctx, u.File, u.Expect, file); err != nil {
				return none{}, err
			}
		}
	}
	s.log().Info("subtitle.file.chosen", "instance_id", inst, "file", file, "was", name, "account_id", s.Caller(ctx).Owner)
	return none{}, nil
}

func (s *server) correctName(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, none, none]) (doc wirespec.FileDoc, err error) {
	inst := c.Params.Instance
	f, err := s.file(ctx, inst, c.Params.Name, wirespec.Version(c.IfMatch))
	if err != nil {
		return doc, err
	}
	name, err := s.Writer.Correct(ctx, f.File, f.Expect)
	if err != nil {
		return doc, err
	}
	s.log().Info("subtitle.file.corrected", "instance_id", inst, "file", name, "was", f.Name, "account_id", s.Caller(ctx).Owner)
	if f, err = s.found(ctx, inst, wirespec.FileName(name)); err != nil {
		return doc, err
	}
	if !f.Managed { // the record of a managed one has told it
		err = s.Store.Announce(ctx, inst)
		if err != nil {
			return doc, err
		}
	}
	ours, err := s.Store.Files(ctx, inst)
	return known(&f, ours), err
}
