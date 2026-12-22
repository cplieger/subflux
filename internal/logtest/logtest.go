// Package logtest reads the JSON lines slogx's handler writes, the handler
// app installs, so a test checks a record's level, message and attributes on
// that one record, and checks that no record names a string.
package logtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/cplieger/go/slogx"
	"github.com/cplieger/go/slogx/capture"
)

// Buffer is a log destination safe for concurrent writers.
type Buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

// Bytes is a copy of what was written.
func (b *Buffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.b.Bytes())
}

// Install makes slogx's JSON handler, at debug level over a new Buffer,
// slog's default logger until t ends, and answers the Buffer.
func Install(t testing.TB) *Buffer {
	t.Helper()
	b := new(Buffer)
	h, _ := slogx.NewHandler(slogx.Options{Output: b, Format: slogx.JSON, Level: slog.LevelDebug})
	capture.SwapDefault(t, slog.New(h))
	return b
}

// Records decodes logs, one JSON object per line, failing t on any other
// line. Numbers stay json.Number, so no valid number fails the decode.
func Records(t testing.TB, logs []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range bytes.Lines(logs) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var r map[string]any
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.UseNumber()
		if !json.Valid(line) || line[0] != '{' || dec.Decode(&r) != nil {
			t.Fatalf("log line %q is not one JSON object", line)
		}
		out = append(out, r)
	}
	return out
}

// Find answers the records of logs whose own level and msg are level and msg
// exactly; a nested attribute holding the same text does not count.
func Find(t testing.TB, logs []byte, level slog.Level, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range Records(t, logs) {
		if r["level"] == level.String() && r["msg"] == msg {
			out = append(out, r)
		}
	}
	return out
}

// Names reports whether a record of logs holds s in a key or a string, its
// message included, read token by token so a repeated key cannot hide it.
func Names(t testing.TB, logs []byte, s string) bool {
	t.Helper()
	Records(t, logs)
	dec := json.NewDecoder(bytes.NewReader(logs))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return false
		}
		if err != nil {
			t.Fatalf("reading the log: %v", err)
		}
		if str, ok := tok.(string); ok && strings.Contains(str, s) {
			return true
		}
	}
}
