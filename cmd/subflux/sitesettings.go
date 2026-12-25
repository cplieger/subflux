package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/bolttable/v2/settings"
	parts "github.com/cplieger/go/parts/settings"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/sites"
)

// OpenSite is a site that needs no account.
type OpenSite struct {
	// Whether it is asked.
	On bool `json:"on"`
	// Between two subtitles that are equally good the site with the lower number counts.
	Rank int `json:"rank" min:"0" max:"100"`
}

// KeySite is a site that wants a key of your own.
type KeySite struct {
	OpenSite
	// The key from your account at the site.
	Key settings.Secret `json:"key,omitzero"`
}

// AccountSite is a site that wants your name and a key.
type AccountSite struct {
	OpenSite
	// The name of your account.
	Name string `json:"name" max:"200"`
	// The passkey from your account at the site.
	Key settings.Secret `json:"key,omitzero"`
}

// OpenSubtitlesSite is OpenSubtitles.com. You need an account and a key of your
// own, from opensubtitles.com/consumers.
type OpenSubtitlesSite struct {
	OpenSite
	// The name of your account.
	Name     string          `json:"name" max:"200"`
	Password settings.Secret `json:"password,omitzero"`
	// Your own API key, not your password.
	Key settings.Secret `json:"key,omitzero"`
	// Ask for the very file, too. It is exact when the site knows it.
	ByFile bool `json:"by_file"`
	// Take subtitles that the site's own machine translated.
	Translated bool `json:"translated"`
}

// siteOf is the section of e. What a site wants to know decides its shape.
func siteOf(e *provider.Entry, saved func(context.Context)) siteSection {
	has := map[string]bool{}
	for _, f := range e.Schema.Fields {
		has[f.Key] = true
	}
	switch {
	case has["use_hash"]:
		return siteWith(e, OpenSubtitlesSite{ByFile: true}, saved, func(v *OpenSubtitlesSite) (OpenSite, map[string]any) {
			return v.OpenSite, map[string]any{
				"username": v.Name, "password": v.Password.Text(), "api_key": v.Key.Text(), "use_hash": v.ByFile,
				"include_ai_translated": v.Translated, "include_machine_translated": v.Translated,
			}
		})
	case has["passkey"]:
		return siteWith(e, AccountSite{}, saved, func(v *AccountSite) (OpenSite, map[string]any) {
			return v.OpenSite, map[string]any{"username": v.Name, "passkey": v.Key.Text()}
		})
	case len(has) == 1:
		key := e.Schema.Fields[0].Key
		return siteWith(e, KeySite{}, saved, func(v *KeySite) (OpenSite, map[string]any) {
			return v.OpenSite, map[string]any{key: v.Key.Text()}
		})
	case len(has) == 0:
		return siteWith(e, OpenSite{}, saved, func(v *OpenSite) (OpenSite, map[string]any) { return *v, map[string]any{} })
	}
	panic("the settings of the site " + string(e.ID) + " have no shape")
}

func siteWith[T any](e *provider.Entry, first T, saved func(context.Context), values func(*T) (OpenSite, map[string]any)) siteSection {
	name := "site_" + string(e.ID)
	read := func(v *T) (sites.Setting, error) {
		common, fields := values(v)
		out := sites.Setting{ID: e.ID, Enabled: common.On, Priority: common.Rank}
		if !common.On {
			return out, nil
		}
		for k, f := range fields {
			if f == "" {
				delete(fields, k)
			}
		}
		decoded, faults := e.Schema.Decode(node(fields))
		if len(faults) > 0 {
			return out, fmt.Errorf("the site %s: its setting %s is missing", e.ID, faults[0].Path)
		}
		out.Values = decoded
		// Another key has another one, whatever else changes beside it.
		key := sha256.Sum256([]byte(name + "\x00" + provider.Credential(e, &out.Config)))
		out.KeyID = hex.EncodeToString(key[:8])
		return out, nil
	}
	sec := section(name, e.Summary, editConnections, first, func(_ context.Context, _, next *T) []settings.Fault {
		if _, err := read(next); err != nil {
			return []settings.Fault{{Path: "on", Code: siteSetting}}
		}
		return nil
	}, saved)
	return siteSection{
		entry: *e,
		call:  parts.Of(sec, ""),
		read: func(r *bolttable.ReadTx) (sites.Setting, error) {
			now, err := sec.In(r)
			if err != nil {
				return sites.Setting{}, err
			}
			return read(&now.Value)
		},
	}
}
