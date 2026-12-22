package domain

import (
	"fmt"
	"sort"

	"zenvosoft.com/trade-promotion-management-system/internal/platform/audit"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/fault"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/store"
)

func (s *Service) rules(tx *store.Tx) Settings {
	x, found := s.settings.First(tx, every[Settings])
	if !found {
		x = Settings{BaseWeeks: 8, MinWeeks: 3, PostWeeks: 2, Tolerance: 2}
	}
	return x
}

// Rules returns the settings.
func (s *Service) Rules() (Settings, error) {
	var x Settings
	err := s.db.View(func(tx *store.Tx) error {
		x = s.rules(tx)
		return nil
	})
	return x, err
}

// SaveRules stores the settings.
func (s *Service) SaveRules(actor string, in Settings) error {
	if in.MinWeeks > in.BaseWeeks {
		return fault.Invalid("min_weeks", "The minimum cannot be more than the weeks looked at.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		in.Meta = s.rules(tx).Meta
		var err error
		if in.ID == 0 {
			err = s.settings.Insert(tx, &in)
		} else {
			err = s.settings.Update(tx, &in)
		}
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "changed", "settings", in.ID, fmt.Sprintf("baseline %d weeks, at least %d, dip %d weeks, approval limit %s, tolerance %g%%, target %g%%",
			in.BaseWeeks, in.MinWeeks, in.PostWeeks, in.ApprovalLimit, in.Tolerance, in.TargetROI))
	})
}

// Customers lists customers by code.
func (s *Service) Customers(q string, activeOnly bool) ([]Customer, error) {
	var out []Customer
	err := s.db.View(func(tx *store.Tx) error {
		out = s.customers.List(tx, func(c Customer) bool { return has(c.Label(), q) && (c.Active || !activeOnly) })
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// CustomerByID returns one customer.
func (s *Service) CustomerByID(id int64) (Customer, error) {
	var c Customer
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		c, err = s.customers.Get(tx, id)
		return err
	})
	return c, err
}

// SaveCustomer adds a customer (id 0) or changes one.
func (s *Service) SaveCustomer(actor string, id int64, in Customer) (int64, error) {
	in.Code = code(in.Code)
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.customers.First(tx, func(c Customer) bool { return c.Code == in.Code && c.ID != id }); dup {
			return fault.Invalid("code", "Customer code %s is already used.", in.Code)
		}
		action := "created"
		if id == 0 {
			if err := s.customers.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
		} else {
			old, err := s.customers.Get(tx, id)
			if err != nil {
				return err
			}
			if old.Active && !in.Active {
				if n := s.promotions.Count(tx, func(p Promotion) bool {
					return p.CustomerID == id && (p.Status == StateSubmitted || p.Status == StateApproved)
				}); n > 0 {
					return fault.Invalid("", "%d promotions of this customer are not closed yet.", n)
				}
			}
			in.Meta, action = old.Meta, "updated"
			if err := s.customers.Update(tx, &in); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, action, "customer", id, fmt.Sprintf("%s, account manager %s, active %t", in.Label(), in.Owner, in.Active))
	})
	return id, err
}

// Products lists products by code.
func (s *Service) Products(q string, activeOnly bool) ([]Product, error) {
	var out []Product
	err := s.db.View(func(tx *store.Tx) error {
		out = s.products.List(tx, func(p Product) bool { return has(p.Label()+" "+p.Brand, q) && (p.Active || !activeOnly) })
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// ProductByID returns one product.
func (s *Service) ProductByID(id int64) (Product, error) {
	var p Product
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		p, err = s.products.Get(tx, id)
		return err
	})
	return p, err
}

// SaveProduct adds a product (id 0) or changes one. Plans that exist keep the
// price and cost they were made with.
func (s *Service) SaveProduct(actor string, id int64, in Product) (int64, error) {
	in.Code = code(in.Code)
	if in.Cost >= in.Price {
		return 0, fault.Invalid("cost", "The cost must be below the price. Without a margin no promotion can pay back.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.products.First(tx, func(p Product) bool { return p.Code == in.Code && p.ID != id }); dup {
			return fault.Invalid("code", "Product code %s is already used.", in.Code)
		}
		action := "created"
		if id == 0 {
			if err := s.products.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
		} else {
			old, err := s.products.Get(tx, id)
			if err != nil {
				return err
			}
			in.Meta, action = old.Meta, "updated"
			if err := s.products.Update(tx, &in); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, action, "product", id, fmt.Sprintf("%s, price %s, cost %s, active %t", in.Label(), in.Price, in.Cost, in.Active))
	})
	return id, err
}

