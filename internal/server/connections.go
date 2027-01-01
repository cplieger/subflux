package server

import (
	"context"
	"errors"
	"net/url"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/storewire"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/wirespec"
)

// refusedFields is the message of an answer whose fields say what is wrong.
const refusedFields = "some values cannot be used"

// connections are the calls that set up the sources and the media servers.
func (s *server) connections() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("sources.get", s.getSource),
		httpwire.Bind("sources.create", s.addSource),
		httpwire.Bind("sources.save", s.saveSource),
		httpwire.Bind("sources.delete", s.deleteSource),
		httpwire.Bind("sources.test", s.testSource),
		httpwire.Bind("media_servers.get", s.getServer),
		httpwire.Bind("media_servers.create", s.addServer),
		httpwire.Bind("media_servers.save", s.saveServer),
		httpwire.Bind("media_servers.delete", s.deleteServer),
		httpwire.Bind("media_servers.test", s.testServer),
	}
}

func errServerUnknown() error { return refused("media_server_unknown", "no media server has this id") }

// connectionRefusal words a refusal of the store; unknown is the one for what is
// not there.
func connectionRefusal(err, unknown error) error {
	fields, wrong := errors.AsType[errcode.FieldErrors](err)
	switch {
	case err == nil:
		return nil
	case wrong:
		return &httpwire.Error{Code: httpwire.CodeInvalidBody, Message: refusedFields, Fields: fields}
	case errors.Is(err, statedb.ErrNoConnection):
		return unknown
	case errors.Is(err, statedb.ErrStaleConnection):
		return refused(httpwire.CodeStaleVersion, "somebody else saved it in the meantime")
	case errors.Is(err, statedb.ErrConnectionsFull):
		return refused("connections_full", "there are as many as there can be")
	}
	return err
}

// change runs do as the one save of a call.
func (s *server) change(ctx context.Context, what string, unknown error, do func(context.Context, *sqlitestore.Tx) error) error {
	return connectionRefusal(s.Store.Change(ctx, what, do), unknown)
}

// seenBy is what the caller of a save has seen.
func seenBy(ctx context.Context, tag string) statedb.Seen {
	return statedb.Seen{Tag: tag, Attempt: httpwire.Attempt(ctx)}
}

func mappings(ms wirespec.PathMappings) []mediasource.PathMapping {
	return each(ms, func(m *wirespec.PathMappingDoc) mediasource.PathMapping {
		return mediasource.PathMapping{From: string(m.From), To: string(m.To)}
	})
}

func mappingDocs(ms []mediasource.PathMapping) wirespec.PathMappings {
	return each(ms, func(m *mediasource.PathMapping) wirespec.PathMappingDoc {
		return wirespec.PathMappingDoc{From: wirespec.FolderPath(m.From), To: wirespec.FolderPath(m.To)}
	})
}

func sourceConfig(id media.SourceID, key masked.Secret, w *wirespec.SourceSettings) *mediasource.Config {
	c := &mediasource.Config{
		ID: id, APIKey: key, Type: string(w.Type), URL: string(w.URL), PublicURL: string(w.PublicURL), PathMappings: mappings(w.PathMappings), Enabled: w.Enabled,
	}
	if w.ExcludeTags != nil {
		c.ExcludeTags = each(*w.ExcludeTags, func(l *wirespec.TagLabel) string { return string(*l) })
	}
	return c
}

func sourceSettings(r *statedb.SourceRow, only int) wirespec.SourceSettingsDoc {
	d := wirespec.SourceSettingsDoc{
		ID: r.ID, Tag: r.Tag, APIKey: wirespec.KeyState(r.Key), OnlyHere: wirespec.Count(only),
		Type: wirespec.SourceType(r.Type), URL: wirespec.URL(r.URL), PublicURL: wirespec.URL(r.PublicURL), PathMappings: mappingDocs(r.PathMappings), Enabled: r.Enabled,
	}
	if r.ExcludeTags != nil {
		tags := wirespec.TagLabels(each(r.ExcludeTags, func(l *string) wirespec.TagLabel { return wirespec.TagLabel(*l) }))
		d.ExcludeTags = &tags
	}
	if !r.ReadWhole.IsZero() {
		d.ReadWholeAt = &r.ReadWhole
	}
	return d
}

// added answers what now lies under path and its id.
func added(path, id, tag string) httpwire.Status[wirespec.AddedDoc] {
	return httpwire.Status[wirespec.AddedDoc]{Body: wirespec.AddedDoc{ID: id, Tag: tag}, Location: wirespec.Prefix + path + id}
}

