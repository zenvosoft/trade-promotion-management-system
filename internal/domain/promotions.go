package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/trade-promotion-management-system/internal/platform/audit"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/fault"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/store"
)

// Mechanics are the usual forms of a promotion.
var Mechanics = []string{"Price off", "Multi-buy", "Leaflet or ad", "Display", "Price off with display", "Bonus pack", "Sampling", "Other"}

// maxDays is the longest promotion. Something longer is a price change.
const maxDays = 182

// PromotionRow is a promotion with what a list needs.
type PromotionRow struct {
	Promotion
	Customer Customer
	Fund     Fund
	Plan     Plan
	Outcome  Outcome
}

// PlanROI is the forecast return, for lists.
func (r PromotionRow) PlanROI() float64 { return r.Plan.ROI() }

func (k *book) promotionRow(p Promotion) PromotionRow {
	r := PromotionRow{Promotion: p, Plan: k.plan(p)}
	r.Customer, _ = k.s.customers.Get(k.tx, p.CustomerID)
	r.Fund, _ = k.s.funds.Get(k.tx, p.FundID)
	if p.Status == StateClosed || (p.Status == StateApproved && p.Started()) {
		r.Outcome = k.outcome(p)
	}
	return r
}

func (k *book) promotionRows(keep func(Promotion) bool) []PromotionRow {
	list := k.s.promotions.List(k.tx, keep)
	sort.SliceStable(list, func(a, b int) bool { return list[a].From.After(list[b].From) })
	out := make([]PromotionRow, 0, len(list))
	for _, p := range list {
		out = append(out, k.promotionRow(p))
	}
	return out
}

// Filter selects promotions for lists and exports.
type Filter struct {
	Q        string
	State    string // a stored state, or "running" and "evaluate"
	Customer int64
}

func (f Filter) keep(p Promotion) bool {
	if (f.Customer != 0 && p.CustomerID != f.Customer) || !has(p.Number()+" "+p.Name+" "+p.Mechanic, f.Q) {
		return false
	}
	switch f.State {
	case "running":
		return p.StatusText() == "Running"
	case "evaluate":
		return p.StatusText() == "To evaluate"
	}
	return f.State == "" || p.Status == f.State
}

// Promotions lists promotions, the latest start first.
func (s *Service) Promotions(f Filter) ([]PromotionRow, error) {
	var out []PromotionRow
	err := s.db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		out = k.promotionRows(f.keep)
		return nil
	})
	return out, err
}

// LineHelp is what the planner should know before typing an uplift.
type LineHelp struct {
	Product  Product
	Baseline Baseline
	Past     []Past
}

// PromotionView is everything on a promotion's page.
type PromotionView struct {
	PromotionRow
	FundRow  FundRow
	Help     []LineHelp // while it is a draft
	Warnings []string
	Claims   []ClaimRow
	Settled  Money
	Waiting  int // claims without a decision
	Rules    Settings
	History  []audit.Entry
}

// PromotionByID returns one promotion with plan, result and claims.
func (s *Service) PromotionByID(id int64) (PromotionView, error) {
	var v PromotionView
	err := s.db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		p, err := s.promotions.Get(tx, id)
		if err != nil {
			return err
		}
		v.PromotionRow, v.Rules = k.promotionRow(p), s.rules(tx)
		if v.Fund.ID != 0 {
			v.FundRow = k.fundRow(v.Fund)
		}
		if p.Status == StateDraft || p.Status == StateSubmitted {
			_, v.Warnings = k.examine(p, v.Plan)
		}
		if p.Status == StateDraft {
			for _, l := range v.Plan.Lines {
				v.Help = append(v.Help, LineHelp{Product: l.Product, Baseline: k.baseline(p.CustomerID, l.ProductID, p.From, id), Past: k.pastLifts(p.CustomerID, l.ProductID, id)})
			}
		}
		v.Claims = s.claimRows(tx, func(c Claim) bool { return c.PromotionID == id })
		for _, c := range v.Claims {
			v.Settled += c.Settled
			if c.Waiting() {
				v.Waiting++
			}
		}
		v.History = s.audit.For(tx, "promotion", id)
		return nil
	})
	return v, err
}

