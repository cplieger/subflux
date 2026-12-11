package app

import (
	"testing"

	"github.com/cplieger/subflux/internal/status"
)

func TestActivateRetainsProviderAlerts(t *testing.T) {
	b := boot(t, validLanguages+"providers: {animetosho: {}, gestdown: {}}\n", nil)
	type cond struct {
		code status.ConditionCode
		id   string
	}
	conds := []cond{
		{status.CodeProvider, "animetosho"},
		{status.CodeProviderData, "animetosho"},
		{status.CodeProvider, "gestdown"},
		{status.CodeProviderData, "gestdown"},
	}
	for _, c := range conds {
		b.status.Report(c.code, c.id, true, nil)
	}
	saveText(t, b.svc, validLanguages+"providers: {animetosho: {enabled: false}, gestdown: {}}\n")
	want := map[cond]bool{conds[0]: false, conds[1]: false, conds[2]: true, conds[3]: true}
	for c, raised := range want {
		if got := hasCondition(b.status, c.code, c.id); got != raised {
			t.Errorf("after AnimeTosho's disabling, %v raised = %v, want %v", c, got, raised)
		}
	}
	for _, c := range conds[:2] {
		b.status.Report(c.code, c.id, true, nil)
		if hasCondition(b.status, c.code, c.id) {
			t.Errorf("a later raise of %v was kept", c)
		}
	}
}
