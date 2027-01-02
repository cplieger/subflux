// Package settingscalls gives subflux's settings their calls: the sections of the
// library's file as "settings", and those of the sign-in as "signin".
package settingscalls

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	storesettings "github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
	"github.com/cplieger/subflux/internal/wirespec"
)

// Judge holds the settings of the sign-in against the accounts, inside the save of
// them; *accounts.Service does.
type Judge interface {
	RequireOwner(ctx context.Context, tx *sqlitestore.Tx, p access.Principal) error
	JudgeSingleSignOn(ctx context.Context, tx *sqlitestore.Tx, f accounts.Findings, next accounts.SingleSignOn) (stranded int, err error)
	JudgeReach(ctx context.Context, tx *sqlitestore.Tx, f accounts.Findings, next accounts.Reach) (stranded int, err error)
}

// Config is what stands behind the calls.
type Config struct {
	Settings *settings.Sections
	SignIn   *accounts.Settings
	Judge    Judge
	// Library and Accounts are the two open files.
	Library, Accounts func() (*sqlitestore.DB, error)
	// Who names whoever makes a call.
	Who func(ctx context.Context) string
	// Reaches answers which way of r into subflux would end with next.
	Reaches func(r *http.Request, next accounts.Reach) Ends
	// Backups are the calls over the backups, which bring the section with their hour.
	Backups *backupapi.Calls
	// Landed runs after each save, and after a yes to the settings.
	Landed func(ctx context.Context) error
	// Sources and MediaServers take those of an exported file in.
	Sources, MediaServers storesettings.TakeRows
}

// Ends says what of a way into subflux ends, and what opens too wide.
type Ends struct {
	Name, Proxy bool // the name, or the proxy, that the request came by
	// Relay: a trusted proxy is an address under which this host hands on strangers.
	Relay bool
}

// The codes of the calls.
const (
	// codeNameInUse refuses to drop the name the request itself came by.
	codeNameInUse errcode.Code = "name_in_use"
	// codeProxyInUse refuses to drop the proxy the request itself came by.
	codeProxyInUse errcode.Code = "proxy_in_use"
	// codeProxyRelays warns of a trusted proxy whose address strangers have too.
	codeProxyRelays errcode.Code = "proxy_is_gateway"
	// codeStranded warns that some people could not sign in any more.
	codeStranded errcode.Code = "people_stranded"
	codeUnwanted errcode.Code = "target_unconfigured"
)

// Calls are those of the settings.
type Calls struct {
	Adapter *httpwire.Adapter
	library settingsapi.Set
}

// New builds the calls.
func New(c *Config) (*Calls, error) {
	calls := &Calls{library: c.library(c.Backups.Row())}
	var err error
	if calls.Adapter, err = settingsapi.Adapter(calls.library, c.security()); err != nil {
		return nil, errtext.Errorf("could not build the calls of the settings: %w", err)
	}
	return calls, nil
}

// Begin finds out at a start, before any job, which settings somebody has to confirm.
// kept says that db was there before, so that it holds what the settings could delete.
func (c *Calls) Begin(ctx context.Context, db *sqlitestore.DB, kept bool) error {
	err := db.Save(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error { return c.library.Begin(ctx, tx, kept) })
	if err != nil {
		return errtext.Errorf("could not see which settings somebody has to confirm: %w", err)
	}
	return nil
}

// may reports whether whoever makes the call has right.
func may(ctx context.Context, right string) bool {
	p, ok := accesswire.Principal(ctx)
	return ok && p.May(right)
}

