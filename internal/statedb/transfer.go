package statedb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
)

// The tables that go out and come in with the settings.
const (
	SourcesTable      = sourcesTable
	MediaServersTable = serversTable
)

// broughtRow is a source or a media server as an exported file has it.
type broughtRow struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	URL         string  `json:"url"`
	PublicURL   string  `json:"public_url"`
	Paths       string  `json:"paths"`
	ExcludeTags *string `json:"exclude_tags"`
	Enabled     int     `json:"enabled"`

	mappings []mediasource.PathMapping
	tags     []string
}

// TakeSources adds the sources of an exported file, which wait for their keys. One
// that is there already stays as it is.
func (s *Store) TakeSources(kinds []mediasource.AdapterKind) settings.TakeRows {
	return func(ctx context.Context, tx *sqlitestore.Tx, rows []map[string]any) error {
		return s.take(ctx, tx, sourcesTable, mediasource.MaxSources, rows, func(r *broughtRow) error {
			c := &mediasource.Config{ID: media.SourceID(r.ID), Type: r.Kind, URL: r.URL, PublicURL: r.PublicURL, PathMappings: r.mappings, ExcludeTags: r.tags, Enabled: r.Enabled != 0}
			if wrong := c.Check(kinds); len(wrong) > 0 {
				return wrong
			}
			_, err := s.addSource(ctx, tx, c)
			return err
		})
	}
}

// TakeMediaServers is TakeSources for the media servers.
func (s *Store) TakeMediaServers(kinds []mediaserver.AdapterKind) settings.TakeRows {
	return func(ctx context.Context, tx *sqlitestore.Tx, rows []map[string]any) error {
		return s.take(ctx, tx, serversTable, mediaserver.MaxServers, rows, func(r *broughtRow) error {
			c := &mediaserver.Config{ID: r.ID, Type: r.Kind, URL: r.URL, PathMappings: r.mappings, Enabled: r.Enabled != 0}
			if wrong := c.Check(kinds); len(wrong) > 0 {
				return wrong
			}
			_, err := s.addServer(ctx, tx, c)
			return err
		})
	}
}

// take gives add each row of an exported file that table does not have yet. What is
// wrong is named by the table and the row's place in it.
func (s *Store) take(ctx context.Context, tx *sqlitestore.Tx, table string, limit int64, rows []map[string]any, add func(*broughtRow) error) error {
	for i, row := range rows {
		at := fmt.Sprintf("%s[%d]", table, i)
		r, err := brought(row)
		if err != nil {
			return errcode.FieldErrors{{Path: at, Code: errcode.FieldMalformed}}
		}
		there, err := exists(ctx, tx, "select 1 from "+table+" where id = ?", r.ID)
		if err != nil {
			return err
		}
		if there {
			continue
		}
		if err := add(r); errors.Is(err, ErrConnectionsFull) {
			return errcode.FieldErrors{{Path: table, Code: errcode.FieldRange, Range: &errcode.Range{Max: &limit, Of: errcode.RangeItems}}}
		} else if err != nil {
			return within(at, err)
		}
	}
	_, err := tx.Changed(ctx, ChangedConnections)
	return err
}

// within is err with at in front of each field it names.
func within(at string, err error) error {
	wrong, ok := errors.AsType[errcode.FieldErrors](err)
	if !ok {
		return err
	}
	out := make(errcode.FieldErrors, len(wrong))
	for i, w := range wrong {
		w.Path = at + "." + w.Path
		out[i] = w
	}
	return out
}

func brought(row map[string]any) (*broughtRow, error) {
	b, err := json.Marshal(row)
	r := &broughtRow{}
	if err == nil {
		err = json.Unmarshal(b, r)
	}
	if err == nil {
		err = json.Unmarshal([]byte(r.Paths), &r.mappings)
	}
	if err == nil && r.ExcludeTags != nil {
		err = json.Unmarshal([]byte(*r.ExcludeTags), &r.tags)
	}
	return r, err
}
