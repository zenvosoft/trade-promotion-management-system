package handlers

import (
	"zenvosoft.com/trade-promotion-management-system/internal/domain"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/auth"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/web"
)

var claimStates = []web.Option{
	{Value: "waiting", Label: "Without a decision"}, {Value: domain.ClaimOpen, Label: "To check"}, {Value: domain.ClaimDisputed, Label: "Disputed"},
	{Value: domain.ClaimSettled, Label: "Settled"}, {Value: domain.ClaimRejected, Label: "Rejected"},
}

func (s *server) claimList(c *web.Ctx) error {
	rows, err := s.svc.Claims(c.Query("q"), c.Query("status"), queryID(c, "customer"))
	if err != nil {
		return err
	}
	customers, err := s.customerOptions(false)
	if err != nil {
		return err
	}
	d := listPage[domain.ClaimRow]{Export: exportLink(c, "/claims/export.csv")}
	d.Lists = map[string][]web.Option{"customers": customers, "states": claimStates}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "status": c.Query("status"), "customer": c.Query("customer")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("claims", "Claims", d)
}

func (s *server) claimExport(c *web.Ctx) error {
	rows, err := s.svc.Claims(c.Query("q"), c.Query("status"), queryID(c, "customer"))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		number, deducted := "", "no"
		if r.PromotionID != 0 {
			number = r.Promotion.Number()
		}
		if r.Deducted {
			deducted = "yes"
		}
		out = append(out, []string{r.Number(), r.Ref, web.FormatDate(r.Date), r.Customer.Code, r.Customer.Name, number, r.Amount.String(), deducted, r.Status, r.Settled.String(), r.Note})
	}
	return c.CSV("claims.csv", []string{"claim", "document", "date", "customer_code", "customer", "promotion", "amount", "deducted", "status", "settled", "note"}, out)
}

func (s *server) claimPage(f *web.Form) (formPage, error) {
	d := formPage{F: f, Title: "Register a claim", Action: "/claims/new", Back: "/claims"}
	customers, err := s.customerOptions(false)
	if err != nil {
		return d, err
	}
	rows, err := s.svc.Promotions(domain.Filter{State: domain.StateApproved})
	var promotions []web.Option
	for _, p := range rows {
		if p.Started() {
			promotions = append(promotions, web.Option{Value: web.IDString(p.ID), Label: p.Number() + " " + p.Name + ", " + p.Customer.Name})
		}
	}
	d.Lists = map[string][]web.Option{"customers": customers, "promotions": promotions}
	return d, err
}

func (s *server) claimNew(c *web.Ctx) error {
	d, err := s.claimPage(web.NewForm(map[string]string{"date": web.FormatDate(domain.Today()), "customer_id": c.Query("customer"), "promotion_id": c.Query("promotion")}))
	if err != nil {
		return err
	}
	return c.Render("claim_form", d.Title, d)
}

func (s *server) claimCreate(c *web.Ctx) error {
	f := c.Form()
	d, err := s.claimPage(f)
	if err != nil {
		return err
	}
	f.Choice("customer_id", "Customer", d.Lists["customers"], true)
	f.Choice("promotion_id", "Promotion", d.Lists["promotions"], false)
	in := domain.Claim{
		CustomerID: f.ID("customer_id", "Customer", true), Ref: f.Text("ref", "Document number", 60, true), Date: f.Date("date", "Date", true),
		Amount: domain.ToMoney(f.Float("amount", "Amount", 0.01, maxAmount, true)), PromotionID: f.ID("promotion_id", "Promotion", false),
		Deducted: f.Bool("deducted"), Note: f.Text("note", "Note", 500, false),
	}
	return finish(c, f, "claim_form", d.Title, d, func() (string, string, error) {
		id, err := s.svc.AddClaim(c.Actor(), in)
		return path("/claims/%d", id), "Claim registered.", err
	})
}

func (s *server) claimView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.ClaimByID(id)
	if err != nil {
		return err
	}
	return c.Render("claim", v.Number(), v)
}

func (s *server) claimMatch(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	promotion := f.ID("promotion_id", "Promotion", true)
	return act(c, f, path("/claims/%d", id), "Matched. Now check the amount.", func() error { return s.svc.Match(c.Actor(), id, promotion) })
}

func (s *server) claimSettle(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	amount := domain.ToMoney(f.Float("amount", "Amount", 0, maxAmount, true))
	note := f.Text("note", "Reason", 500, false)
	return act(c, f, path("/claims/%d", id), "Claim settled.", func() error {
		return s.svc.Settle(c.Actor(), c.User.Can(auth.Supervisor), id, amount, note)
	})
}

func (s *server) claimDispute(c *web.Ctx) error {
	return s.claimRefuse(c, false, "Marked as disputed. Talk to the customer.")
}

func (s *server) claimReject(c *web.Ctx) error {
	return s.claimRefuse(c, true, "Claim rejected.")
}

func (s *server) claimRefuse(c *web.Ctx, final bool, message string) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	note := f.Text("note", "Reason", 500, true)
	return act(c, f, path("/claims/%d", id), message, func() error { return s.svc.Refuse(c.Actor(), id, final, note) })
}

func (s *server) liabilities(c *web.Ctx) error {
	rows, err := s.svc.Liabilities()
	if err != nil {
		return err
	}
	d := struct {
		Rows                    []domain.Liability
		Expected, Settled, Open domain.Money
	}{Rows: rows}
	for _, r := range rows {
		d.Expected += r.Expected
		d.Settled += r.Settled
		d.Open += r.Open()
	}
	return c.Render("liabilities", "Money still to come", d)
}

func (s *server) liabilityExport(c *web.Ctx) error {
	rows, err := s.svc.Liabilities()
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{r.Number(), r.Name, r.Customer.Code, r.Customer.Name, web.FormatDate(r.From), web.FormatDate(r.To), r.Expected.String(), r.Settled.String(), r.Open().String()})
	}
	return c.CSV("open-liabilities.csv", []string{"promotion", "name", "customer_code", "customer", "from", "to", "expected", "settled", "open"}, out)
}
