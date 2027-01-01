package media

import "slices"

// OrderStep is where the seasons of the other orders begin in a key: an episode that a
// scheme's own list lacks is kept under its number in the order that has it, OrderStep
// higher for each order of orders. No series has so many seasons.
const OrderStep = 10_000

// orders are TheTVDB's other orders by its own words. Their places stand in keys, so a new
// one goes to the end.
var orders = []string{"dvd", "absolute", "alternate", "regional", "altdvd", "alttwo"}

// InOrder is n, a number of order, as a key holds it; false for an order no key knows.
func (n Numbering) InOrder(order string) (Numbering, bool) {
	i := slices.Index(orders, order)
	if i < 0 || n.Season >= OrderStep {
		return Numbering{}, false
	}
	n.Season += OrderStep * (i + 1)
	return n, ValidEpisodeNumber(n.Season)
}

// Foreign reports whether n is of another order than its scheme's own.
func (n Numbering) Foreign() bool { return n.Season >= OrderStep }