func (s *server) getSource(ctx context.Context, c httpwire.Call[wirespec.SourceParams, none, none, none]) (wirespec.SourceSettingsDoc, error) {
	r, only, err := s.Store.Source(ctx, c.Params.Source)
	if err != nil {
		return wirespec.SourceSettingsDoc{}, connectionRefusal(err, errSourceUnknown())
	}
	return sourceSettings(&r, only), nil
}

func (s *server) addSource(ctx context.Context, c httpwire.Call[none, none, wirespec.SourceAddRequest, none]) (doc httpwire.Status[wirespec.AddedDoc], err error) {
	cfg := sourceConfig(c.Body.ID, c.Body.APIKey.Secret, &c.Body.SourceSettings)
	if wrong := cfg.Check(s.SourceKinds); len(wrong) > 0 {
		return doc, connectionRefusal(wrong, nil)
	}
	err = s.change(ctx, "add a source", nil, func(ctx context.Context, tx *sqlitestore.Tx) error {
		r, aerr := s.Store.AddSource(ctx, tx, cfg)
		if aerr != nil {
			return aerr
		}
		doc = added("/sources/", string(r.ID), r.Tag)
		return storewire.Keep(ctx, tx, doc, nil)
	})
	return doc, err
}

func (s *server) saveSource(ctx context.Context, c httpwire.Call[wirespec.SourceParams, none, wirespec.SourceSaveRequest, none]) (doc wirespec.SourceSettingsDoc, err error) {
	cfg := sourceConfig(c.Params.Source, c.Body.APIKey.Secret, &c.Body.SourceSettings)
	if wrong := cfg.Check(s.SourceKinds); len(wrong) > 0 {
		return doc, connectionRefusal(wrong, nil)
	}
	err = s.moving(ctx, string(cfg.ID), cfg.URL, func(mayMove func() error) error {
		return s.change(ctx, "save a source", errSourceUnknown(), func(ctx context.Context, tx *sqlitestore.Tx) error {
			r, only, serr := s.Store.SaveSource(ctx, tx, seenBy(ctx, c.IfMatch), cfg, mayMove)
			doc = sourceSettings(&r, only)
			return serr
		})
	})
	return doc, err
}

// mayMove lets a stored key go to another address for an owner who has just signed in.
// Everybody else gives the key again, or a program could send it to an address of its own.
func (s *server) mayMove(ctx context.Context) error {
	if !s.Caller(ctx).Heads {
		return errcode.FieldErrors{{Path: "api_key", Code: errcode.FieldRequired}}
	}
	return httpwire.RequirePerson(ctx, wirespec.Retarget)
}

// moving runs save, which asks the function it gets before a stored key goes along to
// address, and writes the move into the log once it is saved.
func (s *server) moving(ctx context.Context, id, address string, save func(mayMove func() error) error) error {
	moves := false
	err := save(func() error {
		err := s.mayMove(ctx)
		moves = err == nil
		return err
	})
	if err == nil && moves {
		s.log().Info("connection.key.moved", "detail", "a stored key goes to another address from now on", "id", id, "address", hostOf(address), "by", s.Who(ctx))
	}
	return err
}

func (s *server) deleteSource(ctx context.Context, c httpwire.Call[wirespec.SourceParams, none, none, none]) (none, error) {
	return none{}, s.change(ctx, "remove a source", errSourceUnknown(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		return s.Store.DeleteSource(ctx, tx, c.Params.Source, seenBy(ctx, c.IfMatch))
	})
}

func (s *server) testSource(ctx context.Context, c httpwire.Call[none, none, wirespec.SourceTestRequest, none]) (doc wirespec.TestDoc, err error) {
	cfg := sourceConfig(c.Body.ID, c.Body.APIKey.Secret, &c.Body.SourceSettings)
	if cfg.APIKey.IsZero() && cfg.ID != "" {
		r, _, serr := s.Store.Source(ctx, cfg.ID)
		if serr != nil {
			return doc, connectionRefusal(serr, errSourceUnknown())
		}
		if cfg.APIKey, err = s.testKey(ctx, r.APIKey, r.URL != cfg.URL); err != nil || cfg.APIKey.IsZero() {
			return unusableKey(), err
		}
	}
	if cfg.ID == "" {
		cfg.ID = "new"
	}
	if wrong := wrongToTest(cfg.Check(s.SourceKinds), cfg.APIKey); len(wrong) > 0 {
		return doc, connectionRefusal(wrong, nil)
	}
	s.testing(ctx, cfg.Type, cfg.URL)
	err = mediasource.ProbeEntry(ctx, s.SourceKinds, s.Outbound, *cfg)
	if failed, ok := errors.AsType[*mediasource.SourceError](err); ok {
		return wirespec.TestDoc{Reason: sourceReason(failed.Cause), Message: mediasource.PublicText(&mediasource.SourceError{Cause: failed.Cause, Detail: failed.Detail}).String()}, nil
	}
	if err == nil {
		err = s.sourceAnswers(ctx, cfg)
	}
	return wirespec.TestDoc{OK: err == nil}, err
}

