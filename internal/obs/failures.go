package obs

import (
	"sync"

	"github.com/cplieger/go/measure/v3"
)

// Failures counts the lines logged at ERROR by their names, from before there is a page
// of metrics and over each of them: one that says why a database does not open gives way
// to the next, and a metric belongs to one registry for good.
type Failures struct {
	seen map[string]int64
	page *measure.LabeledCounter
	mu   sync.Mutex
}

// Count counts one line.
func (f *Failures) Count(event string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.seen == nil {
		f.seen = map[string]int64{}
	}
	f.seen[event]++
	if f.page != nil {
		f.page.Inc(event)
	}
}

// Metric answers the count so far for the registry of the next page, and goes on with it.
func (f *Failures) Metric() *measure.LabeledCounter {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.page = measure.NewErrorsLogged()
	for event, n := range f.seen {
		f.page.Add(n, event)
	}
	return f.page
}
