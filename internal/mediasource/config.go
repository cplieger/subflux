package mediasource

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
)

// Config is one media source as it is set up.
type Config struct {
	APIKey masked.Secret
	ID     media.SourceID
	Type   string
	// URL is where subflux reaches it.
	URL string
	// PublicURL is where a browser does, for links; empty for URL.
	PublicURL    string
	PathMappings []PathMapping
	// ExcludeTags is nil when nobody chose any, so the default label applies
	// where the source lists tags; a non-nil list, empty included, is the
	// user's own.
	ExcludeTags []string
	// Number is new with every change after which the source is read anew.
	Number  int64
	Enabled bool
}

// PathMapping maps a source's From prefix to the local To prefix.
type PathMapping struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// LinkBase is what a title's link is built under.
func (c *Config) LinkBase() string {
	if c.PublicURL != "" {
		return c.PublicURL
	}
	return c.URL
}

// MaxSources is how many sources there can be.
const MaxSources = 16

const maxURL = 2048

// Check answers what is wrong with c, whose key is looked at only when it has
// one: a restored source waits for its key.
func (c *Config) Check(kinds []AdapterKind) errcode.FieldErrors {
	var errs Refusals
	if !media.ValidID(string(c.ID)) {
		errs.Refuse("id", errcode.FieldMalformed)
	}
	kind := slices.IndexFunc(kinds, func(k AdapterKind) bool { return k.Type == c.Type })
	if kind < 0 {
		errs.Refuse("type", errcode.FieldEnum)
	}
	errs.url("url", c.URL)
	if c.PublicURL != "" {
		errs.url("public_url", c.PublicURL)
	}
	errs.Mappings(c.PathMappings)
	errs.labels(c.ExcludeTags)
	if len(errs) == 0 && !c.APIKey.IsZero() {
		if _, err := kinds[kind].New(*c, Deps{}); err != nil {
			errs.Refuse("api_key", errcode.FieldMalformed)
		}
	}
	return errcode.FieldErrors(errs)
}

// Refusals collects what is wrong with a source or a media server.
type Refusals errcode.FieldErrors

// Refuse adds one at path.
func (r *Refusals) Refuse(path string, code errcode.Code) {
	*r = append(*r, errcode.Field{Path: path, Code: code})
}

func (r *Refusals) atMost(path string, n int64) {
	*r = append(*r, errcode.Field{Path: path, Code: errcode.FieldRange, Range: &errcode.Range{Max: &n, Of: errcode.RangeItems}})
}

// url refuses raw unless it is an absolute http or https URL with a host and
// no user information, query or fragment.
func (r *Refusals) url(path, raw string) {
	u, err := url.Parse(raw)
	switch {
	case raw == "":
		r.Refuse(path, errcode.FieldRequired)
	case err != nil || len(raw) > maxURL || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#"):
		r.Refuse(path, errcode.FieldMalformed)
	}
}

const fieldMappings = "path_mappings"

// Mappings refuses more than 32 of them, a path that breaks the path rule, a
// repeated From, and two of which one local path would come from two.
func (r *Refusals) Mappings(ms []PathMapping) {
	if len(ms) > maxMappings {
		r.atMost(fieldMappings, maxMappings)
		return
	}
	before := len(*r)
	for i, m := range ms {
		at := fmt.Sprintf("%s[%d]", fieldMappings, i)
		if !ValidPath(m.From) {
			r.Refuse(at+".from", errcode.FieldMalformed)
		} else if slices.ContainsFunc(ms[:i], func(o PathMapping) bool { return o.From == m.From }) {
			r.Refuse(at+".from", errcode.FieldDuplicate)
		}
		if !ValidPath(m.To) {
			r.Refuse(at+".to", errcode.FieldMalformed)
		}
	}
	if i := Injective(ms); len(*r) == before && i >= 0 {
		r.Refuse(fmt.Sprintf("%s[%d].to", fieldMappings, i), errcode.FieldDuplicate)
	}
}

func (r *Refusals) labels(tags []string) {
	const field = "exclude_tags"
	if len(tags) > maxExcludeTags {
		r.atMost(field, maxExcludeTags)
		return
	}
	for i, tag := range tags {
		at, l := fmt.Sprintf("%s[%d]", field, i), language.Label(tag)
		switch {
		case l == "" || len(l) > language.MaxLabel:
			r.Refuse(at, errcode.FieldMalformed)
		case slices.ContainsFunc(tags[:i], func(o string) bool { return language.Label(o) == l }):
			r.Refuse(at, errcode.FieldDuplicate)
		}
	}
}
