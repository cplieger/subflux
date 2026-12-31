package embedded

import (
	"fmt"
	"slices"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/sqlitestore/settings"
)

// The names Probe stores for the formats it knows.
const (
	codecSRT      = "srt"
	codecASS      = "ass"
	codecSSA      = "ssa"
	codecWebVTT   = "webvtt"
	codecMovText  = "mov_text"
	codecPGS      = "pgs"
	codecVobSub   = "vobsub"
	codecDVBSub   = "dvbsub"
	codecTeletext = "teletext"
	codecCEA608   = "cea608"
	codecTTML     = "ttml"
)

// Codecs is ignore_codecs' closed value set; defaultIgnored is the
// section's default, the two picture formats.
var (
	Codecs = []string{
		codecSRT, codecASS, codecSSA, codecWebVTT, codecMovText, codecPGS,
		codecVobSub, codecDVBSub, codecTeletext, codecCEA608, codecTTML,
	}
	defaultIgnored = []string{codecPGS, codecVobSub}
	// TextCodecs can serve as a sync reference; the image's ffmpeg decodes each.
	TextCodecs = []string{codecSRT, codecASS, codecSSA, codecWebVTT, codecMovText}
)

// maxTitleBytes bounds the track title Probe stores and reads.
const maxTitleBytes = 256

// Config is the embedded_subtitles section.
type Config struct {
	// IgnoreCodecs are the formats whose tracks count toward no coverage.
	IgnoreCodecs []string `json:"ignore_codecs"`
}

// NewSection is the embedded_subtitles section.
func NewSection() *settings.Section[Config] {
	const field = "ignore_codecs"
	return &settings.Section[Config]{
		Name:    "embedded_subtitles",
		Default: func() Config { return Config{IgnoreCodecs: slices.Clone(defaultIgnored)} },
		Check: func(f settings.Findings, c Config) {
			for i, codec := range c.IgnoreCodecs {
				at := fmt.Sprintf("%s[%d]", field, i)
				switch {
				case !slices.Contains(Codecs, codec):
					f.Refuse(at, errcode.FieldEnum, field)
				case slices.Contains(c.IgnoreCodecs[:i], codec):
					f.Refuse(at, errcode.FieldDuplicate, field)
				}
			}
		},
	}
}
