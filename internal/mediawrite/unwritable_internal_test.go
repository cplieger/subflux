package mediawrite

import (
	"strconv"
	"testing"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/status"
)

type noAlerts struct{}

func (noAlerts) Report(status.ConditionCode, string, bool, health.Facts) {}
func (noAlerts) Configure(status.Subject, []string)                      {}

func TestUnwritableKeepsNewest4096(t *testing.T) {
	t.Parallel()
	u := newUnwritableDirs(noAlerts{})
	id := dirID{dev: 1, ino: 2}
	key := func(i int) dirKey { return dirKey{root: "/media", dir: strconv.Itoa(i)} }
	for i := range 4097 {
		u.record(key(i), id, 1)
	}
	if known, _ := u.holds(key(0), id, 1); known {
		t.Error("the oldest of 4,097 folders is still remembered")
	}
	for i := 1; i < 4097; i++ {
		if _, same := u.holds(key(i), id, 1); !same {
			t.Fatalf("folder %d of the newest 4,096 is forgotten", i)
		}
	}
}
