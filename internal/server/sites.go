package server

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	storesettings "github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
	"github.com/cplieger/subflux/internal/wirespec"
)

func (s *server) sites() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("sites.list", s.listSites),
		httpwire.Bind("sites.get", s.getSite),
		httpwire.Bind("sites.save", s.saveSite),
		httpwire.Bind("sites.test", s.testSite),
		httpwire.Bind("sites.resume", s.resumeSite),
		httpwire.Bind("settings.metadata.test", s.testToken),
	}
}

var logins = map[provider.Login]wirespec.SiteLogin{
	provider.NoLogin: wirespec.SiteNoLogin, provider.KeyLogin: wirespec.SiteKey, provider.UserKeyLogin: wirespec.SiteUserKey, provider.PasswordLogin: wirespec.SitePassword,
}

func (s *server) listSites(ctx context.Context, c httpwire.Call[none, wirespec.ListQuery, none, none]) (l httpwire.List[wirespec.SiteDoc], err error) {
	there, err := s.Stored(ctx)
	if err != nil {
		return l, err
	}
	snap, _ := s.Status.Snapshot()
	active, working := s.Active()
	docs := each(s.Sites, func(site *settings.Site) wirespec.SiteDoc {
		e := &site.Entry
		d := wirespec.SiteDoc{
			ID: wirespec.SiteID(e.ID), Summary: e.Summary, Login: logins[e.Login], HasOptions: e.Options, CreditText: e.Credit.Text, CreditURL: e.Credit.URL,
			Condition: condition(snap.Conditions, status.CodeProvider, string(e.ID)),
		}
		if i := slices.IndexFunc(there.Sites, func(c provider.Config) bool { return c.ID == e.ID }); i >= 0 {
			has := &there.Sites[i]
			d.Enabled, d.Priority, d.Complete = has.Enabled, wirespec.Count(has.Priority), e.Complete(&has.Account)
		}
		if working {
			if a := active.Search.Allowance(e.ID); a.Of > 0 {
				d.Downloads = &wirespec.SiteDownloadsDoc{Left: wirespec.Count(a.Left), Of: wirespec.Count(a.Of), Until: a.Until}
			}
		}
		return d
	})
	slices.SortFunc(docs, func(a, b wirespec.SiteDoc) int { return strings.Compare(string(a.ID), string(b.ID)) })
	return page(ctx, &c, few(docs, func(d *wirespec.SiteDoc) string { return string(d.ID) }), func(d *wirespec.SiteDoc) wirespec.SiteDoc { return *d })
}

func (s *server) site(id wirespec.SiteID) (*settings.Site, error) {
	i := slices.IndexFunc(s.Sites, func(site settings.Site) bool { return string(site.Entry.ID) == string(id) })
	if i < 0 {
		return nil, refused("site_unknown", "subflux knows no site of this id")
	}
	return &s.Sites[i], nil
}

func (s *server) getSite(ctx context.Context, c httpwire.Call[wirespec.SiteParams, none, none, none]) (v wirespec.SiteSettingsDoc, err error) {
	site, err := s.site(c.Params.Site)
	if err != nil {
		return v, err
	}
	err = s.Store.DB().Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		st, gerr := site.Section.Stored(ctx, tx)
		v = settingsapi.ViewOf(st)
		return gerr
	})
	return v, err
}

func (s *server) saveSite(ctx context.Context, c httpwire.Call[wirespec.SiteParams, none, wirespec.SiteSaveRequest, none]) (v wirespec.SiteSettingsDoc, err error) {
	site, err := s.site(c.Params.Site)
	if err != nil {
		return v, err
	}
	err = s.Store.DB().Save(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		st, serr := site.Section.Set(ctx, tx, s.Who(ctx), c.Body.Input(ctx, c.IfMatch))
		v = settingsapi.ViewOf(st)
		return serr
	})
	return v, sectionRefusal(err)
}

// sectionRefusal words what a section refuses at its fields, by their place in
// the call's body.
func sectionRefusal(err error) error {
	fields, wrong := errors.AsType[errcode.FieldErrors](err)
	if !wrong {
		return err
	}
	e := &httpwire.Error{Code: httpwire.CodeInvalidBody, Message: refusedFields, Fields: slices.Clone(fields)}
	for i := range e.Fields {
		if f := &e.Fields[i]; !strings.HasPrefix(f.Path, "secrets.") {
			f.Path = storesettings.Join("value", f.Path)
		}
	}
	return e
}

func (s *server) resumeSite(ctx context.Context, c httpwire.Call[wirespec.SiteParams, none, none, none]) (none, error) {
	site, err := s.site(c.Params.Site)
	if err != nil {
		return none{}, err
	}
	s.Funnel.Resume(site.Entry.ID)
	s.log().Info("provider.rest.ended", "provider", site.Entry.ID, "account_id", s.Caller(ctx).Owner)
	return none{}, nil
}

func (s *server) testSite(ctx context.Context, c httpwire.Call[wirespec.SiteParams, none, wirespec.SiteSaveRequest, none]) (doc wirespec.TestDoc, err error) {
	site, err := s.site(c.Params.Site)
	if err != nil {
		return doc, err
	}
	var v provider.Site
	var secrets map[string]masked.Secret
	err = s.Store.DB().Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (terr error) {
		v, secrets, terr = site.Section.Try(ctx, tx, c.Body.Input(ctx, ""))
		return terr
	})
	if err != nil {
		return doc, sectionRefusal(err)
	}
	cfg := site.Entry.Config(&v, secrets)
	if !site.Entry.Complete(&cfg.Account) {
		return wirespec.TestDoc{Reason: wirespec.TestLogin, Message: "something of the login is missing"}, nil
	}
	got, err := search.Test(ctx, s.Funnel, site.Entry, cfg)
	if err != nil {
		return doc, err
	}
	return wirespec.TestDoc{OK: got.Fault == 0, Reason: siteReasons[got.Fault], Message: got.Message}, nil
}

var siteReasons = map[search.Fault]wirespec.TestReason{
	search.FaultRefused: wirespec.TestUnauthorized, search.FaultPaused: wirespec.TestPaused, search.FaultUnreached: wirespec.TestUnreachable,
}

func (s *server) testToken(ctx context.Context, c httpwire.Call[none, none, wirespec.MetadataSaveRequest, none]) (doc wirespec.TestDoc, err error) {
	var secrets map[string]masked.Secret
	err = s.Store.DB().Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (terr error) {
		_, secrets, terr = s.Metadata.Try(ctx, tx, c.Body.Input(ctx, ""))
		return terr
	})
	if err != nil {
		return doc, sectionRefusal(err)
	}
	token := secrets[tmdbcatalogue.SecretToken]
	if token.IsZero() {
		return wirespec.TestDoc{Reason: wirespec.TestLogin, Message: "there is no token"}, nil
	}
	err = s.TryToken(ctx, token)
	switch {
	case err == nil:
		return wirespec.TestDoc{OK: true}, nil
	case ctx.Err() != nil:
		return doc, err
	case errors.Is(err, mediasource.ErrCatalogueRefused):
		return wirespec.TestDoc{Reason: wirespec.TestUnauthorized, Message: "TMDB refuses the token"}, nil
	}
	return wirespec.TestDoc{Reason: wirespec.TestUnreachable, Message: "TMDB cannot be reached: " + errtext.Line(err)}, nil
}
