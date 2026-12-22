package domain

import (
	"fmt"
	"math"
	"sort"

	"zenvosoft.com/trade-promotion-management-system/internal/platform/audit"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/fault"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/store"
)

// ClaimRow is a claim with its customer and promotion.
type ClaimRow struct {
	Claim
	Customer  Customer
	Promotion Promotion
}

func (s *Service) claimRows(tx *store.Tx, keep func(Claim) bool) []ClaimRow {
	list := reversed(s.claims.List(tx, keep))
	out := make([]ClaimRow, 0, len(list))
	for _, c := range list {
		r := ClaimRow{Claim: c}
		r.Customer, _ = s.customers.Get(tx, c.CustomerID)
		r.Promotion, _ = s.promotions.Get(tx, c.PromotionID)
		out = append(out, r)
	}
	return out
}

// Claims lists claims, newest first. status "waiting" means without a decision.
func (s *Service) Claims(q, status string, customer int64) ([]ClaimRow, error) {
	var out []ClaimRow
	err := s.db.View(func(tx *store.Tx) error {
		out = s.claimRows(tx, func(c Claim) bool {
			return has(c.Number()+" "+c.Ref, q) && (customer == 0 || c.CustomerID == customer) &&
				(status == "" || c.Status == status || (status == "waiting" && c.Waiting()))
		})
		return nil
	})
	return out, err
}

// ClaimCheck compares a claim with what the promotion really cost.
//
//	allowed   = units sold in the promotion x discount + fee (claimed back)
//	          = fee only (discount already on our invoices)
//	open part = allowed - settled claims
//	too much  = claim - open part - tolerance
type ClaimCheck struct {
	Allowed   Money
	Settled   Money // other claims that were settled
	Tolerance Money
	Complete  bool // every week of the promotion is reported
}

// Room is what may still be claimed.
func (c ClaimCheck) Room() Money { return max(0, c.Allowed-c.Settled) }

// Over is the part of an amount that is not covered, after the tolerance.
func (c ClaimCheck) Over(amount Money) Money { return max(0, amount-c.Room()-c.Tolerance) }

func (k *book) checkClaim(c Claim) ClaimCheck {
	p, err := k.s.promotions.Get(k.tx, c.PromotionID)
	if err != nil {
		return ClaimCheck{}
	}
	o := k.outcome(p)
	out := ClaimCheck{Allowed: o.Allowed, Complete: o.Complete || p.Funding == OffInvoice}
	for _, x := range k.s.claims.List(k.tx, func(x Claim) bool { return x.PromotionID == p.ID && x.ID != c.ID && x.Status == ClaimSettled }) {
		out.Settled += x.Settled
	}
	out.Tolerance = Money(math.Round(float64(out.Allowed) * k.rules.Tolerance / 100))
	return out
}

// ClaimView is everything on a claim's page.
type ClaimView struct {
	ClaimRow
	Check   ClaimCheck
	Matches []PromotionRow // promotions of the customer it could belong to
	History []audit.Entry
}

// Over is the part of the claim that is not covered.
func (v ClaimView) Over() Money { return v.Check.Over(v.Amount) }

// ClaimByID returns one claim with its check.
func (s *Service) ClaimByID(id int64) (ClaimView, error) {
	var v ClaimView
	err := s.db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		c, err := s.claims.Get(tx, id)
		if err != nil {
			return err
		}
		v.ClaimRow = s.claimRows(tx, func(x Claim) bool { return x.ID == id })[0]
		v.Check = k.checkClaim(c)
		if c.Waiting() {
			v.Matches = k.promotionRows(func(p Promotion) bool { return matchable(p, c) })
		}
		v.History = s.audit.For(tx, "claim", id)
		return nil
	})
	return v, err
}

// matchable reports whether a claim can belong to a promotion: same customer,
// approved, and begun when the claim was written.
func matchable(p Promotion, c Claim) bool {
	return p.CustomerID == c.CustomerID && p.Status == StateApproved && !p.From.After(c.Date)
}

// AddClaim registers a claim. The number of the customer's document must be new
// for that customer, because the same bill often arrives twice.
func (s *Service) AddClaim(actor string, c Claim) (int64, error) {
	if c.Date.After(Today()) {
		return 0, fault.Invalid("date", "The date is in the future.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		customer, err := s.customers.Get(tx, c.CustomerID)
		if err != nil {
			return err
		}
		if x, dup := s.claims.First(tx, func(x Claim) bool { return x.CustomerID == c.CustomerID && code(x.Ref) == code(c.Ref) }); dup {
			return fault.Invalid("ref", "%s already sent the document %s. It is %s, %s.", customer.Name, c.Ref, x.Number(), x.StatusText())
		}
		c.Status, c.Settled = ClaimOpen, 0
		if c.PromotionID != 0 {
			p, err := s.promotions.Get(tx, c.PromotionID)
			if err != nil {
				return err
			}
			if !matchable(p, c) {
				return fault.Invalid("promotion_id", "%s does not fit this claim: other customer, not approved, or it began after the claim.", p.Number())
			}
		}
		if err := s.claims.Insert(tx, &c); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "registered", "claim", c.ID, fmt.Sprintf("%s of %s, document %s", c.Amount, customer.Label(), c.Ref))
	})
	return c.ID, err
}