// SavePromotion adds a draft (id 0) or changes one. When the dates or the
// customer change, calculated baselines are worked out again.
func (s *Service) SavePromotion(actor string, id int64, in Promotion) (int64, error) {
	if in.To.Before(in.From) {
		return 0, fault.Invalid("to", "The last day is before the first day.")
	}
	if in.Days() > maxDays {
		return 0, fault.Invalid("to", "A promotion can last at most %d days. Anything longer is a price change.", maxDays)
	}
	err := s.db.Update(func(tx *store.Tx) error {
		k := s.open(tx)
		c, err := s.customers.Get(tx, in.CustomerID)
		if err != nil {
			return err
		}
		if !c.Active {
			return fault.Invalid("customer_id", "%s is not active.", c.Label())
		}
		if err := s.fits(tx, in); err != nil {
			return err
		}
		in.Status = StateDraft
		detail := fmt.Sprintf("%s at %s, %s to %s, fee %s", in.Name, c.Label(), day(in.From), day(in.To), in.Fixed)
		if id == 0 {
			if err := s.promotions.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
			return s.audit.Add(tx, actor, "created", "promotion", id, detail)
		}
		old, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		in.Meta, in.ReturnNote, in.Reason = old.Meta, old.ReturnNote, old.Reason
		if err := s.promotions.Update(tx, &in); err != nil {
			return err
		}
		if old.CustomerID != in.CustomerID || !old.From.Equal(in.From) {
			for _, l := range k.linesOf(id) {
				if l.Typed {
					continue
				}
				b := k.baseline(in.CustomerID, l.ProductID, in.From, id)
				if !b.OK {
					return fault.Invalid("", "There are not enough sales weeks to work out a baseline for these dates. Remove the products first.")
				}
				l.Baseline = b.Units
				if err := s.lines.Update(tx, &l); err != nil {
					return err
				}
			}
		}
		return s.audit.Add(tx, actor, "updated", "promotion", id, detail)
	})
	return id, err
}

// fits checks that the fund covers the customer and the first day.
func (s *Service) fits(tx *store.Tx, p Promotion) error {
	f, err := s.funds.Get(tx, p.FundID)
	if err != nil {
		return err
	}
	switch {
	case f.Closed:
		return fault.Invalid("fund_id", "The fund %s is closed.", f.Name)
	case f.CustomerID != 0 && f.CustomerID != p.CustomerID:
		return fault.Invalid("fund_id", "The fund %s belongs to another customer.", f.Name)
	case p.From.Before(f.From) || p.From.After(f.To):
		return fault.Invalid("fund_id", "The fund %s pays for promotions that start from %s to %s.", f.Name, day(f.From), day(f.To))
	}
	return nil
}

func (s *Service) draft(tx *store.Tx, id int64) (Promotion, error) {
	p, err := s.promotions.Get(tx, id)
	if err == nil && p.Status != StateDraft {
		err = fault.Invalid("", "%s is \"%s\". Only a draft can be changed.", p.Number(), p.StatusText())
	}
	return p, err
}

// SetLine adds a product to a draft or replaces its numbers. baseline 0 means
// that it is worked out from the sales data.
func (s *Service) SetLine(actor string, id, productID int64, baseline, uplift float64, off Money) error {
	return s.db.Update(func(tx *store.Tx) error {
		k := s.open(tx)
		p, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		x, err := s.products.Get(tx, productID)
		if err != nil {
			return err
		}
		if !x.Active {
			return fault.Invalid("product_id", "%s is not active.", x.Label())
		}
		if off >= x.Price {
			return fault.Invalid("off", "The discount must be below the price of %s.", x.Price)
		}
		l, found := s.lines.First(tx, func(l Line) bool { return l.PromotionID == id && l.ProductID == productID })
		l.PromotionID, l.ProductID, l.Uplift, l.Off, l.Price, l.Cost = id, productID, uplift, off, x.Price, x.Cost
		l.Baseline, l.Typed = baseline, baseline > 0
		if !l.Typed {
			b := k.baseline(p.CustomerID, productID, p.From, id)
			if !b.OK {
				return fault.Invalid("baseline", "Only %d usable sales weeks before the start, %d are needed. Type the normal weekly units yourself.", b.Weeks, s.rules(tx).MinWeeks)
			}
			l.Baseline = b.Units
		}
		if found {
			err = s.lines.Update(tx, &l)
		} else {
			err = s.lines.Insert(tx, &l)
		}
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "set product", "promotion", id, fmt.Sprintf("%s, %s off, baseline %.1f a week, uplift %g%%", x.Code, off, l.Baseline, uplift))
	})
}

// RemoveLine takes a product off a draft.
func (s *Service) RemoveLine(actor string, id, lineID int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.draft(tx, id); err != nil {
			return err
		}
		l, err := s.lines.Get(tx, lineID)
		if err != nil {
			return err
		}
		if l.PromotionID != id {
			return store.ErrNotFound
		}
		x, err := s.products.Get(tx, l.ProductID)
		if err != nil {
			return err
		}
		if err := s.lines.Delete(tx, lineID); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "removed product", "promotion", id, x.Code)
	})
}

