// Package domain holds the rules of trade promotions: planning a discount at a
// retailer, paying for it from a fund, checking the claims and measuring with
// the weekly sales whether it earned its money. It knows nothing about HTTP.
package domain

import (
	"fmt"
	"math"
	"strings"
	"time"

	"zenvosoft.com/trade-promotion-management-system/internal/platform/audit"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/store"
)

// Promotion states. Whether an approved promotion is planned, running or over
// follows from its dates.
const (
	StateDraft     = "draft"
	StateSubmitted = "submitted"
	StateApproved  = "approved"
	StateClosed    = "closed"
	StateCancelled = "cancelled"
)

// How the discount reaches the retailer.
const (
	OffInvoice = "invoice" // our invoices already carry the lower price
	ClaimBack  = "claim"   // the retailer sells cheaper and claims the money
)

// Claim states.
const (
	ClaimOpen     = "open"
	ClaimDisputed = "disputed"
	ClaimSettled  = "settled"
	ClaimRejected = "rejected"
)

// Money is an amount in hundredths of the currency.
type Money int64

// String prints the amount with two decimals.
func (m Money) String() string {
	sign, v := "", int64(m)
	if v < 0 {
		sign, v = "-", -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)
}

// Float is the amount in whole currency units.
func (m Money) Float() float64 { return float64(m) / 100 }

// ToMoney rounds a typed amount to hundredths.
func ToMoney(v float64) Money { return Money(math.Round(v * 100)) }

// times is units x amount, rounded to hundredths.
func (m Money) times(units float64) Money { return Money(math.Round(float64(m) * units)) }

// Settings are the rules of the company. There is one record.
type Settings struct {
	store.Meta
	BaseWeeks     int64   `json:"base_weeks"`     // weeks before the start used for the baseline
	MinWeeks      int64   `json:"min_weeks"`      // fewer weeks than this give no baseline
	PostWeeks     int64   `json:"post_weeks"`     // weeks after the end watched for a dip
	ApprovalLimit Money   `json:"approval_limit"` // above it only an administrator approves; 0 = no limit
	Tolerance     float64 `json:"tolerance"`      // percent a claim may be above the calculated amount
	TargetROI     float64 `json:"target_roi"`     // percent; a plan below it needs a reason
}

// Customer is a retailer, or a chain, that we sell to.
type Customer struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Owner  string `json:"owner"` // username of the account manager
	Active bool   `json:"active"`
}

// Label is the code and name.
func (c Customer) Label() string { return c.Code + " " + c.Name }

// Product is one consumer unit.
type Product struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Brand  string `json:"brand"`
	Price  Money  `json:"price"` // what the retailer pays us for one unit
	Cost   Money  `json:"cost"`  // variable cost of one unit
	Active bool   `json:"active"`
}

// Label is the code and name.
func (p Product) Label() string { return p.Code + " " + p.Name }

// Margin is price - cost of one unit.
func (p Product) Margin() Money { return p.Price - p.Cost }

// Fund is a promotion budget for a period, for one customer or for all.
type Fund struct {
	store.Meta
	Name       string    `json:"name"`
	CustomerID int64     `json:"customer_id"` // 0 = every customer
	From       time.Time `json:"from"`        // local dates, both included
	To         time.Time `json:"to"`
	Amount     Money     `json:"amount"`
	Closed     bool      `json:"closed"`
}

// Promotion is one activity at one customer.
type Promotion struct {
	store.Meta
	Name        string    `json:"name"`
	CustomerID  int64     `json:"customer_id"`
	FundID      int64     `json:"fund_id"`
	Mechanic    string    `json:"mechanic"`
	Funding     string    `json:"funding"`
	From        time.Time `json:"from"` // local dates in the store, both included
	To          time.Time `json:"to"`
	Fixed       Money     `json:"fixed"` // agreed fee for leaflet, display or listing
	Goal        string    `json:"goal"`
	Status      string    `json:"status"`
	Reason      string    `json:"reason"` // why it is done although the plan misses the target
	SubmittedBy string    `json:"submitted_by"`
	ApprovedBy  string    `json:"approved_by"`
	ReturnNote  string    `json:"return_note"`
	FinalCost   Money     `json:"final_cost"`
	Lesson      string    `json:"lesson"`
	ClosedAt    time.Time `json:"closed_at"`
}

// Number is the printed number.
func (p Promotion) Number() string { return fmt.Sprintf("TP-%04d", p.ID) }

// Days is the length in days.
func (p Promotion) Days() int { return int(math.Round(p.To.Sub(p.From).Hours()/24)) + 1 }

// Weeks is the length in weeks.
func (p Promotion) Weeks() float64 { return float64(p.Days()) / 7 }

// Live reports whether the promotion occupies its dates.
func (p Promotion) Live() bool {
	return p.Status == StateSubmitted || p.Status == StateApproved || p.Status == StateClosed
}

// Ended reports whether the last day is over.
func (p Promotion) Ended() bool { return p.To.Before(Today()) }

// Started reports whether the first day has come.
func (p Promotion) Started() bool { return !p.From.After(Today()) }

// StatusText is the state in words.
func (p Promotion) StatusText() string {
	switch p.Status {
	case StateDraft:
		if p.ReturnNote != "" {
			return "Sent back"
		}
		return "Draft"
	case StateSubmitted:
		return "Waiting for approval"
	case StateClosed:
		return "Closed"
	case StateCancelled:
		return "Cancelled"
	}
	switch {
	case p.Ended():
		return "To evaluate"
	case p.Started():
		return "Running"
	}
	return "Approved"
}

