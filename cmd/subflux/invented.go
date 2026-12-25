//go:build invented

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/invented"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/orders"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/sites"
	"github.com/cplieger/subflux/internal/skyhook"
)

// A build for trying the app has one more site: cmd/invented, at SUBFLUX_INVENTED.
func init() {
	e := invented.Entry("invented", "fr", "de", "en")
	e.Hosts = []string{"invented.test"}
	e.New = func(provider.Client, formschema.Values) (provider.Adapter, error) {
		return inventedSite{&http.Client{Timeout: 20 * time.Second}, os.Getenv("SUBFLUX_INVENTED")}, nil
	}
	sites.More = append(sites.More, e)
	lists = func(func(*http.Request) (*url.URL, error), *slog.Logger) orders.Shows { return oneOrder{} }
}

// oneOrder knows the series of cmd/invented, which has no other order.
type oneOrder struct{}

func (oneOrder) Show(context.Context, int, string, string) (skyhook.Show, bool, error) {
	out := skyhook.Show{Orders: []string{"official"}}
	for i := range 4 {
		out.Episodes = append(out.Episodes, skyhook.Episode{ID: uint64(70001 + i), Season: 1, Number: i + 1})
	}
	return out, true, nil
}

type inventedSite struct {
	c  *http.Client
	at string
}

func (s inventedSite) ask(ctx context.Context, path string) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, s.at+path, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := s.c.Do(r)
	if err != nil {
		return nil, provider.Fail(provider.Transient, errtext.Say("nothing answers"))
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return io.ReadAll(resp.Body)
	case http.StatusUnauthorized:
		return nil, provider.Fail(provider.Auth, errtext.Say("the key is refused"))
	case http.StatusNotFound:
		return nil, provider.Fail(provider.NotFound, errtext.Say("there is none"))
	}
	return nil, provider.Fail(provider.RateLimited, errtext.Say("too many"))
}

func (s inventedSite) Search(ctx context.Context, q provider.Query) ([]provider.Candidate, error) {
	langs := make([]string, len(q.Langs))
	for i, l := range q.Langs {
		langs[i] = l.String()
	}
	b, err := s.ask(ctx, fmt.Sprintf("/site/search?tmdb=%d&tvdb=%d&episode=%d&langs=%s", q.External.TMDB, q.External.TVDB, q.Numbering.Episode, url.QueryEscape(strings.Join(langs, ","))))
	if err != nil {
		return nil, err
	}
	var list []struct {
		Lang, Release, Title string
		Year, N              int
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	var out []provider.Candidate
	for _, l := range list {
		tag, _ := language.Parse(l.Lang)
		out = append(out, provider.Candidate{Ref: provider.NewRef(fmt.Sprint(l.N)), Lang: tag, Release: l.Release, Title: l.Title, Year: l.Year, MatchedBy: rank.ID, MatchedID: q.Identifying})
	}
	return out, nil
}

func (s inventedSite) Fetch(ctx context.Context, ref provider.Ref) ([]byte, error) {
	return s.ask(ctx, "/site/get/"+url.PathEscape(ref.Token()))
}