// examine returns what forbids a promotion and what only needs a reason.
func (k *book) examine(p Promotion, plan Plan) (blocks, warnings []string) {
	if len(plan.Lines) == 0 {
		blocks = append(blocks, "Add at least one product.")
	}
	if plan.Cost <= 0 {
		blocks = append(blocks, "The promotion costs nothing. Enter a discount or a fee.")
	}
	if !p.From.After(Today()) {
		warnings = append(warnings, "The first day is not in the future. The approval comes after the fact.")
	}
	for _, l := range plan.Lines {
		for _, x := range overlapping(k.promoted(p.CustomerID, l.ProductID, p.ID), p.From, p.To) {
			blocks = append(blocks, fmt.Sprintf("%s is already in %s at this customer from %s to %s.", l.Product.Code, x.Number(), day(x.From), day(x.To)))
		}
		if l.Off > l.Margin() {
			warnings = append(warnings, fmt.Sprintf("%s is sold %s below cost.", l.Product.Code, l.Off-l.Margin()))
		}
	}
	if f, err := k.s.funds.Get(k.tx, p.FundID); err == nil && p.Status != StateApproved {
		if left := k.fundRow(f).Left(); plan.Cost > left {
			blocks = append(blocks, fmt.Sprintf("The fund %s has %s left, but the plan costs %s.", f.Name, left, plan.Cost))
		}
	}
	if target := k.rules.TargetROI; len(plan.Lines) > 0 && plan.ROI() < target {
		warnings = append(warnings, fmt.Sprintf("The expected return of %.1f%% is below the target of %g%%.", plan.ROI(), target))
	}
	return blocks, warnings
}

// Submit sends a draft for approval. Warnings need a reason.
func (s *Service) Submit(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		k := s.open(tx)
		p, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		if err := s.fits(tx, p); err != nil {
			return err
		}
		plan := k.plan(p)
		blocks, warnings := k.examine(p, plan)
		if len(blocks) > 0 {
			return fault.Invalid("", "%s", strings.Join(blocks, " "))
		}
		if len(warnings) > 0 && reason == "" {
			return fault.Invalid("", "%s Give a reason why it should run anyway.", strings.Join(warnings, " "))
		}
		p.Status, p.SubmittedBy, p.Reason, p.ReturnNote = StateSubmitted, actor, reason, ""
		if err := s.promotions.Update(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "submitted", "promotion", id, fmt.Sprintf("cost %s, expected return %.1f%%. %s", plan.Cost, plan.ROI(), reason))
	})
}

// Approve releases the money. The person who submitted a plan cannot approve it,
// and above the approval limit only an administrator can.
func (s *Service) Approve(actor string, admin bool, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		k := s.open(tx)
		p, err := s.promotions.Get(tx, id)
		if err != nil {
			return err
		}
		if p.Status != StateSubmitted {
			return fault.Invalid("", "%s is \"%s\" and cannot be approved.", p.Number(), p.StatusText())
		}
		if p.SubmittedBy == actor {
			return fault.Invalid("", "You submitted this promotion. Someone else has to approve it.")
		}
		plan := k.plan(p)
		if limit := s.rules(tx).ApprovalLimit; limit > 0 && plan.Cost > limit && !admin {
			return fault.Invalid("", "The cost of %s is above the approval limit of %s. An administrator has to approve it.", plan.Cost, limit)
		}
		blocks, _ := k.examine(p, plan)
		if len(blocks) > 0 {
			return fault.Invalid("", "%s", strings.Join(blocks, " "))
		}
		p.Status, p.ApprovedBy = StateApproved, actor
		if err := s.promotions.Update(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "approved", "promotion", id, fmt.Sprintf("cost %s, expected return %.1f%%", plan.Cost, plan.ROI()))
	})
}

// SendBack returns a submitted plan, or an approved one that has not started, to
// draft. The money is free again.
func (s *Service) SendBack(actor string, id int64, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.promotions.Get(tx, id)
		if err != nil {
			return err
		}
		switch {
		case p.Status == StateApproved && p.Started():
			return fault.Invalid("", "%s has started. It can only be ended early.", p.Number())
		case p.Status != StateSubmitted && p.Status != StateApproved:
			return fault.Invalid("", "%s is \"%s\" and cannot be sent back.", p.Number(), p.StatusText())
		}
		if s.claims.Count(tx, func(c Claim) bool { return c.PromotionID == id }) > 0 {
			return fault.Invalid("", "There are claims for this promotion.")
		}
		p.Status, p.ReturnNote, p.ApprovedBy = StateDraft, note, ""
		if err := s.promotions.Update(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "sent back", "promotion", id, note)
	})
}

