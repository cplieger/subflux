package mediaserver

import (
	"context"
	"fmt"
	"slices"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Adapter answers for one configured server. New makes no request; the
// adapter holds nothing between calls beyond its HTTP client, and every
// method is safe for concurrent use.
type Adapter interface {
	// Folders lists the server's library folders, each video library's
	// every location with that library's handle.
	Folders(ctx context.Context) ([]Folder, error)
	// Refresh asks the server to re-read the video at t.Path and its
	// sidecars. ErrNotHeld when the server answered that it holds no item
	// at that path.
	Refresh(ctx context.Context, t Target) error
	// Labels answers how the server labels the sidecar subtitles of the
	// video at t.Path, at most 64. ErrNotHeld when the server answered that
	// it holds no item at that path.
	Labels(ctx context.Context, t Target) ([]Label, error)
}

// ErrNotHeld is the answer that the server holds no item at a video's path:
// an adapter's, only from a server answer that proves it, and the Set's,
// with no request sent, for a video no library folder holds.
var ErrNotHeld = errtext.New("the media server holds no item at this path")

// AdapterKind registers one server type. New makes no request, and refuses a
// checked Config only for its key.
type AdapterKind struct {
	New  func(Config, mediasource.Deps) (Adapter, error)
	Type string
}

// ErrClient is a client's refusal of a server, whose own words can name the key.
var ErrClient = errtext.New("the client refuses the address or the key")

// Config is one media server as it is set up. Each mapping's From is the
// server's path and its To the local one.
type Config struct {
	APIKey       masked.Secret
	ID           string
	Type         string
	URL          string
	PathMappings []mediasource.PathMapping
	Enabled      bool
}

// secrets are what no text of the server may show.
func (c *Config) secrets() []string {
	if c.APIKey.IsZero() {
		return nil
	}
	return []string{c.APIKey.Reveal()}
}

// MaxServers is how many media servers there can be.
const MaxServers = 8

// Check answers what is wrong with c, whose key is looked at only when it has
// one: a restored server waits for its key. Its mappings hold in both
// directions, since a refresh maps a local path back.
func (c *Config) Check(kinds []AdapterKind) errcode.FieldErrors {
	var errs mediasource.Refusals
	if !media.ValidID(c.ID) {
		errs.Refuse("id", errcode.FieldMalformed)
	}
	kind := slices.IndexFunc(kinds, func(k AdapterKind) bool { return k.Type == c.Type })
	if kind < 0 {
		errs.Refuse("type", errcode.FieldEnum)
	}
	errs.URL("url", c.URL)
	errs.Mappings(c.PathMappings)
	if len(errs) > 0 {
		return errcode.FieldErrors(errs)
	}
	if i := mediasource.Injective(swapped(c.PathMappings)); i >= 0 {
		errs.Refuse(fmt.Sprintf("path_mappings[%d].from", i), errcode.FieldDuplicate)
	}
	if !c.APIKey.IsZero() {
		if _, err := kinds[kind].New(*c, mediasource.Deps{}); err != nil {
			errs.Refuse("api_key", errcode.FieldMalformed)
		}
	}
	return errcode.FieldErrors(errs)
}
