package domain

import (
	"sort"
	"time"

	"zenvosoft.com/trade-promotion-management-system/internal/platform/store"
)

// Ways to group the results.
const (
	ByMechanic = "mechanic"
	ByCustomer = "customer"
	ByBrand    = "brand"
	ByDepth    = "depth"
)

// GroupRow adds up measured promotions.
type GroupRow struct {
	Name   string
	Count  int
	Paid   int // promotions with a profit
	Units  float64
	Base   float64
	Plan   float64
	Cost   Money
	Earned Money // margin of extra units, dip and lost sales of other products
}

// Profit is earned - cost.
func (g GroupRow) Profit() Money { return g.Earned - g.Cost }

// ROI is profit / cost x 100.
func (g GroupRow) ROI() float64 { return ratio(float64(g.Profit()), float64(g.Cost)) }

// Lift is extra units in percent of the base.
func (g GroupRow) Lift() float64 { return ratio(g.Units-g.Base, g.Base) }

// Accuracy is sold units in percent of the plan.
func (g GroupRow) Accuracy() float64 { return ratio(g.Units, g.Plan) }

func (g *GroupRow) add(units, base, plan float64, cost, earned Money) {
	g.Count++
	if earned > cost {
		g.Paid++
	}
	g.Units += units
	g.Base += base
	g.Plan += plan
	g.Cost += cost
	g.Earned += earned
}

func depth(l Line) string {
	switch p := l.OffPercent(); {
	case p == 0:
		return "No discount"
	case p < 10:
		return "Below 10% off"
	case p < 20:
		return "10 to 20% off"
	case p < 30:
		return "20 to 30% off"
	}
	return "30% off and more"
}

// Results compares promotions whose weeks are all reported and that started in
// from <= start < until. By brand and discount, one promotion counts once for
// each product, and its fee is shared by the units sold.
func (s *Service) Results(by string, from, until time.Time) (groups []GroupRow, rows []PromotionRow, total GroupRow, err error) {
	at := make(map[string]int)
	group := func(name string) *GroupRow {
		n, known := at[name]
		if !known {
			n = len(groups)
			at[name] = n
			groups = append(groups, GroupRow{Name: name})
		}
		return &groups[n]
	}
	total.Name = "Total"
	err = s.db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		for _, r := range k.promotionRows(func(p Promotion) bool {
			return (p.Status == StateApproved || p.Status == StateClosed) && p.Ended() && !p.From.Before(from) && p.From.Before(until)
		}) {
			o := r.Outcome
			if !o.Complete {
				continue
			}
			rows = append(rows, r)
			total.add(o.Units, o.Base, o.PlanUnits, o.Cost, o.Earned+o.Lost)
			switch by {
			case ByCustomer:
				group(r.Customer.Label()).add(o.Units, o.Base, o.PlanUnits, o.Cost, o.Earned+o.Lost)
			case ByBrand, ByDepth:
				lines := Money(0)
				for _, l := range o.Lines {
					lines += l.Cost
				}
				for _, l := range o.Lines {
					name := l.Product.Brand
					if by == ByDepth {
						name = depth(l.Line)
					}
					if name == "" {
						name = "No brand"
					}
					cost := l.Cost
					if o.Units > 0 {
						// The rest is the fee, or what the claims were above or below.
						cost += Money(float64(o.Cost-lines) * l.Units / o.Units)
					}
					group(name).add(l.Units, l.Base, l.Baseline*r.Weeks()*(1+l.Uplift/100), cost, l.Earned)
				}
			default:
				group(r.Mechanic).add(o.Units, o.Base, o.PlanUnits, o.Cost, o.Earned+o.Lost)
			}
		}
		return nil
	})
	sort.SliceStable(groups, func(a, b int) bool { return groups[a].ROI() > groups[b].ROI() })
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].Outcome.ROI() > rows[b].Outcome.ROI() })
	return groups, rows, total, err
}

