package search

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cplieger/subflux/internal/langcode"
	"github.com/cplieger/subflux/internal/subflux"
	"github.com/cplieger/subflux/internal/subtitleext"
	"github.com/cplieger/subflux/internal/subtitlefile"
)

// detectExisting scans for existing subtitles around a video file: the
// injected TrackDetector for embedded tracks (with HI/forced flags) and a
// filesystem glob for external subtitle files.
//
// A detector failure is returned alongside the PARTIAL result (external
// subs are still scanned) so the caller can continue fail-open while
// keeping "error" distinguishable from "no tracks" — the engine's error
// policy (WARN + metric + coverage-replacement skip) lives in
// Engine.detectExistingObserved.
func detectExisting(ctx context.Context, videoPath string, detector TrackDetector, ignoredCodecs map[string]bool) (existingSubs, error) {
	var result existingSubs
	result.IgnoredCodecs = ignoredCodecs

	if videoPath == "" {
		return result, nil
	}

	detectErr := detectEmbeddedTracks(ctx, videoPath, detector, &result)
	scanExternalSubs(videoPath, &result)

	return result, detectErr
}

// detectEmbeddedTracks runs the track detector and populates result.Embedded.
// Returns the detector error, if any; the result is left without embedded
// tracks in that case.
func detectEmbeddedTracks(ctx context.Context, videoPath string, detector TrackDetector, result *existingSubs) error {
	tracks, err := detector.DetectTracks(ctx, videoPath)
	if err != nil {
		return err
	}
	for _, t := range tracks {
		result.Embedded = append(result.Embedded, embeddedSub{
			Lang:   t.Lang,
			HI:     t.HearingImpaired,
			Forced: t.Forced,
			Codec:  t.Codec,
		})
	}
	if len(tracks) > 0 {
		langs := make([]string, len(tracks))
		for i, t := range tracks {
			tag := t.Lang
			if t.HearingImpaired {
				tag += "(hi)"
			}
			if t.Forced {
				tag += "(forced)"
			}
			langs[i] = tag
		}
		slog.Debug("embedded tracks found",
			"count", len(tracks), "langs", langs)
	}
	return nil
}

// addressed is sub with "pt-BR" and "pob" in its name read as "pb". Beside one that
// is "pb" already they stay as written, for two under one address could not be
// told apart.
func (e *existingSubs) addressed(sub externalSub) externalSub {
	as := sub
	as.Lang = langcode.BrazilianPortuguese
	if langcode.Canonical(sub.Lang) != as.Lang || slices.ContainsFunc(e.External, as.sameAddress) {
		return sub
	}
	return as
}

// scanExternalSubs finds external subtitle files on disk and populates result.External.
// The recognized extensions come from the subtitle-extension authority's
// onDisk capability view (internal/subtitleext).
func scanExternalSubs(videoPath string, result *existingSubs) {
	base := strings.TrimSuffix(videoPath, filepath.Ext(videoPath))
	escapedBase := globEscape(base)
	pattern := escapedBase + ".*"
	allMatches, err := filepath.Glob(pattern)
	if err != nil {
		slog.Debug("glob pattern error", "pattern", pattern, "error", err)
		return
	}
	for _, match := range allMatches {
		ext := strings.ToLower(filepath.Ext(match))
		if !subtitleext.OnDisk(ext) {
			continue
		}
		sub := parseExternalSubPath(match, base, ext)
		if sub.Lang == "" {
			continue
		}
		result.External = append(result.External, result.addressed(sub))
	}
	if len(result.External) > 0 {
		langs := make([]string, len(result.External))
		for i, s := range result.External {
			tag := s.Lang
			if s.HI {
				tag += "(hi)"
			}
			if s.Forced {
				tag += "(forced)"
			}
			langs[i] = tag
		}
		slog.Debug("external subtitles found",
			"count", len(result.External), "langs", langs)
	}
}

// existingToSubtitleFiles converts detected subtitles into the flat
// SubtitleFile records stored in the DB for coverage tracking.
func existingToSubtitleFiles(existing existingSubs) []subflux.SubtitleFile {
	type embKey struct {
		lang    string
		variant subflux.Variant
		codec   string
	}
	seenEmb := make(map[embKey]bool)
	out := make([]subflux.SubtitleFile, 0,
		len(existing.Embedded)+len(existing.External))
	for _, emb := range existing.Embedded {
		k := embKey{emb.Lang, subtitlefile.VariantFromFlags(subtitlefile.Tags{HearingImpaired: emb.HI, Forced: emb.Forced}), emb.Codec}
		if seenEmb[k] {
			continue
		}
		seenEmb[k] = true
		out = append(out, subflux.SubtitleFile{
			Language: k.lang,
			Variant:  k.variant,
			Source:   subflux.SourceEmbedded,
			Codec:    emb.Codec,
		})
	}
	for _, ext := range existing.External {
		out = append(out, subflux.SubtitleFile{
			Language: ext.Lang,
			Variant:  subtitlefile.VariantFromFlags(subtitlefile.Tags{HearingImpaired: ext.HI, Forced: ext.Forced}),
			Source:   sourceExternal,
			Path:     ext.Path,
		})
	}
	return out
}