// sourceAnswers lets the source of c be asked again, since it takes c's key. A test at
// another address says nothing about the saved one.
func (s *server) sourceAnswers(ctx context.Context, c *mediasource.Config) error {
	r, _, err := s.Store.Source(ctx, c.ID)
	if err != nil || r.URL != c.URL {
		return nil //nolint:nilerr // a connection that is not saved yet
	}
	if err := s.Outbound.Keys.Forget(ctx, mediasource.KeyKind, string(c.ID), c.APIKey); err != nil {
		return err
	}
	s.Sources().Renew()
	return nil
}

// wrongToTest is what keeps a connection from being tried: what is wrong with
// it, and a key that is not there.
func wrongToTest(wrong errcode.FieldErrors, key masked.Secret) errcode.FieldErrors {
	if key.IsZero() {
		wrong = append(wrong, errcode.Field{Path: "api_key", Code: errcode.FieldRequired})
	}
	return wrong
}

// testKey is the key that a test without one of its own sends: the stored one, where it may
// go to the address of the test.
func (s *server) testKey(ctx context.Context, stored masked.Secret, moved bool) (masked.Secret, error) {
	if moved && !stored.IsZero() {
		if err := s.mayMove(ctx); err != nil {
			return masked.Secret{}, connectionRefusal(err, nil)
		}
	}
	return stored, nil
}

func unusableKey() wirespec.TestDoc {
	return wirespec.TestDoc{Reason: wirespec.TestKey, Message: "the stored key cannot be used any more: type it again"}
}

// testing says in the log who sends a key where.
func (s *server) testing(ctx context.Context, kind, address string) {
	s.log().Info("connection.test.started", "type", kind, "address", hostOf(address), "by", s.Who(ctx))
}

// hostOf is address for the log: a path can hold a secret of a proxy, so it stays out.
func hostOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func sourceReason(c mediasource.Cause) wirespec.TestReason {
	switch c {
	case mediasource.Unauthorized:
		return wirespec.TestUnauthorized
	case mediasource.NotFound:
		return wirespec.TestNotFound
	case mediasource.Unsupported:
		return wirespec.TestUnsupported
	case mediasource.Unreachable:
		return wirespec.TestUnreachable
	case mediasource.Protocol, mediasource.UnknownSource, mediasource.Expired, mediasource.Shrunk:
	}
	return wirespec.TestAnswer
}

func serverConfig(id wirespec.ServerID, key masked.Secret, w *wirespec.ServerSettings) *mediaserver.Config {
	return &mediaserver.Config{ID: string(id), APIKey: key, Type: string(w.Type), URL: string(w.URL), PathMappings: mappings(w.PathMappings), Enabled: w.Enabled}
}

func serverSettings(r *statedb.ServerRow) wirespec.ServerSettingsDoc {
	return wirespec.ServerSettingsDoc{
		ID: wirespec.ServerID(r.ID), Tag: r.Tag, APIKey: wirespec.KeyState(r.Key),
		Type: wirespec.ServerType(r.Type), URL: wirespec.URL(r.URL), PathMappings: mappingDocs(r.PathMappings), Enabled: r.Enabled,
	}
}

func (s *server) getServer(ctx context.Context, c httpwire.Call[wirespec.ServerParams, none, none, none]) (wirespec.ServerSettingsDoc, error) {
	r, err := s.Store.MediaServer(ctx, string(c.Params.Server))
	if err != nil {
		return wirespec.ServerSettingsDoc{}, connectionRefusal(err, errServerUnknown())
	}
	return serverSettings(&r), nil
}

func (s *server) addServer(ctx context.Context, c httpwire.Call[none, none, wirespec.ServerAddRequest, none]) (doc httpwire.Status[wirespec.AddedDoc], err error) {
	cfg := serverConfig(c.Body.ID, c.Body.APIKey.Secret, &c.Body.ServerSettings)
	if wrong := cfg.Check(s.ServerKinds); len(wrong) > 0 {
		return doc, connectionRefusal(wrong, nil)
	}
	err = s.change(ctx, "add a media server", nil, func(ctx context.Context, tx *sqlitestore.Tx) error {
		r, aerr := s.Store.AddMediaServer(ctx, tx, cfg)
		if aerr != nil {
			return aerr
		}
		doc = added("/media-servers/", r.ID, r.Tag)
		return storewire.Keep(ctx, tx, doc, nil)
	})
	return doc, err
}

