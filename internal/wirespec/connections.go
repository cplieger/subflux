package wirespec

import (
	"net/http"
	"reflect"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/statedb"
)

// SourceType is the program a media source is.
type SourceType string

// Values lists the types.
func (SourceType) Values() []string { return []string{"radarr", "sonarr"} }

// ServerType is the program a media server is.
type ServerType string

// Values lists the types.
func (ServerType) Values() []string { return []string{"jellyfin", "plex"} }

// ServerID names one media server, as a SourceID names a source.
type ServerID string

// Bytes bounds a ServerID.
func (ServerID) Bytes() (lo, hi int) { return 1, media.MaxID }

// URL is an address of another program: http or https, with no user name, query
// or fragment.
type URL string

// Bytes bounds a URL; an empty one is no address.
func (URL) Bytes() (lo, hi int) { return 0, 2048 }

// FolderPath is an absolute path in a path mapping.
type FolderPath string

// Bytes bounds a FolderPath by the system's path limit.
func (FolderPath) Bytes() (lo, hi int) { return 1, 4096 }

// PathMappings are the folders another program knows by other paths.
type PathMappings []PathMappingDoc

// Count bounds PathMappings.
func (PathMappings) Count() (lo, hi int) { return 0, 32 }

// PathMappingDoc says that what the other program calls From is To here.
type PathMappingDoc struct {
	From FolderPath `json:"from"`
	To   FolderPath `json:"to"`
}

// TagLabel is a label titles carry in a source.
type TagLabel string

// Bytes bounds a TagLabel.
func (TagLabel) Bytes() (lo, hi int) { return 1, 64 }

// TagLabels are the labels whose titles are left out.
type TagLabels []TagLabel

// Count bounds TagLabels.
func (TagLabels) Count() (lo, hi int) { return 0, 32 }

// SourceSettings is a media source as a person sets it up. PublicURL is where
// their browser reaches it, empty for URL. ExcludeTags is left out while nobody
// chose any, and then the label subflux-exclude counts.
type SourceSettings struct {
	ExcludeTags  *TagLabels   `json:"exclude_tags,omitempty"`
	Type         SourceType   `json:"type"`
	URL          URL          `json:"url"`
	PublicURL    URL          `json:"public_url,omitempty"`
	PathMappings PathMappings `json:"path_mappings"`
	Enabled      bool         `json:"enabled"`
}

// SourceAddRequest is a new source and the name it gets, which it keeps.
type SourceAddRequest struct {
	ID     media.SourceID  `json:"id"`
	APIKey httpwire.Secret `json:"api_key"`
	SourceSettings
}

// SourceSaveRequest is a source as it is to be. Without a key the stored one
// stays.
type SourceSaveRequest struct {
	APIKey httpwire.Secret `json:"api_key,omitzero"`
	SourceSettings
}

// SourceTestRequest is a source to try, stored or not. Without a key the one
// stored for ID is used.
type SourceTestRequest struct {
	ID     media.SourceID  `json:"id,omitempty"`
	APIKey httpwire.Secret `json:"api_key,omitzero"`
	SourceSettings
}

// KeyState says whether a stored key can be used, never what it is.
type KeyState string

// Values lists the states: again is a key that a person has to give once more,
// after a restore or because the file that opens it is lost.
func (KeyState) Values() []string { return []string{string(settings.Usable), string(settings.Again)} }

// SourceSettingsDoc is a source as it is stored. OnlyHere is how many titles no
// other source has: they leave the library with it.
type SourceSettingsDoc struct {
	ReadWholeAt *time.Time     `json:"read_whole_at,omitempty"`
	ID          media.SourceID `json:"id"`
	Tag         string         `json:"tag"`
	APIKey      KeyState       `json:"api_key"`
	SourceSettings
	OnlyHere Count `json:"only_here"`
}

// ServerSettings is a media server as a person sets it up.
type ServerSettings struct {
	Type         ServerType   `json:"type"`
	URL          URL          `json:"url"`
	PathMappings PathMappings `json:"path_mappings"`
	Enabled      bool         `json:"enabled"`
}

