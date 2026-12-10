package mediaserver_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/mediaserver"
)

// TestServerTextNeverPrints: every way of printing server text, alone or
// inside a Folder, gives the placeholder; Unredacted gives the value.
func TestServerTextNeverPrints(t *testing.T) {
	const value = "/srv/" + sentinel
	st := mediaserver.ServerText(value)
	f := mediaserver.Folder{Path: st, Library: "1"}
	for name, got := range map[string]string{
		"%s": fmt.Sprintf("%s", st), "%v": fmt.Sprintf("%v", st), "%q": fmt.Sprintf("%q", st),
		"%x": fmt.Sprintf("%x", st), "%#v": fmt.Sprintf("%#v", st), "Sprint": fmt.Sprint(st),
		"%+v folder": fmt.Sprintf("%+v", f), "%#v folder": fmt.Sprintf("%#v", f), "Errorf": fmt.Errorf("at %v", st).Error(),
	} {
		if strings.Contains(got, sentinel) {
			t.Errorf("%s printed %q", name, got)
		}
	}
	b, err := json.Marshal(f)
	if err != nil || bytes.Contains(b, []byte(sentinel)) {
		t.Errorf("json = %s %v, want the placeholder", b, err)
	}
	var logs bytes.Buffer
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("x", "folder", st, "f", f)
	if strings.Contains(logs.String(), sentinel) {
		t.Errorf("slog printed %s", logs.String())
	}
	if st.Unredacted() != value {
		t.Errorf("Unredacted = %q, want %q", st.Unredacted(), value)
	}
}