// APIClaim registers a claim from another system, which knows codes and numbers
// instead of record IDs.
func (s *Service) APIClaim(actor, customer, promotion string, c Claim) (int64, error) {
	err := s.db.View(func(tx *store.Tx) error {
		x, found := s.customers.First(tx, func(x Customer) bool { return x.Code == code(customer) })
		if !found {
			return fault.Invalid("customer", "There is no customer with the code %s.", code(customer))
		}
		c.CustomerID = x.ID
		if promotion == "" {
			return nil
		}
		p, found := s.promotions.First(tx, func(p Promotion) bool { return p.Number() == code(promotion) })
		if !found {
			return fault.Invalid("promotion", "There is no promotion with the number %s.", code(promotion))
		}
		c.PromotionID = p.ID
		return nil
	})
	if err != nil {
		return 0, err
	}
	return s.AddClaim(actor, c)
}

func (s *Service) waitingClaim(tx *store.Tx, id int64) (Claim, error) {
	c, err := s.claims.Get(tx, id)
	if err == nil && !c.Waiting() {
		err = fault.Invalid("", "%s was already decided: %s.", c.Number(), c.StatusText())
	}
	return c, err
}

// Match says which promotion a claim is for.
func (s *Service) Match(actor string, id, promotion int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.waitingClaim(tx, id)
		if err != nil {
			return err
		}
		p, err := s.promotions.Get(tx, promotion)
		if err != nil {
			return err
		}
		if !matchable(p, c) {
			return fault.Invalid("", "%s does not fit this claim.", p.Number())
		}
		c.PromotionID = promotion
		if err := s.claims.Update(tx, &c); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "matched", "claim", id, p.Number())
	})
}

// Settle accepts a claim, in full or in part. More than the promotion allows
// needs a manager and a reason.
func (s *Service) Settle(actor string, manager bool, id int64, amount Money, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		k := s.open(tx)
		c, err := s.waitingClaim(tx, id)
		if err != nil {
			return err
		}
		if c.PromotionID == 0 {
			return fault.Invalid("", "Match the claim with a promotion first.")
		}
		if amount <= 0 || amount > c.Amount {
			return fault.Invalid("", "Settle an amount from 0.01 to %s, or reject the claim.", c.Amount)
		}
		check := k.checkClaim(c)
		over := check.Over(amount)
		switch {
		case (over > 0 || !check.Complete) && !manager:
			if !check.Complete {
				return fault.Invalid("", "The sales weeks of the promotion are not complete, so the claim cannot be checked. A manager can still settle it.")
			}
			return fault.Invalid("", "%s more than the promotion allows. Settle at most %s, dispute the claim, or ask a manager.", over, check.Room()+check.Tolerance)
		case (over > 0 || !check.Complete || amount < c.Amount) && note == "":
			return fault.Invalid("", "Give a reason: the amount differs from the claim or could not be confirmed.")
		}
		c.Status, c.Settled, c.Note, c.DecidedBy = ClaimSettled, amount, note, actor
		if err := s.claims.Update(tx, &c); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "settled", "claim", id, fmt.Sprintf("%s of %s, above the allowed amount by %s. %s", amount, c.Amount, over, note))
	})
}

// Refuse disputes or rejects a claim.
func (s *Service) Refuse(actor string, id int64, final bool, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.waitingClaim(tx, id)
		if err != nil {
			return err
		}
		action := "disputed"
		if final {
			action = ClaimRejected
		} else if c.Status == ClaimDisputed {
			return fault.Invalid("", "%s is already disputed.", c.Number())
		}
		c.Status, c.Note, c.DecidedBy = action, note, actor
		if err := s.claims.Update(tx, &c); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, action, "claim", id, note)
	})
}

// Liability is what customers can still claim for one promotion.
type Liability struct {
	PromotionRow
	Expected Money // measured cost when all weeks are known, else the larger of plan and measured
	Settled  Money
}

// Open is expected - settled.
func (l Liability) Open() Money { return max(0, l.Expected-l.Settled) }

// Liabilities lists begun promotions that are not closed, the largest open
// amount first. This is the accrual for the books.
func (s *Service) Liabilities() ([]Liability, error) {
	var out []Liability
	err := s.db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		for _, r := range k.promotionRows(func(p Promotion) bool { return p.Status == StateApproved && p.Started() }) {
			l := Liability{PromotionRow: r, Expected: r.Outcome.Allowed}
			if !r.Outcome.Complete {
				planned := r.Fixed
				if r.Funding == ClaimBack {
					planned = r.Plan.Cost
				}
				l.Expected = max(planned, r.Outcome.Allowed)
			}
			for _, c := range s.claims.List(tx, func(c Claim) bool { return c.PromotionID == r.ID }) {
				l.Settled += c.Settled
			}
			out = append(out, l)
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Open() > out[b].Open() })
	return out, err
}
