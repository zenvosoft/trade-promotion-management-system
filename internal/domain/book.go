package domain

import (
	"time"

	"zenvosoft.com/trade-promotion-management-system/internal/platform/store"
)

// book is an index over one transaction. Measuring one promotion looks at the
// weekly sales many times, and there can be hundreds of thousands of weeks, so
// they are sorted once. It shows the state at the time it was opened.
type book struct {
	s         *Service
	tx        *store.Tx
	rules     Settings
	promos    map[int64]Promotion
	byPromo   map[int64][]Line
	byProduct map[int64][]Line
	units     map[[2]int64]map[string]float64 // customer and product, then Monday
}

func (s *Service) open(tx *store.Tx) *book {
	k := &book{s: s, tx: tx, rules: s.rules(tx), promos: map[int64]Promotion{}, byPromo: map[int64][]Line{}, byProduct: map[int64][]Line{}}
	for _, p := range s.promotions.List(tx, nil) {
		k.promos[p.ID] = p
	}
	for _, l := range s.lines.List(tx, nil) {
		k.byPromo[l.PromotionID] = append(k.byPromo[l.PromotionID], l)
		k.byProduct[l.ProductID] = append(k.byProduct[l.ProductID], l)
	}
	return k
}

// series returns the weekly units of one product at one customer by Monday.
func (k *book) series(customer, product int64) map[string]float64 {
	if k.units == nil {
		k.units = make(map[[2]int64]map[string]float64)
		for _, w := range k.s.weeks.List(k.tx, nil) {
			at := [2]int64{w.CustomerID, w.ProductID}
			if k.units[at] == nil {
				k.units[at] = make(map[string]float64)
			}
			k.units[at][weekKey(w.Start)] = w.Units
		}
	}
	return k.units[[2]int64{customer, product}]
}

// weekKey is a Monday as it is used in maps.
func weekKey(t time.Time) string { return t.Local().Format("2006-01-02") }

// promoted returns the live promotions of a product at a customer, without the
// one with the ID except.
func (k *book) promoted(customer, product, except int64) []Promotion {
	var out []Promotion
	for _, l := range k.byProduct[product] {
		if p := k.promos[l.PromotionID]; p.ID != except && p.CustomerID == customer && p.Live() {
			out = append(out, p)
		}
	}
	return out
}

func (k *book) linesOf(promotion int64) []Line { return k.byPromo[promotion] }
