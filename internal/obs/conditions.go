package obs

import (
	"context"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/measure/v3"
)

// ConditionCollector serves the condition family from read at each scrape,
// every code of codes seeded at 0 (health.Codes.Series); a read error serves
// the last good run again. Call it once per registry, since its family
// belongs to the one collector that adopts it.
func ConditionCollector(codes health.Codes, read func(context.Context) ([]health.Condition, map[string][]string, error)) Metric {
	desc := measure.NewGaugeDesc("condition",
		"1 while the condition with this code and instance id is active, 0 otherwise.",
		measure.UnitNone, []string{"code", "id"})
	return measure.NewCollector(func(ctx context.Context, e *measure.Emitter) error {
		active, configured, err := read(ctx)
		if err != nil {
			return err
		}
		for _, s := range codes.Series(active, configured) {
			v := 0.0
			if s.Active {
				v = 1
			}
			e.Emit(desc, v, s.Code, s.ID)
		}
		return nil
	}, desc)
}
