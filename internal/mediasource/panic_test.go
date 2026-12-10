package mediasource_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/mediasource"
)

// TestAdapterPanicFailsTheCall pins that a panic in an adapter call fails
// that call as Protocol and logs the panic's type, never its value, which
// can quote what the adapter was handed.
func TestAdapterPanicFailsTheCall(t *testing.T) {
	const marker = "MARKERa1b2c3d4"
	boom := func() { panic(errors.New("GET http://sonarr:8989/api?apikey=" + marker)) }
	ref := series("1")
	for name, c := range map[string]struct {
		arrange func(*script)
		call    func(context.Context, *mediasource.Set) error
		cfg     mediasource.Config
	}{
		"probe": {
			arrange: func(s *script) {
				s.answer = func(context.Context) (mediasource.Probe, error) { boom(); return mediasource.Probe{}, nil }
			},
			call: func(ctx context.Context, set *mediasource.Set) error { _, err := set.Probe(ctx, "src"); return err },
		},
		"items": {
			arrange: func(s *script) {
				s.items = func(context.Context, func(mediasource.Root, []mediasource.Item) error, mediasource.Unread) error {
					boom()
					return nil
				}
			},
			call: func(ctx context.Context, set *mediasource.Set) error {
				return set.Items(ctx, "src", allKinds, (&walkLog{}).yield, mediasource.Unread{})
			},
		},
		"tags": {
			cfg: mediasource.Config{ExcludeTags: []string{"keep-out"}},
			arrange: func(s *script) {
				s.tags = func(context.Context) (map[mediasource.TagRef]string, error) { boom(); return nil, nil }
			},
			call: func(ctx context.Context, set *mediasource.Set) error {
				return set.Items(ctx, "src", allKinds, (&walkLog{}).yield, mediasource.Unread{})
			},
		},
		"root": {
			arrange: func(s *script) {
				s.root = func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
					boom()
					return mediasource.Root{}, nil, false, nil
				}
			},
			call: func(ctx context.Context, set *mediasource.Set) error {
				_, _, _, err := set.Root(ctx, "src", ref)
				return err
			},
		},
		"changes": {
			arrange: func(s *script) {
				s.changes = func(context.Context, mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error) {
					boom()
					return nil, mediasource.Cursor{}, nil
				}
			},
			call: func(ctx context.Context, set *mediasource.Set) error {
				_, _, err := set.Changes(ctx, "src", mediasource.Cursor{})
				return err
			},
		},
		"rescan": {
			arrange: func(s *script) { s.rescan = func(context.Context, mediasource.NativeRef) error { boom(); return nil } },
			call:    func(ctx context.Context, set *mediasource.Set) error { return set.Rescan(ctx, "src", ref) },
		},
		"watch": {
			arrange: func(s *script) {
				s.watch = func(context.Context, func(), func(mediasource.Hint)) error { boom(); return nil }
			},
			call: func(ctx context.Context, set *mediasource.Set) error {
				return set.Watch(ctx, "src", func() {}, func(mediasource.Hint) {})
			},
		},
		"poster": {
			arrange: func(s *script) {
				s.poster = func(context.Context, mediasource.NativeRef) (io.ReadCloser, string, bool, error) {
					boom()
					return nil, "", false, nil
				}
			},
			call: func(ctx context.Context, set *mediasource.Set) error {
				_, _, _, err := set.Poster(ctx, "src", ref)
				return err
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := &script{caps: allCaps}
			c.arrange(s)
			set, rec := oneSet(t, s, c.cfg)
			err := c.call(t.Context(), set)
			if se, ok := errors.AsType[*mediasource.SourceError](err); !ok || se.Cause != mediasource.Protocol {
				t.Fatalf("err = %v, want a Protocol SourceError", err)
			}
			if strings.Contains(err.Error(), marker) {
				t.Errorf("err %q holds the panic value", err)
			}
			if v, ok := rec.AttrValue("a media source adapter panicked", "panic_type"); !ok || v != "*errors.errorString" {
				t.Errorf("panic_type = %q, %v; want the logged panic's type", v, ok)
			}
			for _, r := range rec.Records() {
				r.Attrs(func(a slog.Attr) bool {
					if strings.Contains(a.Value.String(), marker) {
						t.Errorf("%s: %s=%s holds the panic value", r.Message, a.Key, a.Value)
					}
					return true
				})
			}
		})
	}
}

// TestSaveProbePanicIsAFieldError pins that a panic in the save check's
// probe fails that entry as a field error and logs the panic's type, never
// its value.
func TestSaveProbePanicIsAFieldError(t *testing.T) {
	const marker = "MARKERa1b2c3d4"
	s := &script{caps: allCaps, answer: func(context.Context) (mediasource.Probe, error) {
		panic(errors.New("GET http://sonarr:8989/api?apikey=" + marker))
	}}
	log, rec := capture.New()
	entry := mediasource.Config{ID: "src", Type: "script", Index: 2, Values: arrValues(t, "http://sonarr:8989", "key")}
	errs := mediasource.CheckSaved(t.Context(), []mediasource.AdapterKind{scriptKind("script", s)}, mediasource.Deps{Logger: log}, nil, []mediasource.Config{entry})
	if len(errs) != 1 || errs[0].Path != "sources[2]" {
		t.Fatalf("CheckSaved = %v, want one error at sources[2]", errs)
	}
	if want := "the connection check failed: src answered something subflux cannot read; failing request: Probe"; errs[0].Message != want {
		t.Errorf("message %q, want %q", errs[0].Message, want)
	}
	if v, ok := rec.AttrValue("a media source adapter panicked", "panic_type"); !ok || v != "*errors.errorString" {
		t.Errorf("panic_type = %q, %v; want the logged panic's type", v, ok)
	}
	for _, r := range rec.Records() {
		r.Attrs(func(a slog.Attr) bool {
			if strings.Contains(a.Value.String(), marker) {
				t.Errorf("%s: %s=%s holds the panic value", r.Message, a.Key, a.Value)
			}
			return true
		})
	}
}
