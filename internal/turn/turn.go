// Package turn says when a loop has stopped turning.
package turn

import (
	"sync/atomic"
	"time"
)

// Loop is by when a loop has to turn again. The zero Loop is never late. It is safe
// for concurrent use.
type Loop struct{ by atomic.Pointer[time.Time] }

// Next says that the loop turns, and does so again within d.
func (l *Loop) Next(d time.Duration) {
	by := time.Now().Add(d)
	l.by.Store(&by)
}

// Rest says that the loop waits for something that may never come, or has ended.
func (l *Loop) Rest() { l.by.Store(nil) }

// Late reports whether the loop should have turned again.
func (l *Loop) Late() bool {
	by := l.by.Load()
	return by != nil && time.Now().After(*by)
}
