package adminsock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/cplieger/go/core/textsafe"
	"github.com/cplieger/go/ownersock"
	"github.com/cplieger/subflux/internal/errtext"
)

// maxReply bounds a reply's body; an Inspection is the largest.
const maxReply = 1 << 20

// maxMessage bounds a refusal's Message, in bytes: errtext's Line bound.
const maxMessage = 256

// Error is the server's refusal of a command: Code is stable, Message is
// the server's text for the refusal, cleaned to one line, and Root is what
// a TLS root refusal names. It is no errtext.Sentence: the client reads it
// off a socket.
type Error struct {
	Root    *RootRefusal `json:"root,omitempty"`
	Code    string       `json:"code"`
	Message string       `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// texts is every text field of e, Root's included.
func (e *Error) texts() []*string {
	t := []*string{&e.Message}
	if r := e.Root; r != nil {
		t = append(t, &r.File, &r.Sibling, &r.RootFile, &r.Live, &r.Candidate, &r.Given, &r.Intended, &r.Found)
	}
	return t
}

// Call sends r over the socket at path and answers the server's Reply, or
// its refusal as an *Error whose Code is a wire code word and whose Message
// is cleaned to one line of at most 256 bytes, as is each of Root's
// fields; a refusal with another Code answers the HTTP status alone.
func Call(ctx context.Context, path string, r *Request) (Reply, error) {
	body, err := json.Marshal(r)
	if err != nil {
		return Reply{}, errtext.Errorf("could not encode the admin socket request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://admin-socket/", bytes.NewReader(body))
	if err != nil {
		return Reply{}, errtext.Errorf("could not build the admin socket request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := ownersock.Client(path).Do(req)
	if err != nil {
		return Reply{}, dialError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxReply))
	if resp.StatusCode != http.StatusOK {
		e := &Error{}
		if err := dec.Decode(e); err != nil || errtext.Code(e.Code).String() == "" {
			return Reply{}, errtext.Errorf("the admin socket answered HTTP %d", resp.StatusCode)
		}
		for _, f := range e.texts() {
			*f, _ = textsafe.SanitizeSingleLineCapped(*f, maxMessage, "…")
		}
		return Reply{}, e
	}
	var reply Reply
	if err := dec.Decode(&reply); err != nil {
		return Reply{}, errtext.Errorf("could not read the admin socket's reply: %w", err)
	}
	return reply, nil
}

// dialError is a failed call in words the person at the command line acts
// on.
func dialError(err error) error {
	e, ok := errors.AsType[*ownersock.Error](err)
	switch {
	case !ok:
		return errtext.Errorf("could not reach the admin socket; is subflux running? %w", err)
	case e.Code == ownersock.CodePeerRefused:
		return errtext.Errorf("subflux answers only its own user; run the command as that user, which docker exec does unless --user names another")
	case e.Code == ownersock.CodeDenied:
		return errtext.Errorf("this user may not open the admin socket; run the command as subflux's own user")
	case e.Code == ownersock.CodeUnavailable:
		return errtext.Errorf("nothing answers on the admin socket; is subflux running?")
	}
	return errtext.Errorf("the admin socket could not be dialled: %w", err)
}
