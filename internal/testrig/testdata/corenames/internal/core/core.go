package core

// Refresh asks Plex to look again.

import (
	_ "example.com/corenames/internal/mediaserver/jellyfin/wire"
	plex "example.com/corenames/internal/mediaserver/plex"
)

// Complex sums; the plexapi client is not named here.
const word = "a Jellyfin server"

var raw = `Emby
`

// jellyfin's call
func use() string { return plex.Kind + word + raw }
