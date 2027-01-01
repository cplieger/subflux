package wirespec

import (
	"net/http"
	"reflect"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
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
// or fragment. For a media server it can also be the address that a browser shows on
// the page of the server itself.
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
	TestLogin        TestReason = "login_incomplete"
	TestPaused       TestReason = "asked_too_often"
)

// Values lists the reasons.
func (TestReason) Values() []string {
	return []string{
		string(TestUnreachable), string(TestUnauthorized), string(TestNotFound), string(TestAnswer), string(TestUnsupported), string(TestFolders), string(TestKey),
		string(TestLogin), string(TestPaused),
	}
}

// SiteID names a subtitle site.
type SiteID string

// Bytes bounds a SiteID.
func (SiteID) Bytes() (lo, hi int) { return 1, 32 }

// SiteParams is the {site} path parameter.
type SiteParams struct {
	Site SiteID `json:"site"`
}

// SiteLogin is what a person needs at a site.
type SiteLogin string

// The logins.
const (
	SiteNoLogin  SiteLogin = "none"
	SiteKey      SiteLogin = "api_key"
	SiteUserKey  SiteLogin = "username_and_api_key"
	SitePassword SiteLogin = "username_password_and_api_key"
)

// Values lists the logins.
func (SiteLogin) Values() []string {
	return []string{string(SiteNoLogin), string(SiteKey), string(SiteUserKey), string(SitePassword)}
}

// SiteDoc is one subtitle site. Complete says that it has all of its Login, and
// HasOptions that it takes the options of a search.
type SiteDoc struct {
	Condition  *Condition        `json:"condition"`
	Downloads  *SiteDownloadsDoc `json:"downloads,omitempty"` // absent until the site has said it
	ID         SiteID            `json:"id"`
	Summary    string            `json:"summary"`
	Login      SiteLogin         `json:"login"`
	CreditText string            `json:"credit_text,omitempty"`
	CreditURL  string            `json:"credit_url,omitempty"`
	Priority   Count             `json:"priority"`
	Enabled    bool              `json:"enabled"`
	Complete   bool              `json:"complete"`
	HasOptions bool              `json:"has_options"`
}

// SiteDownloadsDoc is how many downloads of a day a site still gives.
type SiteDownloadsDoc struct {
	Until time.Time `json:"until"` // when a new day begins there
	Left  Count     `json:"left"`
	Of    Count     `json:"of"`
}

// SiteSecrets are the secrets of a site; which of them it takes says its Login.
type SiteSecrets struct {
	Password httpwire.Secret `json:"password,omitzero"`
	APIKey   httpwire.Secret `json:"api_key,omitzero"`
}

// TokenSecret is the secret of the metadata section.
type TokenSecret struct {
	Token httpwire.Secret `json:"tmdb_token,omitzero"`
}

// ClientSecret is the secret of the login service.
type ClientSecret struct {
	Secret httpwire.Secret `json:"client_secret,omitzero"`
}

// KeySecret is the secret of a site that asks for no password.
type KeySecret struct {
	APIKey httpwire.Secret `json:"api_key,omitzero"`
}

// SiteSettingsDoc is a site as it is stored.
type SiteSettingsDoc = settingsapi.View[provider.Site]

// MetadataSaveRequest is the metadata section as it is to be.
type MetadataSaveRequest = settingsapi.Save[tmdbcatalogue.Metadata, TokenSecret]

// SiteSaveRequest is a site as it is to be.
type SiteSaveRequest = settingsapi.Save[provider.Site, SiteSecrets]

// Retarget is the action of a call that sends a stored key to another address.
const Retarget = "secret_retarget"

var retarget = []string{Retarget}

const (
	siteUnknown     errcode.Code = "site_unknown"
	sourceUnknown   errcode.Code = "source_unknown"
	serverUnknown   errcode.Code = "media_server_unknown"
	connectionsFull errcode.Code = "connections_full"

	sourcePath = "/sources/{source}"
	serverPath = "/media-servers/{server}"
)

func secretOwners() []*httpwire.Owner {
	return []*httpwire.Owner{settingsapi.Owner(), storewire.Owner()}
}

func connectionOwners() []*httpwire.Owner { return []*httpwire.Owner{storewire.Owner()} }