func (c *Config) library(backups settingsapi.Row) settingsapi.Set {
	of := c.Settings
	if row, ok := backups.(*settingsapi.Section[backupapi.Settings, settingsapi.NoSecrets]); ok {
		row.ReadRight = access.RightView // whoever may look sees when backups are made and how many stay
	}
	set := settingsapi.Set{
		Name: "settings", Settings: of.All, File: c.Library,
		Read: wirespec.Right(access.RightSettings), Save: wirespec.Right(access.RightSettings), Landed: c.Landed,
		Who: c.Who, May: may,
		Tables: []settingsapi.Table{
			{Name: statedb.SourcesTable, Take: c.Sources, ReadRight: access.RightConnections, SaveRight: access.RightConnections},
			{Name: statedb.MediaServersTable, Take: c.MediaServers, ReadRight: access.RightConnections, SaveRight: access.RightConnections},
		},
		Needs: [][]string{{statedb.SourcesTable}, {of.Languages.Name}},
		Rows: []settingsapi.Row{
			&settingsapi.Section[settingsapi.GeneralSettings, settingsapi.NoSecrets]{Section: of.General, Title: "General"},
			&settingsapi.Section[language.Settings, settingsapi.NoSecrets]{Section: of.Languages, Title: "Languages"},
			&settingsapi.Section[search.Config, settingsapi.NoSecrets]{Section: of.Search, Title: "Search", Rule: c.unwanted, Codes: []errcode.Code{codeUnwanted}},
			&settingsapi.Section[timing.Config, settingsapi.NoSecrets]{Section: of.Timing, Title: "Timing"},
			&settingsapi.Section[timing.CleanOptions, settingsapi.NoSecrets]{Section: of.PostProcessing, Title: "Clean-up of subtitles"},
			&settingsapi.Section[embedded.Config, settingsapi.NoSecrets]{Section: of.Embedded, Title: "Subtitles inside a video"},
			&settingsapi.Section[mediasource.ScheduleSettings, settingsapi.NoSecrets]{Section: of.Scan, Title: "Timetable"},
			&settingsapi.Section[tmdbcatalogue.Metadata, wirespec.TokenSecret]{Section: of.Metadata, Title: "Episode lists", Rule: c.token},
			backups,
			&settingsapi.Section[settings.Log, settingsapi.NoSecrets]{Section: of.Log, Title: "Log"},
		},
	}
	for i := range of.Sites {
		set.Rows = append(set.Rows, siteRow(&of.Sites[i]))
	}
	return set
}

// siteRow puts a site into the file of the settings; its own calls are those of
// all sites.
func siteRow(s *settings.Site) settingsapi.Row {
	const right = access.RightConnections
	switch s.Entry.Login {
	case provider.NoLogin:
		return &settingsapi.Section[provider.Site, settingsapi.NoSecrets]{Section: s.Section, ReadRight: right, SaveRight: right, OwnCalls: true}
	case provider.PasswordLogin:
		return &settingsapi.Section[provider.Site, wirespec.SiteSecrets]{Section: s.Section, ReadRight: right, SaveRight: right, OwnCalls: true}
	default:
		return &settingsapi.Section[provider.Site, wirespec.KeySecret]{Section: s.Section, ReadRight: right, SaveRight: right, OwnCalls: true}
	}
}

// unwanted refuses a least fit for a language nobody wants, which would do
// nothing. One that was there before stays.
func (c *Config) unwanted(ctx context.Context, q sqlitestore.Queryer, f *settingsapi.Findings, _ *search.Config, now search.Config) error {
	st, err := c.Settings.Languages.Stored(ctx, q)
	if err != nil {
		return err
	}
	wanted := language.NewPolicy(&st.Value)
	for tag := range now.TargetMinFit {
		if slices.ContainsFunc(wanted.Targets(), func(t language.Target) bool { return t.Tag == tag }) {
			continue
		}
		own, err := statedb.OwnLanguage(ctx, q, tag)
		if err != nil {
			return err
		}
		if !own {
			at := "min_fit_by_target[" + tag.String() + "]"
			f.Refuse(at, codeUnwanted, at)
		}
	}
	return nil
}

// token refuses a text that is no token, such as one copied with a line break.
func (c *Config) token(ctx context.Context, q sqlitestore.Queryer, f *settingsapi.Findings, _ *tmdbcatalogue.Metadata, _ tmdbcatalogue.Metadata) error {
	token, state, err := c.Settings.Metadata.Secret(ctx, q, tmdbcatalogue.SecretToken)
	if err == nil && state == storesettings.Usable && !tmdbcatalogue.Sendable(token) {
		f.RefuseSecret(tmdbcatalogue.SecretToken, errcode.FieldMalformed)
	}
	return err
}