// Cancel ends a plan that never ran.
func (s *Service) Cancel(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.promotions.Get(tx, id)
		if err != nil {
			return err
		}
		if p.Status == StateClosed || p.Status == StateCancelled || (p.Status == StateApproved && p.Started()) {
			return fault.Invalid("", "%s is \"%s\" and cannot be cancelled.", p.Number(), p.StatusText())
		}
		if s.claims.Count(tx, func(c Claim) bool { return c.PromotionID == id && c.Status != ClaimRejected }) > 0 {
			return fault.Invalid("", "There are claims for this promotion. Reject them first.")
		}
		p.Status, p.ReturnNote = StateCancelled, reason
		if err := s.promotions.Update(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "cancelled", "promotion", id, reason)
	})
}

// EndEarly moves the last day of a running promotion to today or later, but
// before the planned end.
func (s *Service) EndEarly(actor string, id int64, last time.Time, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.promotions.Get(tx, id)
		if err != nil {
			return err
		}
		if p.StatusText() != "Running" {
			return fault.Invalid("", "%s is not running.", p.Number())
		}
		if last.Before(Today()) || !last.Before(p.To) {
			return fault.Invalid("", "The new last day must be from today to %s.", day(p.To.AddDate(0, 0, -1)))
		}
		old := p.To
		p.To = last
		if err := s.promotions.Update(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "ended early", "promotion", id, fmt.Sprintf("last day %s instead of %s: %s", day(last), day(old), reason))
	})
}

// Close books the final cost and gives the rest back to the fund. Claims must be
// decided first. Closing without complete sales figures needs the words in lesson.
func (s *Service) Close(actor string, id int64, lesson string) error {
	return s.db.Update(func(tx *store.Tx) error {
		k := s.open(tx)
		p, err := s.promotions.Get(tx, id)
		if err != nil {
			return err
		}
		if p.StatusText() != "To evaluate" {
			return fault.Invalid("", "%s is \"%s\". Only a promotion that is over can be closed.", p.Number(), p.StatusText())
		}
		settled := Money(0)
		for _, c := range s.claims.List(tx, func(c Claim) bool { return c.PromotionID == id }) {
			if c.Waiting() {
				return fault.Invalid("", "Claim %s of the customer still needs a decision.", c.Ref)
			}
			settled += c.Settled
		}
		o := k.outcome(p)
		if !o.Final && lesson == "" {
			return fault.Invalid("", "The sales figures are not complete. Write down why it is closed anyway.")
		}
		p.FinalCost = settled
		if p.Funding == OffInvoice {
			// The discount left with our invoices; claims only cover the fee.
			p.FinalCost = settled + o.Cost - p.Fixed
		}
		p.Status, p.Lesson, p.ClosedAt = StateClosed, lesson, time.Now().UTC()
		if err := s.promotions.Update(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "closed", "promotion", id, fmt.Sprintf("final cost %s. %s", p.FinalCost, lesson))
	})
}

// Copy makes a new draft with the products of an old promotion, moved to a new
// first day.
func (s *Service) Copy(actor string, id int64, from time.Time) (int64, error) {
	copied := int64(0)
	err := s.db.Update(func(tx *store.Tx) error {
		k := s.open(tx)
		p, err := s.promotions.Get(tx, id)
		if err != nil {
			return err
		}
		n := Promotion{
			Name: p.Name, CustomerID: p.CustomerID, FundID: p.FundID, Mechanic: p.Mechanic, Funding: p.Funding,
			From: from, To: from.AddDate(0, 0, p.Days()-1), Fixed: p.Fixed, Goal: p.Goal, Status: StateDraft,
		}
		if err := s.fits(tx, n); err != nil {
			// The period of the old fund may be over. Take one that fits.
			f, found := s.funds.First(tx, func(f Fund) bool {
				x := n
				x.FundID = f.ID
				return s.fits(tx, x) == nil
			})
			if !found {
				return fault.Invalid("", "No open fund covers %s for this customer.", day(from))
			}
			n.FundID = f.ID
		}
		if err := s.promotions.Insert(tx, &n); err != nil {
			return err
		}
		copied = n.ID
		for _, l := range k.linesOf(id) {
			x, err := s.products.Get(tx, l.ProductID)
			if err != nil {
				return err
			}
			if !x.Active || l.Off >= x.Price {
				continue
			}
			l.PromotionID, l.Price, l.Cost = n.ID, x.Price, x.Cost
			if b := k.baseline(n.CustomerID, l.ProductID, n.From, n.ID); b.OK {
				l.Baseline, l.Typed = b.Units, false
			} else {
				l.Typed = true // keep the old number, but show that it is not calculated
			}
			if err := s.lines.Insert(tx, &l); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, "created", "promotion", n.ID, "copy of "+p.Number())
	})
	return copied, err
}
