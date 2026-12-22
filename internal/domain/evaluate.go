package domain

import (
	"math"
	"time"
)

// LinePlan is the forecast of one product.
type LinePlan struct {
	Line
	Product Product
	Base    float64 // units that would have been sold anyway
	Extra   float64 // units the promotion adds
	Cost    Money   // discount on every unit, not only on the extra ones
	Given   Money   // part of Cost that goes to units sold anyway
	Earned  Money   // margin of the extra units before the discount
}

// Units is the whole volume during the promotion.
func (l LinePlan) Units() float64 { return l.Base + l.Extra }

// Plan is the forecast of a promotion.
//
//	base units   = baseline per week x weeks
//	extra units  = base units x uplift
//	cost         = (base + extra) x discount per unit + fixed fee
//	extra margin = extra units x (price - cost of the product)
//	profit       = extra margin - cost
//	return       = profit / cost
type Plan struct {
	Lines     []LinePlan
	Fixed     Money
	Cost      Money
	Given     Money
	Earned    Money
	BreakEven float64 // uplift in percent at which the profit is 0
	Possible  bool    // false: every extra unit loses money, no uplift can help
}

// Profit is extra margin - cost.
func (p Plan) Profit() Money { return p.Earned - p.Cost }

// ROI is profit / cost x 100.
func (p Plan) ROI() float64 { return ratio(float64(p.Profit()), float64(p.Cost)) }

func (k *book) plan(p Promotion) Plan {
	out := Plan{Fixed: p.Fixed, Cost: p.Fixed}
	weeks := p.Weeks()
	give, gain := float64(p.Fixed), 0.0
	for _, l := range k.linesOf(p.ID) {
		x := LinePlan{Line: l, Base: l.Baseline * weeks}
		x.Product, _ = k.s.products.Get(k.tx, l.ProductID)
		x.Extra = x.Base * l.Uplift / 100
		x.Cost, x.Given, x.Earned = l.Off.times(x.Units()), l.Off.times(x.Base), l.Margin().times(x.Extra)
		out.Cost += x.Cost
		out.Given += x.Given
		out.Earned += x.Earned
		out.Lines = append(out.Lines, x)
		give += x.Base * float64(l.Off)
		gain += x.Base * float64(l.Margin()-l.Off)
	}
	// With the same uplift u for all products, the profit is u x gain - give.
	if gain > 0 {
		out.Possible, out.BreakEven = true, give/gain*100
	}
	return out
}

// LineResult is what the sales figures say about one product.
type LineResult struct {
	Line
	Product  Product
	Normal   float64 // baseline per week used for the comparison
	Measured bool    // Normal comes from the weeks before the start
	Need     int     // weeks touched by the promotion that must have a number
	Have     int
	Units    float64 // sold during the promotion
	Base     float64 // would have been sold in the reported part
	DipNeed  int     // weeks after the end
	DipHave  int
	Dip      float64 // units missing afterwards, 0 or negative
	Cost     Money
	Earned   Money // margin of extra units and dip
}

// Extra is units - base.
func (r LineResult) Extra() float64 { return r.Units - r.Base }

// Lift is the extra units in percent of the base.
func (r LineResult) Lift() float64 { return ratio(r.Extra(), r.Base) }

// Stolen is a product of the same brand that sold less during the promotion.
type Stolen struct {
	Product Product
	Units   float64 // negative
	Margin  Money   // negative
}

// Outcome is the measured result of a promotion.
type Outcome struct {
	Lines     []LineResult
	Stolen    []Stolen
	Started   bool
	Complete  bool  // every week of the promotion is reported
	Final     bool  // and the weeks after it as well
	Allowed   Money // what the retailer may claim in total
	Cost      Money
	Earned    Money
	Lost      Money // margin lost on other products of the brand, 0 or negative
	Units     float64
	Base      float64
	PlanUnits float64
}

// Profit is extra margin + lost margin of other products - cost.
func (o Outcome) Profit() Money { return o.Earned + o.Lost - o.Cost }

// ROI is profit / cost x 100.
func (o Outcome) ROI() float64 { return ratio(float64(o.Profit()), float64(o.Cost)) }

// Lift is extra units in percent of the base.
func (o Outcome) Lift() float64 { return ratio(o.Units-o.Base, o.Base) }

// Accuracy is sold units in percent of the planned units.
func (o Outcome) Accuracy() float64 { return ratio(o.Units, o.PlanUnits) }

// HasData reports whether at least one week was reported.
func (o Outcome) HasData() bool {
	for _, l := range o.Lines {
		if l.Have > 0 {
			return true
		}
	}
	return false
}

