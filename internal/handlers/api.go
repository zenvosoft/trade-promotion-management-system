package handlers

import (
	"net/http"
	"time"

	"zenvosoft.com/trade-promotion-management-system/internal/domain"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/fault"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/web"
)

// apiSales stores weekly sales. A known week is replaced, so repeating a request
// does no harm.
func (s *server) apiSales(c *web.Ctx) error {
	var in struct {
		Rows []domain.SalesRow `json:"rows"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	r, err := s.svc.ImportSales(c.Actor(), "API", in.Rows)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, r)
}

// apiClaim registers a claim, e.g. from the receivables system.
func (s *server) apiClaim(c *web.Ctx) error {
	var in struct {
		Customer  string  `json:"customer"`
		Document  string  `json:"document"`
		Date      string  `json:"date"`
		Amount    float64 `json:"amount"`
		Promotion string  `json:"promotion"`
		Deducted  bool    `json:"deducted"`
		Note      string  `json:"note"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	date, err := time.ParseInLocation("2006-01-02", in.Date, time.Local)
	switch {
	case err != nil:
		return fault.Invalid("date", "Send date as YYYY-MM-DD.")
	case in.Document == "" || len(in.Document) > 60 || len(in.Note) > 500:
		return fault.Invalid("document", "Send a document number of at most 60 characters and a note of at most 500.")
	case in.Amount < 0.01 || in.Amount > maxAmount:
		return fault.Invalid("amount", "Send an amount above 0.")
	}
	id, err := s.svc.APIClaim(c.Actor(), in.Customer, in.Promotion, domain.Claim{
		Ref: in.Document, Date: date, Amount: domain.ToMoney(in.Amount), Deducted: in.Deducted, Note: in.Note,
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, map[string]any{"id": id})
}

type apiLine struct {
	Product  string  `json:"product"`
	Discount float64 `json:"discount_per_unit"`
	Baseline float64 `json:"baseline_per_week"`
	Uplift   float64 `json:"expected_uplift_pct"`
}

type apiPromotion struct {
	ID       int64      `json:"id"`
	Number   string     `json:"number"`
	Name     string     `json:"name"`
	Customer string     `json:"customer"`
	State    string     `json:"state"`
	Funding  string     `json:"funding"`
	From     string     `json:"from"`
	To       string     `json:"to"`
	Fee      float64    `json:"fee"`
	Cost     float64    `json:"planned_cost"`
	ROI      float64    `json:"planned_return_pct"`
	Lines    []apiLine  `json:"lines"`
	Measured bool       `json:"measured"`
	Result   *apiResult `json:"result,omitempty"`
}

type apiResult struct {
	Final  bool    `json:"final"`
	Units  float64 `json:"units"`
	Lift   float64 `json:"uplift_pct"`
	Cost   float64 `json:"cost"`
	Profit float64 `json:"profit"`
	ROI    float64 `json:"return_pct"`
}

func promotionJSON(p domain.PromotionRow) apiPromotion {
	out := apiPromotion{
		ID: p.ID, Number: p.Number(), Name: p.Name, Customer: p.Customer.Code, State: p.Status, Funding: p.Funding, From: web.FormatDate(p.From),
		To: web.FormatDate(p.To), Fee: p.Fixed.Float(), Cost: p.Plan.Cost.Float(), ROI: p.Plan.ROI(), Lines: []apiLine{},
	}
	for _, l := range p.Plan.Lines {
		out.Lines = append(out.Lines, apiLine{Product: l.Product.Code, Discount: l.Off.Float(), Baseline: l.Baseline, Uplift: l.Uplift})
	}
	if o := p.Outcome; o.HasData() {
		out.Measured = true
		out.Result = &apiResult{Final: o.Final, Units: o.Units, Lift: o.Lift(), Cost: o.Cost.Float(), Profit: o.Profit().Float(), ROI: o.ROI()}
	}
	return out
}

// apiPromotions lists promotions. Filters: state, customer (code) and on, a date
// on which an approved promotion runs. A pricing system asks with on.
func (s *server) apiPromotions(c *web.Ctx) error {
	rows, err := s.svc.Promotions(domain.Filter{Q: c.Query("q"), State: c.Query("state")})
	if err != nil {
		return err
	}
	on := queryDate(c, "on")
	if c.Query("on") != "" && on.IsZero() {
		return fault.Invalid("on", "Send on as YYYY-MM-DD.")
	}
	out := []apiPromotion{}
	for _, p := range rows {
		if x := c.Query("customer"); x != "" && x != p.Customer.Code {
			continue
		}
		if !on.IsZero() && (on.Before(p.From) || on.After(p.To) || (p.Status != domain.StateApproved && p.Status != domain.StateClosed)) {
			continue
		}
		out = append(out, promotionJSON(p))
	}
	return c.JSON(http.StatusOK, map[string]any{"promotions": out})
}

func (s *server) apiPromotion(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.PromotionByID(id)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, promotionJSON(v.PromotionRow))
}

func (s *server) apiFunds(c *web.Ctx) error {
	rows, err := s.svc.Funds(false)
	if err != nil {
		return err
	}
	type fund struct {
		Name      string  `json:"name"`
		Customer  string  `json:"customer,omitempty"`
		From      string  `json:"from"`
		To        string  `json:"to"`
		Amount    float64 `json:"amount"`
		Requested float64 `json:"requested"`
		Committed float64 `json:"committed"`
		Spent     float64 `json:"spent"`
		Left      float64 `json:"left"`
	}
	out := make([]fund, 0, len(rows))
	for _, f := range rows {
		out = append(out, fund{
			Name: f.Name, Customer: f.Customer.Code, From: web.FormatDate(f.From), To: web.FormatDate(f.To), Amount: f.Amount.Float(),
			Requested: f.Requested.Float(), Committed: f.Committed.Float(), Spent: f.Spent.Float(), Left: f.Left().Float(),
		})
	}
	return c.JSON(http.StatusOK, map[string]any{"funds": out})
}