// ServerAddRequest is a new media server and the name it gets, which it keeps.
type ServerAddRequest struct {
	ID     ServerID        `json:"id"`
	APIKey httpwire.Secret `json:"api_key"`
	ServerSettings
}

// ServerSaveRequest is a media server as it is to be. Without a key the stored
// one stays.
type ServerSaveRequest struct {
	APIKey httpwire.Secret `json:"api_key,omitzero"`
	ServerSettings
}

// ServerTestRequest is a media server to try, stored or not. Without a key the
// one stored for ID is used.
type ServerTestRequest struct {
	ID     ServerID        `json:"id,omitempty"`
	APIKey httpwire.Secret `json:"api_key,omitzero"`
	ServerSettings
}

// ServerSettingsDoc is a media server as it is stored.
type ServerSettingsDoc struct {
	ID     ServerID `json:"id"`
	Tag    string   `json:"tag"`
	APIKey KeyState `json:"api_key"`
	ServerSettings
}

// ServerParams is the {server} path parameter.
type ServerParams struct {
	Server ServerID `json:"server"`
}

// AddedDoc is what was added, with the tag to save it under.
type AddedDoc struct {
	ID  string `json:"id"`
	Tag string `json:"tag"`
}

// TestDoc says whether a connection works. Message is subflux's own sentence for
// a person and never repeats what the other program said.
type TestDoc struct {
	Reason  TestReason `json:"reason,omitempty"`
	Message string     `json:"message,omitempty"`
	OK      bool       `json:"ok"`
}

// TestReason is why a connection does not work.
type TestReason string

// The reasons.
const (
	TestUnreachable  TestReason = "unreachable"
	TestUnauthorized TestReason = "unauthorized"
	TestNotFound     TestReason = "not_found"
	TestAnswer       TestReason = "unusable_answer"
	TestUnsupported  TestReason = "unsupported"
	TestFolders      TestReason = "folders_do_not_match"
	TestKey          TestReason = "key_unusable"
)

// Values lists the reasons.
func (TestReason) Values() []string {
	return []string{
		string(TestUnreachable), string(TestUnauthorized), string(TestNotFound), string(TestAnswer), string(TestUnsupported), string(TestFolders), string(TestKey),
	}
}

const (
	sourceUnknown   errcode.Code = "source_unknown"
	serverUnknown   errcode.Code = "media_server_unknown"
	connectionsFull errcode.Code = "connections_full"

	sourcePath = "/sources/{source}"
	serverPath = "/media-servers/{server}"
)

func connectionOwners() []*httpwire.Owner { return []*httpwire.Owner{storewire.Owner()} }

