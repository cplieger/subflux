package provider_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/provider"
)

// TestReadWhatWasSaved goes through a store: the settings of a site and its
// secrets come back as its account.
func TestReadWhatWasSaved(t *testing.T) {
	keys, err := sealed.OpenKeyFile(t.Context(), filepath.Join(t.TempDir(), "keys", "key"))
	if err == nil {
		err = keys.Create(t.Context())
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keys.Close() })
	e := provider.Entry{ID: "all", Login: provider.PasswordLogin, Options: true}
	section := e.NewSection()
	all, err := settings.New("test", keys.Sealer(), httpwire.FieldsRefused, section)
	if err != nil {
		t.Fatal(err)
	}
	set, err := sqlitestore.Create(t.Context(), sqlitestore.Config{Dir: filepath.Join(t.TempDir(), "live"), Version: "test", Files: []sqlitestore.File{{Name: "test", Parts: []sqlitestore.Part{all.Part()}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = set.Close(context.WithoutCancel(t.Context())) })
	db, err := set.DB("test")
	if err != nil {
		t.Fatal(err)
	}
	read := func() (c provider.Config) {
		t.Helper()
		if err := db.Read(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
			c, rerr = e.Read(ctx, tx, section)
			return rerr
		}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := read(); c.Enabled || e.Complete(&c.Account) || c.Account.Options != (provider.Options{UseHash: true}) {
		t.Errorf("before anybody saved: %+v, want it off, without a login, matching by hash", c)
	}
	want := provider.Site{Enabled: true, Priority: 3, Username: "me", Options: provider.Options{IncludeAI: true}}
	if err := db.Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		now, err := section.Stored(ctx, tx)
		if err != nil {
			return err
		}
		_, err = section.Set(ctx, tx, "me", settings.Input[provider.Site]{Tag: now.Tag, Value: want, Secrets: map[string]settings.SecretChange{
			"password": settings.Replace(masked.NewSecret("pw")), "api_key": settings.Replace(masked.NewSecret("key")),
		}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	c := read()
	if a := c.Account; !c.Enabled || c.ID != "all" || c.Priority != 3 || a.Username != "me" || a.Password.Reveal() != "pw" || a.APIKey.Reveal() != "key" || a.Options != want.Options || !e.Complete(&a) {
		t.Errorf("read %+v, want what was saved", c)
	}
}

func TestCompleteAndCredential(t *testing.T) {
	whole := provider.Account{Username: "me", Password: masked.NewSecret("pw"), APIKey: masked.NewSecret("key")}
	without := func(edit func(*provider.Account)) *provider.Account {
		a := whole
		edit(&a)
		return &a
	}
	noUser := without(func(a *provider.Account) { a.Username = "" })
	noPassword := without(func(a *provider.Account) { a.Password = masked.Secret{} })
	noKey := without(func(a *provider.Account) { a.APIKey = masked.Secret{} })
	for login, lacks := range map[provider.Login]map[*provider.Account]bool{
		provider.NoLogin:       {noUser: false, noPassword: false, noKey: false},
		provider.KeyLogin:      {noUser: false, noPassword: false, noKey: true},
		provider.UserKeyLogin:  {noUser: true, noPassword: false, noKey: true},
		provider.PasswordLogin: {noUser: true, noPassword: true, noKey: true},
	} {
		e := provider.Entry{Login: login}
		if !e.Complete(&whole) {
			t.Errorf("login %d: a whole account is not complete", login)
		}
		for a, want := range lacks {
			if e.Complete(a) == want {
				t.Errorf("login %d: Complete(%+v) = %v", login, a, !want)
			}
			// Another account is another credential, wherever one is needed.
			if differs := provider.Credential(&e, a) != provider.Credential(&e, &whole); want && !differs {
				t.Errorf("login %d: %+v has the credential of the whole account", login, a)
			}
		}
	}
	if got := provider.Credential(&provider.Entry{}, &whole); got != "" {
		t.Errorf("a site without a login has the credential %q", got)
	}
}