// CalendarBar is a promotion on the calendar. Column and Span count weeks.
type CalendarBar struct {
	PromotionRow
	Column int // 1 = first week shown
	Span   int
}

// CalendarRow is one customer on the calendar.
type CalendarRow struct {
	Customer Customer
	Bars     []CalendarBar
}

// Calendar lays the live and drafted promotions on weeks from a Monday.
func (s *Service) Calendar(start time.Time, weeks int, customer int64) ([]CalendarRow, error) {
	start = Monday(start)
	end := start.AddDate(0, 0, 7*weeks-1)
	var out []CalendarRow
	err := s.db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		rows := k.promotionRows(func(p Promotion) bool {
			return p.Status != StateCancelled && !p.From.After(end) && !p.To.Before(start) && (customer == 0 || p.CustomerID == customer)
		})
		at := make(map[int64]int)
		for i := len(rows) - 1; i >= 0; i-- { // earliest start first
			r := rows[i]
			n, known := at[r.CustomerID]
			if !known {
				n = len(out)
				at[r.CustomerID] = n
				out = append(out, CalendarRow{Customer: r.Customer})
			}
			first, last := weekIndex(start, r.From), weekIndex(start, r.To)
			first, last = max(first, 0), min(last, weeks-1)
			out[n].Bars = append(out[n].Bars, CalendarBar{PromotionRow: r, Column: first + 1, Span: last - first + 1})
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Customer.Code < out[b].Customer.Code })
	return out, err
}

// weekIndex counts whole weeks from one Monday to the week of t. The half day
// keeps it right when the clocks change in between.
func weekIndex(monday, t time.Time) int {
	days := (Monday(t).Sub(monday).Hours() + 12) / 24
	if days < 0 {
		return -1
	}
	return int(days) / 7
}

// Dashboard is the view of the sales director.
type Dashboard struct {
	Approve  []PromotionRow
	Running  []PromotionRow
	Evaluate []PromotionRow
	Next     []PromotionRow // starts within 28 days
	Claims   []ClaimRow
	Claimed  Money
	Funds    []FundRow
	Open     Money // what can still be claimed
	Year     GroupRow
	Late     []Coverage // customers whose sales data is more than two weeks old
	Empty    bool
}

// Overview collects the dashboard.
func (s *Service) Overview() (Dashboard, error) {
	var d Dashboard
	today := Today()
	err := s.db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		d.Empty = s.products.Count(tx, nil) == 0 || s.customers.Count(tx, nil) == 0
		for _, r := range k.promotionRows(func(p Promotion) bool { return p.Status == StateSubmitted || p.Status == StateApproved }) {
			switch r.StatusText() {
			case "Waiting for approval":
				d.Approve = append(d.Approve, r)
			case "Running":
				d.Running = append(d.Running, r)
			case "To evaluate":
				d.Evaluate = append(d.Evaluate, r)
			case "Approved":
				if r.From.Before(today.AddDate(0, 0, 29)) {
					d.Next = append(d.Next, r)
				}
			}
		}
		d.Claims = s.claimRows(tx, Claim.Waiting)
		for _, c := range d.Claims {
			d.Claimed += c.Amount
		}
		for _, f := range s.funds.List(tx, func(f Fund) bool { return !f.Closed && !today.Before(f.From) && !today.After(f.To) }) {
			d.Funds = append(d.Funds, k.fundRow(f))
		}
		return nil
	})
	if err != nil {
		return d, err
	}
	liabilities, err := s.Liabilities()
	if err != nil {
		return d, err
	}
	for _, l := range liabilities {
		d.Open += l.Open()
	}
	if _, _, d.Year, err = s.Results(ByMechanic, today.AddDate(-1, 0, 0), today.AddDate(0, 0, 1)); err != nil {
		return d, err
	}
	coverage, err := s.SalesCoverage()
	for _, c := range coverage {
		if c.Latest.Before(Monday(today).AddDate(0, 0, -14)) {
			d.Late = append(d.Late, c)
		}
	}
	return d, err
}
