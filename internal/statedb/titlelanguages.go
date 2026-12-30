package statedb

import (
	"context"
	"encoding/json"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
)

// ErrNoTitle means that no source lists the title.
var ErrNoTitle = errtext.New("no source lists this title")

// SetTitleLanguages has the title root want list alone, whatever the rules say of it,
// or gives it back to them for nil. Its videos are searched anew. It counts for the
// title in every source that lists it, and stays while none does.
func (s *Store) SetTitleLanguages(ctx context.Context, root media.RootKey, list []language.Wanted) error {
	name := root.String()
	err := s.save(ctx, "set the languages of a title", func(ctx context.Context, tx *sqlitestore.Tx) error {
		there, err := exists(ctx, tx, "select 1 from titles where name = ?", name)
		if err == nil && !there {
			err = ErrNoTitle
		}
		if err != nil {
			return err
		}
		err = putLanguages(ctx, tx, name, list, s.now())
		if err != nil {
			return err
		}
		if _, err = tx.Changed(ctx, changedLibrary, name); err != nil {
			return err
		}
		if _, err = s.count(ctx, tx, name); err != nil {
			return err
		}
		return exec(ctx, tx, `insert into queue (video, cause, place) select distinct e.video, ?, ? from titles t join entries e on e.title = t.id where t.name = ? and e.video is not null
			on conflict (video) do update set not_before = 0, put_off = null, turn = turn + 1`, int(Scan), s.now().UnixMilli(), name)
	})
	if err == nil {
		s.wake()
	}
	return err
}

func putLanguages(ctx context.Context, tx *sqlitestore.Tx, name string, list []language.Wanted, now time.Time) error {
	if list == nil {
		return exec(ctx, tx, "delete from title_languages where name = ?", name)
	}
	text, err := json.Marshal(list)
	if err != nil {
		return errtext.Errorf("a title's languages do not encode: %w", err)
	}
	return exec(ctx, tx, `insert into title_languages (name, languages, since) values (?, ?, ?)
		on conflict (name) do update set languages = excluded.languages, since = excluded.since`, name, string(text), now.UnixMilli())
}

// asked is what is said of the languages of one title: own by a person, nil for
// nothing, and the labels of its tags in every source.
type asked struct {
	own    []language.Wanted
	labels []string
}

func askedOf(ctx context.Context, tx *sqlitestore.Tx, name string) (a asked, err error) {
	text, found, err := sqlitestore.One(ctx, tx, scanText, "select languages from title_languages where name = ?", name)
	if err != nil {
		return a, err
	}
	if found {
		if err := json.Unmarshal([]byte(text), &a.own); err != nil {
			return a, corrupt("a title's languages", err)
		}
	}
	a.labels, err = sqlitestore.All(ctx, tx, scanText, "select distinct l.value from titles t, json_each(t.facts, '$.Labels') l where t.name = ? order by 1", name)
	return a, err
}

// OwnLanguage reports whether a person wants tag for some title alone.
func OwnLanguage(ctx context.Context, q sqlitestore.Queryer, tag language.Tag) (bool, error) {
	return exists(ctx, q, "select 1 from title_languages t, json_each(t.languages) w where w.value ->> 'tag' = ?", tag.String())
}

// renameLanguages has what a person wants for the title follow its public name from one to
// another. It takes the place of what a title nobody lists any more has left there, and
// stays as well for another title that still goes by the old name.
func (r *reporting) renameLanguages(ctx context.Context, from, to string) error {
	if from == "" || to == "" || from == to {
		return nil
	}
	const others = "exists (select 1 from titles where name_last = ? and id <> ?)"
	if err := exec(ctx, r.tx, `insert into title_languages (name, languages, since) select ?, languages, since from title_languages where name = ?
		on conflict (name) do update set languages = excluded.languages, since = excluded.since where not `+others, to, from, to, r.id); err != nil {
		return err
	}
	return exec(ctx, r.tx, "delete from title_languages where name = ? and not "+others, from, from, r.id)
}
