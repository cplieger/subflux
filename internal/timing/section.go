package timing

import "github.com/cplieger/go/sqlitestore/settings"

// Config is the timing section. It has no confidence setting: the reference
// and audio gates sit on different measures, so one number would gate one of
// them wrongly.
type Config struct {
	// Sync re-times each downloaded subtitle against a track in the video.
	Sync bool `json:"sync"`
	// AudioFallback tries the video's speech when no track can verify it.
	AudioFallback bool `json:"audio_fallback"`
}

// NewSection is the timing section.
func NewSection() *settings.Section[Config] {
	return &settings.Section[Config]{Name: "timing", Default: func() Config { return Config{Sync: true} }}
}
