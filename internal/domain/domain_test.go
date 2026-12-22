package domain

import (
	"math"
	"testing"
	"time"

	"zenvosoft.com/trade-promotion-management-system/internal/platform/audit"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/store"
)

func date(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.01 {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// A promotion from Wednesday to Sunday a week later touches two weeks. The two
// free days of the first week count as normal sales.
func TestDuring(t *testing.T) {
	units := map[string]float64{"2026-03-02": 90, "2026-03-09": 140}
	sold, base, need, have := during(units, 70, date("2026-03-04"), date("2026-03-15"))
	near(t, "sold", sold, 90-20+140)
	near(t, "base", base, 50+70)
	if need != 2 || have != 2 {
		t.Errorf("need %d, have %d", need, have)
	}
	if _, _, need, have = during(units, 70, date("2026-03-09"), date("2026-03-17")); need != 2 || have != 1 {
		t.Errorf("missing week: need %d, have %d", need, have)
	}
}

func TestOutcomeWithDipAndLostSales(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := New(db, audit.New(db))
	if err := db.Load(); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := Promotion{CustomerID: 1, FundID: 1, Funding: ClaimBack, Status: StateApproved, From: date("2026-03-02"), To: date("2026-03-15"), Fixed: 5000}
	other := Promotion{CustomerID: 1, FundID: 1, Funding: ClaimBack, Status: StateClosed, From: date("2026-02-02"), To: date("2026-02-08")}
	err = db.Update(func(tx *store.Tx) error {
		a := Product{Code: "A", Brand: "X", Price: 200, Cost: 80, Active: true}
		b := Product{Code: "B", Brand: "X", Price: 150, Cost: 70, Active: true}
		for _, x := range []*Product{&a, &b} {
			if err := s.products.Insert(tx, x); err != nil {
				return err
			}
		}
		for _, x := range []*Promotion{&p, &other} {
			if err := s.promotions.Insert(tx, x); err != nil {
				return err
			}
		}
		for _, l := range []Line{
			{PromotionID: p.ID, ProductID: a.ID, Baseline: 100, Uplift: 80, Off: 20, Price: 200, Cost: 80},
			{PromotionID: other.ID, ProductID: a.ID, Baseline: 100, Off: 20, Price: 200, Cost: 80},
		} {
			if err := s.lines.Insert(tx, &l); err != nil {
				return err
			}
		}
		// The week of 2 February had a promotion and must not count as normal.
		for week, units := range map[string][2]float64{
			"2026-01-26": {90, 50}, "2026-02-02": {500, 50}, "2026-02-09": {110, 50}, "2026-02-16": {100, 50}, "2026-02-23": {100, 50},
			"2026-03-02": {200, 40}, "2026-03-09": {200, 40}, "2026-03-16": {70, 50}, "2026-03-23": {95, 50},
		} {
			for i, id := range []int64{a.ID, b.ID} {
				if err := s.weeks.Insert(tx, &Week{CustomerID: 1, ProductID: id, Start: date(week), Units: units[i]}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		b := k.baseline(1, 1, p.From, p.ID)
		near(t, "baseline", b.Units, 100)
		if b.Weeks != 4 || b.Skipped != 1 || b.Missing != 3 {
			t.Errorf("baseline from %+v", b)
		}
		plan := k.plan(p)
		near(t, "plan cost", plan.Cost.Float(), 122)
		near(t, "plan return", plan.ROI(), 70.0/122*100)
		near(t, "break-even", plan.BreakEven, 45)
		o := k.outcome(p)
		near(t, "dip", o.Lines[0].Dip, -35)
		near(t, "cost", o.Cost.Float(), 130)
		near(t, "earned", o.Earned.Float(), (200-35)*1.20)
		near(t, "lost", o.Lost.Float(), -20*0.80)
		near(t, "profit", o.Profit().Float(), 198-16-130)
		if !o.Final {
			t.Error("all weeks are reported, but the result is not final")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMonday(t *testing.T) {
	for in, want := range map[string]string{"2026-03-29": "2026-03-23", "2026-03-30": "2026-03-30", "2026-01-01": "2025-12-29"} {
		if got := Monday(date(in)); !got.Equal(date(want)) {
			t.Errorf("Monday(%s) = %s, want %s", in, got, want)
		}
	}
	if n := weekIndex(date("2026-03-02"), date("2026-04-06")); n != 5 {
		t.Errorf("weekIndex over the change of clocks = %d, want 5", n)
	}
}
