// Package mediaserver is subflux's view of the media servers that play a
// library: it asks each to re-read a video subflux wrote subtitles for, and
// reads back how each labels the subtitles beside a video.
package mediaserver

import "github.com/cplieger/subflux/internal/language"

// Label is how one server labels one sidecar subtitle of a video. File is
// the sidecar's base name, "" when the server names no file.
type Label struct {
	File                 string
	LanguageTag, Display string
	Flags                language.Flags
}

// ServerLabels is one server's answer for a video: Labels when it answered,
// NotHeld when it holds no item at the video's path, Err otherwise.
type ServerLabels struct {
	Server  string
	Err     string
	Labels  []Label
	NotHeld bool
}