func (c *Config) security() settingsapi.Set {
	of := c.SignIn
	person := wirespec.Admin
	owner := person
	owner.Scope, owner.RecentAuth = access.RightOwner, httpwire.RecentFullSignIn
	still := []errcode.Code{access.CodeRecentAuthRequired, access.CodeRightRequired} // what the save itself finds has ended
	return settingsapi.Set{
		Name: "signin", Settings: of.All, File: c.Accounts, Read: person, Save: owner, May: may, Who: c.Who,
		Rows: []settingsapi.Row{
			&settingsapi.Section[accounts.SignIn, settingsapi.NoSecrets]{
				Section: of.SignIn, Title: "Sign-in", Rule: c.signIn, Codes: still,
			},
			&settingsapi.Section[accounts.SingleSignOn, wirespec.ClientSecret]{
				Section: of.SingleSignOn, Title: "Single sign-on", Rule: c.singleSignOn,
				Codes: append(slices.Clone(still), accounts.CodeSingleSignOnInUse, accounts.CodeAddressMissing), Warns: []errcode.Code{codeStranded},
			},
			&settingsapi.Section[accounts.Reach, settingsapi.NoSecrets]{
				Section: of.Reach, Title: "How subflux is reached", Rule: c.reach,
				Codes: append(slices.Clone(still), codeNameInUse, codeProxyInUse), Warns: []errcode.Code{codeStranded, codeProxyRelays},
			},
		},
	}
}

var errNoTx = errors.New("the rule was not given the transaction of the save")

// owner refuses whoever is no owner any more, or did not just sign in, when the save
// has its turn. It answers the save.
func (c *Config) owner(ctx context.Context, q sqlitestore.Queryer) (*sqlitestore.Tx, error) {
	tx, ok := q.(*sqlitestore.Tx)
	if !ok {
		return nil, errNoTx
	}
	p, _ := accesswire.Principal(ctx)
	err := c.Judge.RequireOwner(ctx, tx, p)
	if err == nil {
		return tx, nil
	}
	e, ok := access.ErrorFor(err)
	if right, missing := errors.AsType[*account.RightError](err); missing {
		e, ok = access.RightRequired(right.Right, err), true
	}
	if !ok {
		return nil, err
	}
	return nil, &httpwire.Error{Code: e.Code, Message: e.Detail, Reason: e.Reason}
}

func (c *Config) signIn(ctx context.Context, q sqlitestore.Queryer, _ *settingsapi.Findings, _ *accounts.SignIn, _ accounts.SignIn) error {
	_, err := c.owner(ctx, q)
	return err
}

func (c *Config) singleSignOn(ctx context.Context, q sqlitestore.Queryer, f *settingsapi.Findings, _ *accounts.SingleSignOn, now accounts.SingleSignOn) error {
	tx, err := c.owner(ctx, q)
	if err != nil {
		return err
	}
	const secret = "client_secret"
	if now.Enabled && f.Secret(secret) != storesettings.Usable {
		f.RefuseSecret(secret, errcode.FieldRequired, "enabled")
	}
	stranded, err := c.Judge.JudgeSingleSignOn(ctx, tx, f, now)
	return warned(f, stranded, err)
}

func (c *Config) reach(ctx context.Context, q sqlitestore.Queryer, f *settingsapi.Findings, _ *accounts.Reach, now accounts.Reach) error {
	tx, err := c.owner(ctx, q)
	if err != nil {
		return err
	}
	if came, ok := httpwire.PrincipalOf(ctx).Ext().(interface{ Admitted() *http.Request }); ok {
		ends := c.Reaches(came.Admitted(), now)
		if ends.Name {
			f.Refuse("names", codeNameInUse)
		}
		if ends.Proxy {
			f.Refuse("trusted_proxies", codeProxyInUse)
		}
		if ends.Relay {
			f.Warn(codeProxyRelays)
		}
	}
	stranded, err := c.Judge.JudgeReach(ctx, tx, f, now)
	return warned(f, stranded, err)
}

func warned(f *settingsapi.Findings, stranded int, err error) error {
	if stranded > 0 {
		f.Warn(codeStranded)
	}
	return err
}