func (s *server) saveServer(ctx context.Context, c httpwire.Call[wirespec.ServerParams, none, wirespec.ServerSaveRequest, none]) (doc wirespec.ServerSettingsDoc, err error) {
	cfg := serverConfig(c.Params.Server, c.Body.APIKey.Secret, &c.Body.ServerSettings)
	if wrong := cfg.Check(s.ServerKinds); len(wrong) > 0 {
		return doc, connectionRefusal(wrong, nil)
	}
	err = s.moving(ctx, cfg.ID, cfg.URL, func(mayMove func() error) error {
		return s.change(ctx, "save a media server", errServerUnknown(), func(ctx context.Context, tx *sqlitestore.Tx) error {
			r, serr := s.Store.SaveMediaServer(ctx, tx, seenBy(ctx, c.IfMatch), cfg, mayMove)
			doc = serverSettings(&r)
			return serr
		})
	})
	return doc, err
}

func (s *server) deleteServer(ctx context.Context, c httpwire.Call[wirespec.ServerParams, none, none, none]) (none, error) {
	return none{}, s.change(ctx, "remove a media server", errServerUnknown(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		return s.Store.DeleteMediaServer(ctx, tx, string(c.Params.Server), seenBy(ctx, c.IfMatch))
	})
}

func (s *server) testServer(ctx context.Context, c httpwire.Call[none, none, wirespec.ServerTestRequest, none]) (doc wirespec.TestDoc, err error) {
	cfg := serverConfig(c.Body.ID, c.Body.APIKey.Secret, &c.Body.ServerSettings)
	if cfg.APIKey.IsZero() && cfg.ID != "" {
		r, serr := s.Store.MediaServer(ctx, cfg.ID)
		if serr != nil {
			return doc, connectionRefusal(serr, errServerUnknown())
		}
		if cfg.APIKey, err = s.testKey(ctx, r.APIKey, r.URL != cfg.URL); err != nil || cfg.APIKey.IsZero() {
			return unusableKey(), err
		}
	}
	unnamed := cfg.ID == ""
	if unnamed {
		cfg.ID = "new"
	}
	if wrong := wrongToTest(cfg.Check(s.ServerKinds), cfg.APIKey); len(wrong) > 0 {
		return doc, connectionRefusal(wrong, nil)
	}
	if unnamed {
		cfg.ID = cfg.Type // what the answer calls it
	}
	s.testing(ctx, cfg.Type, cfg.URL)
	folders, err := mediaserver.PingServer(ctx, s.ServerKinds, s.Outbound, *cfg, s.Roots, mediaserver.OSDir)
	if failed, ok := errors.AsType[*mediaserver.ServerError](err); ok {
		return wirespec.TestDoc{Reason: serverReason(failed), Message: errtext.Line(failed)}, nil
	}
	if err != nil {
		return doc, err
	}
	if err := s.serverAnswers(ctx, cfg); err != nil {
		return doc, err
	}
	return wirespec.TestDoc{OK: true, Message: folders.Text()}, nil
}

// serverAnswers is sourceAnswers for a media server.
func (s *server) serverAnswers(ctx context.Context, c *mediaserver.Config) error {
	r, err := s.Store.MediaServer(ctx, c.ID)
	if err != nil || r.URL != c.URL {
		return nil //nolint:nilerr // a connection that is not saved yet
	}
	if err := s.Outbound.Keys.Forget(ctx, mediaserver.KeyKind, c.ID, c.APIKey); err != nil {
		return err
	}
	if active, ok := s.Active(); ok {
		active.Servers.Ask(c.ID)
	}
	return nil
}

func serverReason(e *mediaserver.ServerError) wirespec.TestReason {
	switch e.Cause {
	case mediaserver.CauseUnreachable, mediaserver.CauseDeadline:
		return wirespec.TestUnreachable
	case mediaserver.CauseStatus:
		switch e.Code {
		case 401, 403:
			return wirespec.TestUnauthorized
		case 404:
			return wirespec.TestNotFound
		}
	case mediaserver.CauseNoFolder, mediaserver.CauseNoMatch, mediaserver.CauseAmbiguous, mediaserver.CauseUncertain, mediaserver.CauseRootsUnknown:
		return wirespec.TestFolders
	}
	return wirespec.TestAnswer
}
