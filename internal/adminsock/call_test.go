package adminsock_test

import (
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/adminsock"
)

// TestCallKeepsRefusalToWireShape pins that a refusal off the socket keeps
// only a wire code word and one cleaned line: a code outside the grammar
// answers the HTTP status, and a message's line breaks and length are cut.
func TestCallKeepsRefusalToWireShape(t *testing.T) {
	cases := map[string]struct {
		body     string
		wantCode string
		wantText string
	}{
		"bad code":        {`{"code":"MARKER code","message":"MARKER"}`, "", "adminsock: the server answered HTTP 400"},
		"no code":         {`{"message":"MARKER"}`, "", "adminsock: the server answered HTTP 400"},
		"multi-line":      {`{"code":"bad_request","message":"one\nMARKER"}`, "bad_request", ""},
		"overlong":        {`{"code":"bad_request","message":"` + strings.Repeat("a", 300) + `MARKER"}`, "bad_request", ""},
		"not json at all": {`MARKER`, "", "adminsock: the server answered HTTP 400"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "s")
			l, err := net.Listen("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(tc.body))
			})}
			go func() { _ = srv.Serve(l) }()
			t.Cleanup(func() { _ = srv.Close() })

			_, err = adminsock.Call(t.Context(), path, &adminsock.Request{Command: adminsock.TemporaryPassword})
			e, ok := errors.AsType[*adminsock.Error](err)
			switch {
			case tc.wantCode == "":
				if ok || err == nil || err.Error() != tc.wantText {
					t.Errorf("Call = %v, want %q", err, tc.wantText)
				}
			case !ok || e.Code != tc.wantCode || strings.Contains(e.Message, "\n") || len(e.Message) > 256:
				t.Errorf("Call = %#v, want code %s and one line of at most 256 bytes", err, tc.wantCode)
			}
		})
	}
}