func connectionRows() []httpwire.Endpoint {
	source, server := reflect.TypeFor[SourceParams](), reflect.TypeFor[ServerParams]()
	return []httpwire.Endpoint{
		{
			Name: "sources.get", Method: http.MethodGet, Path: sourcePath, Access: right(access.RightConnections),
			Params: source, Response: reflect.TypeFor[SourceSettingsDoc](), Codes: []errcode.Code{sourceUnknown}, Owners: connectionOwners(),
			Summary: "How a source is set up", Description: "Everything about one source but its API key, of which it says whether it is there. only_here counts the titles no other source has. Send tag as If-Match when you save or delete the source.",
		},
		{
			Name: "sources.create", Method: http.MethodPost, Path: "/sources", Keyed: true, Status: http.StatusCreated, Access: right(access.RightConnections),
			Request: reflect.TypeFor[SourceAddRequest](), Response: reflect.TypeFor[AddedDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, connectionsFull}, Owners: connectionOwners(),
			Summary: "Add a source", Description: "Stores a Sonarr or Radarr and starts to read it at once, without waiting for it: sources.list says what came of that. The name you give it as id stays, and there can be 16 sources.",
		},
		{
			Name: "sources.save", Method: http.MethodPut, Path: sourcePath, IfMatch: true, Access: right(access.RightConnections),
			Params: source, Request: reflect.TypeFor[SourceSaveRequest](), Response: reflect.TypeFor[SourceSettingsDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, sourceUnknown, statedb.FieldAddressFirst}, Owners: connectionOwners(),
			Summary: "Change a source", Description: "Saves the source whole; without an api_key the stored one stays, also under another address. Another address or key can mean another installation, so the source is read whole again before anything is written for its titles. Change the address and the path mappings one after the other: both at once is address_first at path_mappings. The type cannot change.",
		},
		{
			Name: "sources.delete", Method: http.MethodDelete, Path: sourcePath, IfMatch: true, Gone: sourceUnknown, Access: right(access.RightConnections),
			Params: source, Codes: []errcode.Code{sourceUnknown}, Owners: connectionOwners(),
			Summary: "Remove a source", Description: "Forgets the source and takes the titles only it has out of the library; only_here in sources.get counts them. Every subtitle file stays where it is. What people marked or chose for those titles is kept for 30 days, in case the source comes back.",
		},
		{
			Name: "sources.test", Method: http.MethodPost, Path: "/sources/test", Access: right(access.RightConnections),
			Request: reflect.TypeFor[SourceTestRequest](), Response: reflect.TypeFor[TestDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, sourceUnknown}, Owners: connectionOwners(),
			Summary: "Try a source", Description: "Asks the source you describe who it is and says whether subflux can work with it. Saves nothing. To try a stored source with changes, send its id and leave out api_key: the stored key is used. It is a POST because a key does not belong into an address.",
		},
		{
			Name: "media_servers.get", Method: http.MethodGet, Path: serverPath, Access: right(access.RightConnections),
			Params: server, Response: reflect.TypeFor[ServerSettingsDoc](), Codes: []errcode.Code{serverUnknown}, Owners: connectionOwners(),
			Summary: "How a media server is set up", Description: "Everything about one media server but its key, of which it says whether it is there. Send tag as If-Match when you save or delete it.",
		},
		{
			Name: "media_servers.create", Method: http.MethodPost, Path: "/media-servers", Keyed: true, Status: http.StatusCreated, Access: right(access.RightConnections),
			Request: reflect.TypeFor[ServerAddRequest](), Response: reflect.TypeFor[AddedDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, connectionsFull}, Owners: connectionOwners(),
			Summary: "Add a media server", Description: "Stores a Plex or Jellyfin, which subflux asks to look again at each video it writes a subtitle for. The name you give it as id stays, and there can be 8 media servers. For Plex, api_key is the token.",
		},
		{
			Name: "media_servers.save", Method: http.MethodPut, Path: serverPath, IfMatch: true, Access: right(access.RightConnections),
			Params: server, Request: reflect.TypeFor[ServerSaveRequest](), Response: reflect.TypeFor[ServerSettingsDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, serverUnknown}, Owners: connectionOwners(),
			Summary: "Change a media server", Description: "Saves the media server whole; without an api_key the stored one stays, also under another address. The type cannot change.",
		},
		{
			Name: "media_servers.delete", Method: http.MethodDelete, Path: serverPath, IfMatch: true, Gone: serverUnknown, Access: right(access.RightConnections),
			Params: server, Codes: []errcode.Code{serverUnknown}, Owners: connectionOwners(),
			Summary: "Remove a media server", Description: "Forgets the media server. Nothing changes in its library.",
		},
		{
			Name: "media_servers.test", Method: http.MethodPost, Path: "/media-servers/test", Access: right(access.RightConnections),
			Request: reflect.TypeFor[ServerTestRequest](), Response: reflect.TypeFor[TestDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, serverUnknown}, Owners: connectionOwners(),
			Summary: "Try a media server", Description: "Reads the library folders of the media server you describe and says whether subflux finds its own media folders among them. Saves nothing. To try a stored one with changes, send its id and leave out api_key: the stored key is used.",
		},
	}
}