// during compares the weeks touched by a promotion with a normal week. When only
// a part of a week belongs to the promotion, the other days are assumed to have
// sold normally: promotion units = week units - normal x free days / 7.
func during(units map[string]float64, normal float64, from, to time.Time) (sold, base float64, need, have int) {
	for m := Monday(from); !m.After(to); m = m.AddDate(0, 0, 7) {
		need++
		u, found := units[weekKey(m)]
		if !found {
			continue
		}
		have++
		days := float64(overlap(m, from, to))
		sold += math.Max(0, u-normal*(7-days)/7)
		base += normal * days / 7
	}
	return sold, base, need, have
}

// outcome measures a promotion against the weekly sales.
func (k *book) outcome(p Promotion) Outcome {
	rules := k.rules
	out := Outcome{Started: p.Started(), Complete: true, Final: true, Cost: p.Fixed, Allowed: p.Fixed}
	inside, brands := make(map[int64]bool), make(map[string]bool)
	for _, l := range k.linesOf(p.ID) {
		r := LineResult{Line: l, Normal: l.Baseline}
		r.Product, _ = k.s.products.Get(k.tx, l.ProductID)
		inside[l.ProductID] = true
		if r.Product.Brand != "" {
			brands[r.Product.Brand] = true
		}
		if b := k.baseline(p.CustomerID, l.ProductID, p.From, p.ID); b.OK {
			r.Normal, r.Measured = b.Units, true
		}
		units := k.series(p.CustomerID, l.ProductID)
		r.Units, r.Base, r.Need, r.Have = during(units, r.Normal, p.From, p.To)
		// Shoppers stock up. The first full weeks after the end show what was only
		// bought earlier. Weeks with another promotion say nothing and are left out.
		others := k.promoted(p.CustomerID, l.ProductID, p.ID)
		for i := 1; i <= int(rules.PostWeeks); i++ {
			m := Monday(p.To).AddDate(0, 0, 7*i)
			if anyOverlap(m, others) {
				continue
			}
			r.DipNeed++
			if u, found := units[weekKey(m)]; found {
				r.DipHave++
				r.Dip += u - r.Normal
			}
		}
		r.Dip = math.Min(0, r.Dip)
		r.Cost = l.Off.times(r.Units)
		r.Earned = l.Margin().times(r.Extra() + r.Dip)
		out.Cost += r.Cost
		out.Earned += r.Earned
		out.Units += r.Units
		out.Base += r.Base
		out.PlanUnits += l.Baseline * p.Weeks() * (1 + l.Uplift/100)
		out.Complete = out.Complete && r.Have == r.Need
		out.Final = out.Final && r.Have == r.Need && r.DipHave == r.DipNeed
		out.Lines = append(out.Lines, r)
	}
	if p.Funding == ClaimBack {
		out.Allowed = out.Cost
	}
	if len(out.Lines) == 0 {
		out.Complete, out.Final = false, false
	}
	for _, x := range k.s.products.List(k.tx, func(x Product) bool { return !inside[x.ID] && brands[x.Brand] }) {
		b := k.baseline(p.CustomerID, x.ID, p.From, 0)
		if !b.OK || len(overlapping(k.promoted(p.CustomerID, x.ID, 0), p.From, p.To)) > 0 {
			continue
		}
		sold, base, _, have := during(k.series(p.CustomerID, x.ID), b.Units, p.From, p.To)
		if have > 0 && sold < base {
			lost := Stolen{Product: x, Units: sold - base, Margin: x.Margin().times(sold - base)}
			out.Stolen = append(out.Stolen, lost)
			out.Lost += lost.Margin
		}
	}
	if p.Status == StateClosed {
		out.Cost = p.FinalCost
	}
	return out
}

func overlapping(list []Promotion, from, to time.Time) []Promotion {
	var out []Promotion
	for _, p := range list {
		if !p.From.After(to) && !from.After(p.To) {
			out = append(out, p)
		}
	}
	return out
}

// Past is an earlier promotion of a product, to help with the next uplift.
type Past struct {
	Promotion Promotion
	Off       float64 // discount in percent
	Expected  float64
	Lift      float64
}

// pastLifts lists measured promotions of a product at a customer, newest first.
func (k *book) pastLifts(customer, product, except int64) []Past {
	var out []Past
	for _, p := range reversed(k.promoted(customer, product, except)) {
		if !p.Ended() || p.Status == StateSubmitted {
			continue
		}
		for _, r := range k.outcome(p).Lines {
			if r.ProductID == product && r.Have == r.Need && r.Base > 0 {
				out = append(out, Past{Promotion: p, Off: r.OffPercent(), Expected: r.Uplift, Lift: r.Lift()})
			}
		}
	}
	return out
}
