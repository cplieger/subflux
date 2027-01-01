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
	key := func(i int) dirKey { return dirKey{root: "/media", dir: strconv.Itoa(i)} }
	for i := range 4097 {
		u.record(key(i), 0, 1)
	}
	if u.holds(key(0), 1) {
		t.Error("the oldest of 4,097 folders is still remembered")
	}
	for i := 1; i < 4097; i++ {
		if !u.holds(key(i), 1) {
			t.Fatalf("folder %d of the newest 4,096 is forgotten", i)
		}
	}
}

// TestStaleLook: a look that began before a folder refused another file does not end
// its refusal.
func TestStaleLook(t *testing.T) {
	t.Parallel()
	u := newUnwritableDirs(noAlerts{})
	k := dirKey{root: "/media", dir: "Show"}
	u.record(k, 0, 1)
	_, seq := u.of("/media")
	u.record(k, 0, 2)
	if _, _, ended := u.forget(k, seq); ended {
		t.Error("an older look ended the newer refusal")
	}
	if insts, _, ended := u.forget(k, always); !ended || len(insts) != 2 {
		t.Errorf("a saved file ends it: %v, with the videos %v; want both", ended, insts)
	}
}