// StatusKind is the badge colour.
func (p Promotion) StatusKind() string {
	switch p.StatusText() {
	case "Sent back", "Waiting for approval", "To evaluate":
		return "warn"
	case "Approved":
		return "info"
	case "Running":
		return "good"
	}
	return "muted"
}

// FundingText is the way of paying in words.
func (p Promotion) FundingText() string {
	if p.Funding == OffInvoice {
		return "Off our invoice"
	}
	return "Claimed back by the retailer"
}

// Line is one product of a promotion. Price and cost are copied, so that a later
// price change does not rewrite an old plan.
type Line struct {
	store.Meta
	PromotionID int64   `json:"promotion_id"`
	ProductID   int64   `json:"product_id"`
	Baseline    float64 `json:"baseline"` // units per week without a promotion
	Typed       bool    `json:"typed"`    // the baseline was typed, not calculated
	Uplift      float64 `json:"uplift"`   // expected extra units in percent of the baseline
	Off         Money   `json:"off"`      // discount for each unit
	Price       Money   `json:"price"`
	Cost        Money   `json:"cost"`
}

// Margin is what one unit earns without the discount.
func (l Line) Margin() Money { return l.Price - l.Cost }

// OffPercent is the discount in percent of our price.
func (l Line) OffPercent() float64 { return ratio(float64(l.Off), float64(l.Price)) }

// Week is what one customer sold of one product to shoppers in one week.
type Week struct {
	store.Meta
	CustomerID int64     `json:"customer_id"`
	ProductID  int64     `json:"product_id"`
	Start      time.Time `json:"start"` // local Monday
	Units      float64   `json:"units"`
}

// Claim is a bill or deduction of a customer for a promotion.
type Claim struct {
	store.Meta
	CustomerID  int64     `json:"customer_id"`
	Ref         string    `json:"ref"` // number on the customer's document
	Date        time.Time `json:"date"`
	Amount      Money     `json:"amount"`
	Deducted    bool      `json:"deducted"`     // the customer already paid us less
	PromotionID int64     `json:"promotion_id"` // 0 = not matched yet
	Status      string    `json:"status"`
	Settled     Money     `json:"settled"`
	Note        string    `json:"note"`
	DecidedBy   string    `json:"decided_by"`
}

// Number is our own number.
func (c Claim) Number() string { return fmt.Sprintf("CL-%04d", c.ID) }

// Waiting reports whether a decision is missing.
func (c Claim) Waiting() bool { return c.Status == ClaimOpen || c.Status == ClaimDisputed }

// StatusText is the state in words.
func (c Claim) StatusText() string {
	switch c.Status {
	case ClaimOpen:
		if c.PromotionID == 0 {
			return "Not matched"
		}
		return "To check"
	case ClaimDisputed:
		return "Disputed"
	case ClaimSettled:
		return "Settled"
	}
	return "Rejected"
}

// StatusKind is the badge colour.
func (c Claim) StatusKind() string {
	switch c.StatusText() {
	case "Not matched", "Disputed":
		return "bad"
	case "To check":
		return "warn"
	case "Settled":
		return "good"
	}
	return "muted"
}

// Service holds the tables and applies the rules.
type Service struct {
	db    *store.DB
	audit *audit.Log

	settings   *store.Table[Settings, *Settings]
	customers  *store.Table[Customer, *Customer]
	products   *store.Table[Product, *Product]
	funds      *store.Table[Fund, *Fund]
	promotions *store.Table[Promotion, *Promotion]
	lines      *store.Table[Line, *Line]
	weeks      *store.Table[Week, *Week]
	claims     *store.Table[Claim, *Claim]
}

// New registers the tables. Call it before the application runs.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db:         db,
		audit:      log,
		settings:   store.NewTable[Settings](db, "settings"),
		customers:  store.NewTable[Customer](db, "customers"),
		products:   store.NewTable[Product](db, "products"),
		funds:      store.NewTable[Fund](db, "funds"),
		promotions: store.NewTable[Promotion](db, "promotions"),
		lines:      store.NewTable[Line](db, "promotion_lines"),
		weeks:      store.NewTable[Week](db, "sales_weeks"),
		claims:     store.NewTable[Claim](db, "claims"),
	}
}

// Today is local midnight at the start of the current day.
func Today() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// Monday is the first day of the week that contains t.
func Monday(t time.Time) time.Time {
	y, m, d := t.Local().Date()
	back := (int(t.Local().Weekday()) + 6) % 7
	return time.Date(y, m, d-back, 0, 0, 0, 0, time.Local)
}

func day(t time.Time) string { return t.Local().Format("2 Jan 2006") }

// has is a case-insensitive "contains" for searches.
func has(text, q string) bool {
	return q == "" || strings.Contains(strings.ToLower(text), strings.ToLower(q))
}

// code normalises customer and product codes.
func code(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

// ratio is a / b x 100, or 0 when there is nothing to divide by.
func ratio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b * 100
}

func every[T any](T) bool { return true }

func reversed[T any](in []T) []T {
	for i, j := 0, len(in)-1; i < j; i, j = i+1, j-1 {
		in[i], in[j] = in[j], in[i]
	}
	return in
}
