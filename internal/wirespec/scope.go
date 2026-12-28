package wirespec

import "github.com/cplieger/subflux/internal/enumtext"

// Scope is an endpoint's access level and a key's or principal's effective
// level, ordered Public < Read < Operate < Admin.
type Scope uint8

// The scopes, lowest first.
const (
	Public Scope = iota + 1
	Read
	Operate
	Admin
)

var scopeNames = []string{Public: "public", Read: "read", Operate: "operate", Admin: "admin"}

// MarshalText answers public, read, operate or admin and refuses any other
// value, zero included.
func (s Scope) MarshalText() ([]byte, error) {
	return enumtext.Marshal(scopeNames, "scope", s)
}

// UnmarshalText reads MarshalText's spellings and refuses every other text.
func (s *Scope) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(scopeNames, "scope", b, s)
}

// Values lists the words MarshalText writes.
func (Scope) Values() []string { return enumtext.Values(scopeNames) }