func connectionRows() []httpwire.Endpoint {
	source, server := reflect.TypeFor[SourceParams](), reflect.TypeFor[ServerParams]()
	site := reflect.TypeFor[SiteParams]()
	return []httpwire.Endpoint{
		{
			Name: "sites.list", Method: http.MethodGet, Path: "/sites", Access: Right(access.RightView), Changes: []string{ListSetup, ListStatus, ListHistory}, List: true,
			Query: reflect.TypeFor[ListQuery](), Response: reflect.TypeFor[httpwire.List[SiteDoc]](), Owners: connectionOwners(),
			Summary: "Subtitle sites", Description: "Every site subflux knows, switched on or off, what a login there takes, whether it has one, and its condition if it has one. downloads is how many it still gives until a new day begins there, for a site that says so with each download: OpenSubtitles does. It is absent until the first download after a start or a save, and after one the site refused. A site that is on without its login is not searched.",
		},
		{
			Name: "sites.get", Method: http.MethodGet, Path: "/sites/{site}", Access: Right(access.RightConnections), Changes: []string{ListSetup},
			Params: site, Response: reflect.TypeFor[SiteSettingsDoc](), Codes: []errcode.Code{siteUnknown}, Owners: secretOwners(),
			Summary: "How a site is set up", Description: "Everything about one site but its secrets, of which it says how each is. Send tag as If-Match when you save it.",
		},
		{
			Name: "sites.save", Method: http.MethodPut, Path: "/sites/{site}", IfMatch: true, Access: Right(access.RightConnections),
			Params: site, Request: reflect.TypeFor[SiteSaveRequest](), Response: reflect.TypeFor[SiteSettingsDoc](),
			Codes: []errcode.Code{httpwire.CodeInvalidBody, settings.FieldOpenSecret, siteUnknown}, Owners: secretOwners(),
			Summary: "Change a site", Description: "Saves the site whole. A secret that is left out or empty stays, and clear removes one. With another user name the stored password is asked for again. The site with the lower priority wins between equally good subtitles.",
		},
		{
			Name: "sites.test", Method: http.MethodPost, Path: "/sites/{site}/test", Access: Right(access.RightConnections),
			Params: site, Request: reflect.TypeFor[SiteSaveRequest](), Response: reflect.TypeFor[TestDoc](),
			Codes: []errcode.Code{httpwire.CodeInvalidBody, settings.FieldOpenSecret, siteUnknown}, Owners: secretOwners(),
			Summary: "Try a site", Description: "Signs in at the site as you describe it and says whether that works. Saves nothing. A secret you leave out is the stored one.",
		},
		{
			Name: "sites.resume", Method: http.MethodPost, Path: "/sites/{site}/resume", Access: Right(access.RightConnections),
			Params: site, Codes: []errcode.Code{siteUnknown},
			Summary: "End a site's rest", Description: "subflux leaves a site alone for an hour after five failures, and for some minutes after it has refused its key. This ends both, so the next search asks the site again. A pause that the site itself has asked for stays. A site that has refused its key three times stays off until it is saved with another one or passes sites.test.",
		},
		{
			Name: "settings.metadata.test", Method: http.MethodPost, Path: "/settings/metadata/test", Access: Right(access.RightSettings),
			Request: reflect.TypeFor[MetadataSaveRequest](), Response: reflect.TypeFor[TestDoc](),
			Codes: []errcode.Code{httpwire.CodeInvalidBody, settings.FieldOpenSecret}, Owners: secretOwners(),
			Summary: "Try the TMDB token", Description: "Asks TMDB whether it takes the token and says so. Saves nothing. A token you leave out is the stored one.",
		},
		{
			Name: "sources.get", Method: http.MethodGet, Path: sourcePath, Access: Right(access.RightConnections), Changes: []string{ListSetup, ListLibrary},
			Params: source, Response: reflect.TypeFor[SourceSettingsDoc](), Codes: []errcode.Code{sourceUnknown}, Owners: connectionOwners(),
			Summary: "How a source is set up", Description: "Everything about one source but its API key, of which it says whether it is there. only_here counts the titles no other source has. Send tag as If-Match when you save or delete the source.",
		},
		{
			Name: "sources.create", Method: http.MethodPost, Path: "/sources", Keyed: true, Status: http.StatusCreated, Access: Right(access.RightConnections),
			Request: reflect.TypeFor[SourceAddRequest](), Response: reflect.TypeFor[AddedDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, connectionsFull}, Owners: secretOwners(),
			Summary: "Add a source", Description: "Stores a Sonarr or Radarr and starts to read it at once, without waiting for it: sources.list says what came of that. One that does not answer is stored all the same, so try it with sources.test first. The name you give it as id stays, and there can be 16 sources.",
		},
		{
			Name: "sources.save", Method: http.MethodPut, Path: sourcePath, IfMatch: true, Access: Right(access.RightConnections), PersonActions: retarget,
			Params: source, Request: reflect.TypeFor[SourceSaveRequest](), Response: reflect.TypeFor[SourceSettingsDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, sourceUnknown, statedb.FieldAddressFirst}, Owners: secretOwners(),
			Summary: "Change a source", Description: "Saves the source whole; without an api_key the stored one stays. With another url the api_key has to be given again, except by an owner who has just signed in. Another address or key can mean another installation, so the source is read whole again, and nothing is written for a title before the source has told that it is the same installation, or has named the title again. Change the address and the path mappings one after the other: both at once is address_first at path_mappings. The type cannot change.",
		},
		{
			Name: "sources.delete", Method: http.MethodDelete, Path: sourcePath, IfMatch: true, Gone: sourceUnknown, Access: Right(access.RightConnections),
			Params: source, Codes: []errcode.Code{sourceUnknown}, Owners: connectionOwners(),
			Summary: "Remove a source", Description: "Forgets the source and takes the titles only it has out of the library; only_here in sources.get counts them. Every subtitle file stays where it is. What people marked or chose for those titles is kept, and counts again when a source has them again.",
		},
		{
			Name: "sources.test", Method: http.MethodPost, Path: "/sources/test", Access: Right(access.RightConnections), PersonActions: retarget,
			Request: reflect.TypeFor[SourceTestRequest](), Response: reflect.TypeFor[TestDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, sourceUnknown}, Owners: connectionOwners(),
			Summary: "Try a source", Description: "Asks the source you describe who it is and says whether subflux can work with it. Saves nothing. To try a stored source with changes, send its id and leave out api_key: the stored key is used. With another url that is for an owner who has just signed in; everybody else sends the api_key. It is a POST because a key does not belong into an address.",
		},
		{
			Name: "media_servers.get", Method: http.MethodGet, Path: serverPath, Access: Right(access.RightConnections), Changes: []string{ListSetup},
			Params: server, Response: reflect.TypeFor[ServerSettingsDoc](), Codes: []errcode.Code{serverUnknown}, Owners: connectionOwners(),
			Summary: "How a media server is set up", Description: "Everything about one media server but its key, of which it says whether it is there. Send tag as If-Match when you save or delete it.",
		},
		{
			Name: "media_servers.create", Method: http.MethodPost, Path: "/media-servers", Keyed: true, Status: http.StatusCreated, Access: Right(access.RightConnections),
			Request: reflect.TypeFor[ServerAddRequest](), Response: reflect.TypeFor[AddedDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, connectionsFull}, Owners: secretOwners(),
			Summary: "Add a media server", Description: "Stores a Plex or Jellyfin, which subflux asks to look again at each video it writes a subtitle for. One that does not answer is stored all the same, so try it with media_servers.test first. The name you give it as id stays, and there can be 8 media servers. For Plex, api_key is the token.",
		},
		{
			Name: "media_servers.save", Method: http.MethodPut, Path: serverPath, IfMatch: true, Access: Right(access.RightConnections), PersonActions: retarget,
			Params: server, Request: reflect.TypeFor[ServerSaveRequest](), Response: reflect.TypeFor[ServerSettingsDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, serverUnknown}, Owners: secretOwners(),
			Summary: "Change a media server", Description: "Saves the media server whole; without an api_key the stored one stays. With another url the api_key has to be given again, except by an owner who has just signed in. The type cannot change.",
		},
		{
			Name: "media_servers.delete", Method: http.MethodDelete, Path: serverPath, IfMatch: true, Gone: serverUnknown, Access: Right(access.RightConnections),
			Params: server, Codes: []errcode.Code{serverUnknown}, Owners: connectionOwners(),
			Summary: "Remove a media server", Description: "Forgets the media server. Nothing changes in its library.",
		},
		{
			Name: "media_servers.test", Method: http.MethodPost, Path: "/media-servers/test", Access: Right(access.RightConnections), PersonActions: retarget,
			Request: reflect.TypeFor[ServerTestRequest](), Response: reflect.TypeFor[TestDoc](), Codes: []errcode.Code{httpwire.CodeInvalidBody, serverUnknown}, Owners: connectionOwners(),
			Summary: "Try a media server", Description: "Reads the library folders of the media server you describe and says whether subflux finds its own media folders among them. Saves nothing. To try a stored one with changes, send its id and leave out api_key: the stored key is used. With another url that is for an owner who has just signed in; everybody else sends the api_key.",
		},
	}
}
