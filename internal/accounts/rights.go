package accounts

import (
	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
)

// The rights only subflux has. The others are access's.
const (
	RightWatch           = "watch"
	RightGetSubtitles    = "get_subtitles"
	RightDeleteSubtitles = "delete_subtitles"
)

// Rights is what a person and an API key may do, in the order a form shows it.
func Rights() []account.Right {
	return []account.Right{
		{Name: access.RightView, Allows: "See your films and episodes, which subtitles are missing, what subflux did, and when backups are made."},
		{Name: RightWatch, Label: "Watch the videos", Allows: "Play pieces of your films and episodes, for fitting a subtitle."},
		{Name: RightGetSubtitles, Label: "Find and download subtitles", Allows: "Search the subtitle sites, download, upload a file of your own, correct the timing and lock a subtitle. Uses up the daily numbers of the sites."},
		{Name: RightDeleteSubtitles, Label: "Delete subtitles", Allows: "Remove subtitle files from the disk for good, also files subflux did not write."},
		{Name: access.RightSettings, Allows: "Languages, timetable and timing; read all videos again, check the store, start a backup."},
		{Name: access.RightConnections, Allows: "Addresses and keys of the media sources, the media servers and the subtitle sites. Whoever reads the key of a source, such as Sonarr, can delete films with it."},
		{Name: access.RightUsers, Allows: "Invite, change and remove people who do not have this permission themselves. Bring a backup back, which replaces everything."},
		{Name: access.RightAPIKeys},
	}
}
