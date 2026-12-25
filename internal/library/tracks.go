package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/cplieger/go/textsafe"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg"
)

// maxTitle is how much of a track's title is kept.
const maxTitle = 256

// codecs are the names of text formats as the settings write them, by ffprobe's.
var codecs = map[string]string{
	"subrip": "srt", "hdmv_pgs_subtitle": "pgs", "dvd_subtitle": "vobsub", "dvb_subtitle": "dvbsub",
	"dvb_teletext": "teletext", "eia_608": "cea608", "text": "mov_text",
}

// ReadTracks looks into a video if nobody did since it changed. A look that
// failed says nothing of what is inside, so it is not kept.
func (l *Library) ReadTracks(ctx context.Context, video string) error {
	f, v, err := l.disk.Open(video)
	if err != nil {
		return err
	}
	defer f.Close()
	_, known, err := l.store.TracksOf(ctx, video, v)
	if err != nil || known {
		return err
	}
	streams, err := l.probe(ctx, f)
	if err != nil {
		return fmt.Errorf("look into a video: %w", err)
	}
	t := store.Tracks{Version: v}
	for i := range streams {
		switch s := &streams[i]; s.Type {
		case "video":
			if t.FPS == 0 {
				t.FPS = s.FrameRate
			}
		case "audio", "subtitle":
			t.List = append(t.List, trackOf(s))
		}
	}
	return l.store.SetTracks(ctx, video, &t)
}

func trackOf(s *ffmpeg.Stream) store.Track {
	t := store.Track{Index: s.Index, Codec: s.Codec, Title: textsafe.CapBytes(s.Title, maxTitle), Sound: s.Type == "audio"}
	if name := codecs[s.Codec]; name != "" {
		t.Codec = name
	}
	tag, _ := language.Parse(strings.TrimSpace(s.Language))
	if tag != (language.Tag{}) {
		tag = language.RefineFromTitle(tag, t.Title)
	}
	t.Lang = tag.String()
	if t.Sound {
		t.Silent = strings.EqualFold(strings.TrimSpace(s.Language), "zxx") // no linguistic content
		return t
	}
	flags := language.ReadFlags(t.Title)
	switch {
	case flags.Forced || s.Forced:
		t.Kind = Forced
	case flags.HI || s.HearingImpaired:
		t.Kind = SDH
	}
	return t
}
