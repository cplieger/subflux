package server

import (
	"context"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/wirespec"
)

func (s *server) candidates() []httpwire.Binding {
	return []httpwire.Binding{httpwire.Bind("instances.candidates", s.find)}
}

func (s *server) find(ctx context.Context, c httpwire.Call[wirespec.InstanceParams, none, wirespec.CandidatesRequest, none]) (list wirespec.CandidateList, err error) {
	active, ok := s.Active()
	if !ok {
		return list, errNotConfigured()
	}
	found, err := active.Search.Candidates(ctx, s.Caller(ctx).Owner, c.Params.Instance, c.Body.Target)
	if err != nil {
		return list, err
	}
	return wirespec.CandidateList{
		Until: time.Now().Add(search.HandleTTL).UTC(), Items: each(found.Candidates, candidateDoc), Providers: each(found.Providers, answerDoc), Total: wirespec.Count(found.Total),
	}, nil
}

func candidateDoc(c *search.Annotated) wirespec.CandidateDoc {
	return wirespec.CandidateDoc{
		Handle: c.Handle, Provider: string(c.Provider), Release: c.Release, Lang: c.Lang, LangName: language.EnglishName(c.Lang),
		Covers:    each(c.Covers, func(n *media.Numbering) wirespec.NumberingDoc { return numberingDoc(*n) }),
		Closeness: c.Grade.Closeness, Class: c.Grade.Class, Reason: c.Grade.Reason, Facts: wirespec.FactsDoc(c.Facts), Flags: wirespec.FlagsDoc(c.Flags),
		MatchedBy: c.MatchedBy, Fit: c.Fit, Automatic: c.Automatic, WhyNot: c.WhyNot, MachineTranslated: c.MachineTranslated,
	}
}

func answerDoc(a *search.ProviderAnswer) wirespec.ProviderAnswerDoc {
	d := wirespec.ProviderAnswerDoc{Provider: string(a.Provider), Answer: a.Answer, Count: wirespec.Count(a.Count), More: a.More, Cause: a.Cause}
	if !a.Until.IsZero() {
		d.Until = &a.Until
	}
	if a.Credit.Text != "" {
		d.Credit = &wirespec.CreditDoc{Text: a.Credit.Text, URL: a.Credit.URL}
	}
	return d
}
