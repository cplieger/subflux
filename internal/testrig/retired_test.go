package testrig

import (
	"slices"
	"testing"
)

// retiredModules are modules no package of the build or its tests may reach:
// each has a successor.
var retiredModules = []string{
	"github.com/cplieger/auth/v6",
	"github.com/cplieger/bolttable",
	"github.com/cplieger/go/sse",
	"github.com/cplieger/go/wiregen",
	"go.etcd.io/bbolt",
}

func TestModulesRetired(t *testing.T) {
	for _, p := range goList(t, absDir(t, moduleRoot), "./...") {
		if p.Module != nil && slices.Contains(retiredModules, p.Module.Path) {
			t.Errorf("%s reaches the retired %s", p.ImportPath, p.Module.Path)
		}
	}
}
