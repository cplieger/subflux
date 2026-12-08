package adminsock

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"

	"github.com/cplieger/go/textsafe"
	"github.com/cplieger/subflux/internal/errtext"
)

// maxReply bounds a reply's body; an Inspection is the largest.
const maxReply = 1 << 20

// maxMessage bounds a refusal's Message, in bytes: errtext's Line bound.
const maxMessage = 256

// Error is the server's refusal of a command: Code is stable, and Message
// is the server's text for the refusal, cleaned to one line. It is no
// errtext.Sentence: the client reads it off a socket.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Call sends r over the socket at path and answers the server's Reply, or
// its refusal as an *Error whose Code is a wire code word and whose Message
// is cleaned to one line of at most 256 bytes; a refusal with another Code
// answers the HTTP status alone.
func Call(ctx context.Context, path string, r *Request) (Reply, error) {
	body, err := json.Marshal(r) //nolint:gosec // G117: the password travels to the socket by design; Server never logs it
	if err != nil {
		return Reply{}, errtext.Errorf("adminsock: %w", err)
	}
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://admin-socket/", bytes.NewReader(body))
	if err != nil {
		return Reply{}, errtext.Errorf("adminsock: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Reply{}, errtext.Errorf("adminsock: is subflux running? %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxReply))
	if resp.StatusCode != http.StatusOK {
		e := &Error{}
		if err := dec.Decode(e); err != nil || errtext.Code(e.Code).String() == "" {
			return Reply{}, errtext.Errorf("adminsock: the server answered HTTP %d", resp.StatusCode)
		}
		e.Message, _ = textsafe.SanitizeSingleLineCapped(e.Message, maxMessage, "…")
		return Reply{}, e
	}
	var reply Reply
	if err := dec.Decode(&reply); err != nil {
		return Reply{}, errtext.Errorf("adminsock: read the reply: %w", err)
	}
	return reply, nil
}
