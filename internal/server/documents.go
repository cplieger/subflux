package server

import (
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirespec"
)

// The functions here word one thing each as its document.

func rootDoc(r *statedb.RootRow) wirespec.RootDoc {
	return wirespec.RootDoc{
		Key: r.Key, Kind: r.Root.Native.Kind, Source: r.Source, Title: r.Root.Title, Year: wirespec.Count(r.Root.Year), Link: r.Root.Link,
		AltTitles: r.Root.AltTitles, External: externalDoc(r.Root.External), Counts: each(r.Counts, countDoc), HasHistory: r.HasHistory,
		OwnLanguages: r.Own, OriginalLang: r.Original, Excluded: r.Excluded, TagLabels: append([]string{}, r.Labels...), Order: orderDoc(&r.Root),
	}
}

// orderDoc is the order r's source lists a series in, nil for a movie.
func orderDoc(r *mediasource.Root) *wirespec.OrderDoc {
	if r.Native.Kind != media.Episode {
		return nil
	}
	return &wirespec.OrderDoc{ID: r.Order.ID, Label: r.Order.Label, Default: r.Order.KeyOrder}
}

func countDoc(c *statedb.CoverageCount) wirespec.CoverageCountDoc {
	return wirespec.CoverageCountDoc{
		Target: c.Target, TargetName: language.EnglishName(c.Target), Variant: c.Variant, Items: wirespec.Count(c.Items), Exact: wirespec.Count(c.Exact),
		Substitute: wirespec.Count(c.Substitute), Missing: wirespec.Count(c.Missing), Unknown: wirespec.Count(c.Unknown), Locked: wirespec.Count(c.Locked),
	}
}

func externalDoc(e media.ExternalIDs) wirespec.ExternalIDsDoc {
	return wirespec.ExternalIDsDoc{TVDB: wirespec.Serial(e.TVDB), TMDB: wirespec.Serial(e.TMDB), IMDb: wirespec.Serial(e.IMDb)} //nolint:gosec // G115: media.ValidExternalID bounds an id
}

func numberingDoc(n media.Numbering) wirespec.NumberingDoc {
	return wirespec.NumberingDoc{Scheme: n.Scheme, Season: wirespec.Count(n.Season), Episode: wirespec.Count(n.Episode)}
}

func itemRowDoc(r *statedb.ItemRow) wirespec.ItemRowDoc {
	n, own := r.Item.Numbering, r.Item.SeriesNumbering
	d := wirespec.ItemRowDoc{
		Key: r.Key, Title: r.Item.Title, Absolute: wirespec.Count(r.Item.Absolute), AirDate: r.Item.AirDate,
		Instance: r.Inst, Excluded: r.Item.Excluded, Coverage: each(r.Coverage, coverageDoc), HasHistory: r.HasHistory,
	}
	if !n.Foreign() {
		d.Numbering = new(numberingDoc(n))
	}
	if own != n {
		d.SourceNumbering = new(numberingDoc(own))
	}
	return d
}

func coverageDoc(c *statedb.CoverageRow) wirespec.CoverageDoc {
	var why search.WhyNot
	_ = why.UnmarshalText([]byte(c.LastRefusal)) // None for one an older version wrote
	return wirespec.CoverageDoc{
		Target: c.Target, TargetName: language.EnglishName(c.Target), Variant: c.Variant, Coverage: c.Coverage, Locked: c.Locked, LastRefusal: why,
	}
}

func claimant(c *statedb.Claimant) wirespec.ClaimantDoc {
	return wirespec.ClaimantDoc{Source: c.Source, Title: c.Title}
}

func unidentifiedDoc(r *statedb.UnidentifiedRow) wirespec.UnidentifiedDoc {
	d := wirespec.UnidentifiedDoc{
		Source: r.Source, Kind: r.Root.Native.Kind, Title: r.Root.Title, Year: wirespec.Count(r.Root.Year), Link: r.Root.Link, ItemTitle: r.Item.Title,
		Reason: r.Item.Unidentified, Others: each(r.Others, claimant),
	}
	if d.Reason == mediasource.ReasonNone {
		d.Reason = r.Root.Unidentified
	}
	if d.Kind == media.Episode && !r.Item.Unplaced {
		n := numberingDoc(r.Item.SeriesNumbering)
		d.Numbering = &n
	}
	return d
}

func historyDoc(d *statedb.Download) wirespec.HistoryDoc {
	doc := wirespec.HistoryDoc{
		ID: wirespec.Serial(d.ID),
		At: d.At, Target: d.Target, Variant: d.Variant, Refusal: wirespec.AttemptRefusal(d.Refusal), Items: d.Items, Provenance: provenanceDoc(&d.Provenance),
		Attempt: wirespec.Count(d.Attempt), Instance: d.Inst, Run: wirespec.Hex16(d.Run), Delivered: d.Delivered, Retimed: d.Retimed,
		Title: d.Title, Year: wirespec.Count(d.Year), OwnerID: wirespec.Owner(d.Account), Round: wirespec.Serial(d.Round),
	}
	if d.Replaced != nil {
		doc.Replaced, doc.ReplacedID = new(provenanceDoc(d.Replaced)), wirespec.Serial(d.ReplacedID)
	}
	return doc
}

func provenanceDoc(p *statedb.Provenance) wirespec.ProvenanceDoc {
	d := wirespec.ProvenanceDoc{
		Site: p.Provider, Release: p.Release, Manual: p.Manual, Uploaded: p.Uploaded, MachineTranslated: p.MachineTranslated,
		MatchedBy: p.MatchedBy, Fit: p.Fit, Facts: wirespec.FactsDoc(p.Facts),
	}
	if p.Timing != (timing.Outcome{}) {
		o := outcomeDoc(&p.Timing)
		d.Timing = &o
	}
	return d
}

func outcomeDoc(o *timing.Outcome) wirespec.OutcomeDoc {
	d := wirespec.OutcomeDoc{
		Confidence: o.Confidence, OffsetMs: wirespec.ShiftMs(o.OffsetMs), Method: o.Method, Verdict: o.Verdict,
	}
	if o.Decision != (timing.Decision{}) {
		c := wirespec.DecisionDoc(o.Decision)
		d.Decision = &c
	}
	return d
}

func each[T, D any](rows []T, doc func(*T) D) []D {
	out := make([]D, len(rows))
	for i := range rows {
		out[i] = doc(&rows[i])
	}
	return out
}

// fileDoc is f with what the store knows of it, rec, nil for a file not ours.
func fileDoc(f *mediawrite.Found, rec *statedb.FileRecord) wirespec.FileDoc {
	d := wirespec.FileDoc{
		Ref: wirespec.FileRefDoc{InstanceID: f.File.Inst(), Name: wirespec.FileName(f.Name)}, Tag: f.Tag,
		TagName: language.EnglishName(f.Tag), Flags: wirespec.FlagsDoc(f.Flags), Ordinal: wirespec.Count(f.Ordinal), Managed: f.Managed, BetterName: f.Better, SizeBytes: wirespec.Serial(f.Size),
	}
	if f.Expect == (mediawrite.Expectation{}) {
		d.Unreadable = true
	} else {
		d.Version = wirespec.FileTag(f.Expect)
	}
	if rec == nil {
		return d
	}
	d.Locked = rec.Locked
	if rec.Provenance != nil {
		p := provenanceDoc(rec.Provenance)
		d.Provenance = &p
	}
	if rec.Timing != nil {
		t := wirespec.FromTiming(rec.Timing)
		d.Timing = &t
	}
	return d
}
