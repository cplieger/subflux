package mediasource_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/mediasource"
)

func tagged(id string, tags ...mediasource.TagRef) mediasource.Item {
	it := episode(id, 1, 1)
	it.Tags = tags
	return it
}

func tagsOf(m map[mediasource.TagRef]string) func(context.Context) (map[mediasource.TagRef]string, error) {
	return func(context.Context) (map[mediasource.TagRef]string, error) { return m, nil }
}

func TestTagReadFailureFailsClosed(t *testing.T) {
	var l lib
	l.add(series("1"), tagged("11", "7"))
	s := &script{caps: allCaps, items: l.walk, tags: func(context.Context) (map[mediasource.TagRef]string, error) {
		return nil, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errDown}
	}, root: func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
		return l[0].root, l[0].items, true, nil
	}}
	set, _ := oneSet(t, s, mediasource.Config{ExcludeTags: []string{"no-subflux"}})
	var w walkLog
	if err := set.Items(t.Context(), "src", allKinds, w.yield, w.reports()); causeOf(t, err) != mediasource.Unreachable || len(w.yielded) != 0 {
		t.Errorf("Items = %v, yielded %s; want the tag read's error and nothing yielded", err, joined(w.yielded))
	}
	if _, items, found, err := set.Root(t.Context(), "src", series("1")); causeOf(t, err) != mediasource.Unreachable || found || items != nil {
		t.Errorf("Root = %v %v %v, want the tag read's error and no item", found, items, err)
	}
}

func TestExcludedItemMarked(t *testing.T) {
	var l lib
	l.add(series("1"), tagged("11", "7"), tagged("12", "8"), tagged("13"))
	s := &script{caps: allCaps, items: l.walk, tags: tagsOf(map[mediasource.TagRef]string{"7": " No-Subflux ", "8": "anime"})}
	set, _ := oneSet(t, s, mediasource.Config{ExcludeTags: []string{"no-subflux"}})
	var got []bool
	err := set.Items(t.Context(), "src", allKinds, func(_ mediasource.Root, items []mediasource.Item) error {
		for _, it := range items {
			got = append(got, it.Excluded)
		}
		return nil
	}, (&walkLog{}).reports())
	if err != nil || len(got) != 3 || !got[0] || got[1] || got[2] {
		t.Errorf("Items = %v, excluded %v; want only the item tagged no-subflux", err, got)
	}
}

// TestRootHasItsLabels: a title has the labels of its tags, spelled the way they are
// compared, whether or not anything is excluded, from a whole pass and by itself.
func TestRootHasItsLabels(t *testing.T) {
	var l lib
	l.add(series("1"), tagged("11", "7", "8", "9"), tagged("12", "8", "10"), tagged("13"))
	l[0].root.Labels = []string{"made up by the adapter"}
	s := &script{
		caps: allCaps, items: l.walk, tags: tagsOf(map[mediasource.TagRef]string{"7": " Kids ", "8": "4K", "9": strings.Repeat("a", 65), "11": "of another title"}),
		root: func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
			return l[0].root, l[0].items, true, nil
		},
	}
	want := []string{"4k", "kids"}
	for name, cfg := range map[string]mediasource.Config{"with an exclude list": {}, "with none": {ExcludeTags: []string{}}} {
		set, _ := oneSet(t, s, cfg)
		var got []string
		err := set.Items(t.Context(), "src", allKinds, func(r mediasource.Root, _ []mediasource.Item) error { got = r.Labels; return nil }, (&walkLog{}).reports())
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: a whole pass gives %q, %v; want %q", name, got, err, want)
		}
		if one, _, _, err := set.Root(t.Context(), "src", series("1")); err != nil || !slices.Equal(one.Labels, want) {
			t.Errorf("%s: the title by itself has %q, %v; want %q", name, one.Labels, err, want)
		}
	}
}