// FundRow is a fund with what is left of it.
type FundRow struct {
	Fund
	Customer  Customer
	Requested Money // plans that wait for approval
	Committed Money // approved plans that are not closed
	Spent     Money // closed promotions, at their final cost
	Count     int
}

// Left is amount - committed - spent.
func (f FundRow) Left() Money { return f.Amount - f.Committed - f.Spent }

// Used is the committed and spent part in percent.
func (f FundRow) Used() float64 { return ratio(float64(f.Committed+f.Spent), float64(f.Amount)) }

// ForText names the customers the fund is for.
func (f FundRow) ForText() string {
	if f.CustomerID == 0 {
		return "Every customer"
	}
	return f.Customer.Label()
}

func (k *book) fundRow(f Fund) FundRow {
	r := FundRow{Fund: f}
	r.Customer, _ = k.s.customers.Get(k.tx, f.CustomerID)
	for _, p := range k.s.promotions.List(k.tx, func(p Promotion) bool { return p.FundID == f.ID && p.Live() }) {
		r.Count++
		switch p.Status {
		case StateSubmitted:
			r.Requested += k.plan(p).Cost
		case StateApproved:
			r.Committed += k.plan(p).Cost
		case StateClosed:
			r.Spent += p.FinalCost
		}
	}
	return r
}

// Funds lists funds, the latest period first.
func (s *Service) Funds(openOnly bool) ([]FundRow, error) {
	var out []FundRow
	err := s.db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		for _, f := range s.funds.List(tx, func(f Fund) bool { return !openOnly || !f.Closed }) {
			out = append(out, k.fundRow(f))
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].From.After(out[b].From) })
	return out, err
}

// FundView is everything on a fund's page.
type FundView struct {
	FundRow
	Promotions []PromotionRow
	History    []audit.Entry
}

// FundByID returns one fund with its promotions.
func (s *Service) FundByID(id int64) (FundView, error) {
	var v FundView
	err := s.db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		f, err := s.funds.Get(tx, id)
		if err != nil {
			return err
		}
		v.FundRow = k.fundRow(f)
		v.Promotions = k.promotionRows(func(p Promotion) bool { return p.FundID == id })
		v.History = s.audit.For(tx, "fund", id)
		return nil
	})
	return v, err
}

// SaveFund adds a fund (id 0) or changes one. The amount cannot drop below what
// is already promised.
func (s *Service) SaveFund(actor string, id int64, in Fund) (int64, error) {
	if in.To.Before(in.From) {
		return 0, fault.Invalid("to", "The last day is before the first day.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		k := s.open(tx)
		if _, dup := s.funds.First(tx, func(f Fund) bool { return code(f.Name) == code(in.Name) && f.ID != id }); dup {
			return fault.Invalid("name", "There is already a fund with this name.")
		}
		if in.CustomerID != 0 {
			if _, err := s.customers.Get(tx, in.CustomerID); err != nil {
				return err
			}
		}
		detail := fmt.Sprintf("%s, %s, %s to %s, closed %t", in.Name, in.Amount, day(in.From), day(in.To), in.Closed)
		if id == 0 {
			if err := s.funds.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
			return s.audit.Add(tx, actor, "created", "fund", id, detail)
		}
		old, err := s.funds.Get(tx, id)
		if err != nil {
			return err
		}
		row := k.fundRow(old)
		if promised := row.Committed + row.Spent; in.Amount < promised {
			return fault.Invalid("amount", "%s is already committed or spent.", promised)
		}
		if clash, found := s.promotions.First(tx, func(p Promotion) bool {
			return p.FundID == id && p.Live() && (p.From.Before(in.From) || p.From.After(in.To) || (in.CustomerID != 0 && p.CustomerID != in.CustomerID))
		}); found {
			return fault.Invalid("", "%s would no longer fit this fund.", clash.Number())
		}
		in.Meta = old.Meta
		if err := s.funds.Update(tx, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "fund", id, detail)
	})
	return id, err
}