func TestExcludedTagPastTheCut(t *testing.T) {
	tags := make([]mediasource.TagRef, 0, 65)
	for i := range 64 {
		tags = append(tags, mediasource.TagRef(strconv.Itoa(100+i)))
	}
	it := tagged("11", append(tags, "7")...)
	var l lib
	l.add(series("1"), it)
	s := &script{
		caps: allCaps, items: l.walk, tags: tagsOf(map[mediasource.TagRef]string{"7": "no-subflux"}),
		root: func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
			return l[0].root, l[0].items, true, nil
		},
	}
	set, _ := oneSet(t, s, mediasource.Config{ExcludeTags: []string{"no-subflux"}})
	t.Run("items", func(t *testing.T) {
		var got []mediasource.Item
		err := set.Items(t.Context(), "src", allKinds, func(_ mediasource.Root, items []mediasource.Item) error {
			got = items
			return nil
		}, (&walkLog{}).reports())
		if err != nil || len(got) != 1 || !got[0].Excluded || len(got[0].Tags) != 64 {
			t.Errorf("Items = %v, %v; want the item excluded by its 65th tag and its tags cut to 64", err, got)
		}
	})
	t.Run("root", func(t *testing.T) {
		_, items, found, err := set.Root(t.Context(), "src", series("1"))
		if err != nil || !found || len(items) != 1 || !items[0].Excluded || len(items[0].Tags) != 64 {
			t.Errorf("Root = %v %v %v; want the item excluded by its 65th tag and its tags cut to 64", found, items, err)
		}
	})
}

func TestAdapterExcludedOverwritten(t *testing.T) {
	it := tagged("11")
	it.Excluded = true
	var l lib
	l.add(series("1"), it)
	cases := map[string]mediasource.Config{"with labels": {ExcludeTags: []string{"no-subflux"}}, "with none": {}}
	for name, cfg := range cases {
		s := &script{caps: allCaps, items: l.walk, tags: tagsOf(nil)}
		set, _ := oneSet(t, s, cfg)
		_ = set.Items(t.Context(), "src", allKinds, func(_ mediasource.Root, items []mediasource.Item) error {
			if items[0].Excluded {
				t.Errorf("%s: an untagged item the adapter marked excluded is still excluded", name)
			}
			return nil
		}, mediasource.Unread{})
	}
}

func TestUnmatchedLabelWarnsOncePerPass(t *testing.T) {
	var l lib
	l.add(series("1"), tagged("11"))
	s := &script{
		caps: allCaps, items: l.walk, tags: tagsOf(map[mediasource.TagRef]string{"1": "anime"}),
		root: func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
			return l[0].root, l[0].items, true, nil
		},
	}
	set, rec := oneSet(t, s, mediasource.Config{ExcludeTags: []string{"no-subflux", "Keep-Out"}})
	for range 2 {
		if err := set.Items(t.Context(), "src", allKinds, (&walkLog{}).yield, mediasource.Unread{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := set.Root(t.Context(), "src", series("1")); err != nil {
		t.Fatal(err)
	}
	if n := rec.Count("source.tags.unmatched"); n != 2 {
		t.Errorf("%d unmatched-label WARNs over two passes and a Root, want 2", n)
	}
	if v, _ := rec.AttrValue("source.tags.unmatched", "fields"); v != "[exclude_tags[1]]" {
		t.Errorf("WARN names %s, want [exclude_tags[1]] alone: the default label is silent", v)
	}

	quiet, rec := oneSet(t, &script{caps: allCaps, items: l.walk, tags: tagsOf(nil)}, mediasource.Config{ExcludeTags: []string{"no-subflux"}})
	if err := quiet.Items(t.Context(), "src", allKinds, (&walkLog{}).yield, mediasource.Unread{}); err != nil || rec.Len() != 0 {
		t.Errorf("default label matching no tag: %v, logged %q; want nothing", err, rec.Messages())
	}
}

func TestRootReusesTagsWithinFiveMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tagReads int
		s := &script{caps: allCaps, tags: func(context.Context) (map[mediasource.TagRef]string, error) {
			tagReads++
			return nil, nil
		}, root: func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
			return mediasource.Root{Native: series("1"), Unidentified: mediasource.ReasonNoID}, nil, true, nil
		}}
		set, _ := oneSet(t, s, mediasource.Config{ExcludeTags: []string{"no-subflux"}})
		root := func() {
			if _, _, _, err := set.Root(t.Context(), "src", series("1")); err != nil {
				t.Fatal(err)
			}
		}
		root()
		time.Sleep(5*time.Minute - time.Second)
		root()
		if tagReads != 1 {
			t.Errorf("%d tag reads within 5 minutes, want 1", tagReads)
		}
		time.Sleep(time.Second)
		root()
		if tagReads != 2 {
			t.Errorf("%d tag reads at 5 minutes, want 2", tagReads)
		}
		if err := set.Items(t.Context(), "src", allKinds, nil, mediasource.Unread{}); err != nil || tagReads != 3 {
			t.Errorf("Items = %v after %d tag reads, want a fresh read", err, tagReads)
		}
	})
}

func TestNoTagsCapability(t *testing.T) {
	caps := allCaps
	caps.Tags = false
	var l lib
	l.add(series("1"), tagged("11", "7"))
	root := func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
		return l[0].root, l[0].items, true, nil
	}
	for name, labels := range map[string][]string{"absent": nil, "explicit empty": {}} {
		s := &script{caps: caps, items: l.walk}
		set, _ := oneSet(t, s, mediasource.Config{ExcludeTags: labels})
		err := set.Items(t.Context(), "src", allKinds, func(_ mediasource.Root, items []mediasource.Item) error {
			if items[0].Excluded {
				t.Errorf("%s: an item excluded by a source without tags", name)
			}
			return nil
		}, mediasource.Unread{})
		if err != nil || s.calls.Load() != 1 {
			t.Errorf("%s: Items = %v after %d adapter calls, want one Items call and no Tags", name, err, s.calls.Load())
		}
	}
	for _, labels := range [][]string{{"no-subflux"}, {"keep-out"}} {
		s := &script{caps: caps, items: l.walk, root: root}
		set, _ := oneSet(t, s, mediasource.Config{ExcludeTags: labels})
		err := set.Items(t.Context(), "src", allKinds, (&walkLog{}).yield, mediasource.Unread{})
		_, _, _, rerr := set.Root(t.Context(), "src", series("1"))
		for op, err := range map[string]error{"Items": err, "Root": rerr} {
			ue, ok := errors.AsType[*mediasource.UnservedSettingError](err)
			if causeOf(t, err) != mediasource.Unsupported || !ok {
				t.Fatalf("explicit %q: %s = %v, want Unsupported naming the unserved setting: the source is not read", labels, op, err)
			}
			if want := "src, Script no longer lists tags, so the excluded tags cannot be applied"; ue.Error() != want {
				t.Errorf("explicit %q: %s text %q, want %q", labels, op, ue.Error(), want)
			}
		}
		if n := s.calls.Load(); n != 0 {
			t.Errorf("explicit %q: %d adapter calls, want none", labels, n)
		}
	}
}

// An explicit exclude list on a source whose probe lists no tags is an
// unserved setting the alert reads on every tick, read or not.
func TestUnservedTags(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		caps := allCaps
		caps.Tags = false
		for name, c := range map[string]struct {
			labels []string
			want   bool
		}{"absent": {nil, false}, "explicit empty": {[]string{}, false}, "explicit": {[]string{"keep-out"}, true}} {
			set, _ := oneSet(t, &script{caps: caps}, mediasource.Config{ExcludeTags: c.labels})
			synctest.Wait()
			se := set.Unserved("src")
			if (se != nil) != c.want {
				t.Errorf("%s: Unserved = %v, want unserved %v", name, se, c.want)
				continue
			}
			if !c.want {
				continue
			}
			ue, ok := errors.AsType[*mediasource.UnservedSettingError](se)
			if se.Cause != mediasource.Unsupported || !ok || ue.Text.String() != "src, Script no longer lists tags, so the excluded tags cannot be applied" {
				t.Errorf("%s: Unserved = %v, want Unsupported naming the exclude list", name, se)
			}
		}
	})
}

// TestUnmatchedLabelLogsNoLabel pins that the unmatched-label WARN names the
// label's field path, never the label, which can be an expanded variable.
func TestUnmatchedLabelLogsNoLabel(t *testing.T) {
	const marker = "markera1b2c3d4"
	var l lib
	l.add(series("1"), tagged("11"))
	s := &script{caps: allCaps, items: l.walk, tags: tagsOf(map[mediasource.TagRef]string{"1": "anime"})}
	set, rec := oneSet(t, s, mediasource.Config{ExcludeTags: []string{"anime", marker}})
	if err := set.Items(t.Context(), "src", allKinds, (&walkLog{}).yield, mediasource.Unread{}); err != nil {
		t.Fatal(err)
	}
	if !rec.Contains("source.tags.unmatched") {
		t.Fatalf("logs %q, want the unmatched-label WARN", rec.Messages())
	}
	for _, r := range rec.Records() {
		r.Attrs(func(a slog.Attr) bool {
			if strings.Contains(a.Value.String(), marker) {
				t.Errorf("%s: %s=%s holds the configured label", r.Message, a.Key, a.Value)
			}
			return true
		})
	}
}
