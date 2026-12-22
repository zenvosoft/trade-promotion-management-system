package handlers

import (
	"strconv"
	"time"

	"zenvosoft.com/trade-promotion-management-system/internal/domain"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/auth"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/store"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/web"
)

var promotionStates = []web.Option{
	{Value: domain.StateDraft, Label: "Draft"}, {Value: domain.StateSubmitted, Label: "Waiting for approval"},
	{Value: domain.StateApproved, Label: "Approved, not closed"}, {Value: "running", Label: "Running"},
	{Value: "evaluate", Label: "To evaluate"}, {Value: domain.StateClosed, Label: "Closed"}, {Value: domain.StateCancelled, Label: "Cancelled"},
}

func filter(c *web.Ctx) domain.Filter {
	return domain.Filter{Q: c.Query("q"), State: c.Query("state"), Customer: queryID(c, "customer")}
}

func (s *server) promotionList(c *web.Ctx) error {
	rows, err := s.svc.Promotions(filter(c))
	if err != nil {
		return err
	}
	customers, err := s.customerOptions(false)
	if err != nil {
		return err
	}
	d := listPage[domain.PromotionRow]{Export: exportLink(c, "/promotions/export.csv")}
	d.Lists = map[string][]web.Option{"customers": customers, "states": promotionStates}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "state": c.Query("state"), "customer": c.Query("customer")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("promotions", "Promotions", d)
}

func (s *server) promotionExport(c *web.Ctx) error {
	rows, err := s.svc.Promotions(filter(c))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, p := range rows {
		line := []string{
			p.Number(), p.Name, p.Customer.Code, p.Customer.Name, p.Fund.Name, p.Mechanic, p.Funding, web.FormatDate(p.From), web.FormatDate(p.To),
			p.StatusText(), p.Plan.Cost.String(), decimal(p.Plan.ROI()), "", "", "",
		}
		if o := p.Outcome; o.HasData() {
			line[12], line[13], line[14] = o.Cost.String(), decimal(o.Lift()), decimal(o.ROI())
		}
		out = append(out, line)
	}
	return c.CSV("promotions.csv", []string{"number", "name", "customer_code", "customer", "fund", "mechanic", "funding", "from", "to", "state", "planned_cost", "planned_return_pct", "measured_cost", "uplift_pct", "measured_return_pct"}, out)
}

func (s *server) promotionPage(f *web.Form, id int64) (formPage, error) {
	d := formPage{F: f, Title: "Plan a promotion", Action: "/promotions/new", Back: "/promotions"}
	if id != 0 {
		d.Title, d.Action, d.Back = "Edit promotion", path("/promotions/%d/edit", id), path("/promotions/%d", id)
	}
	customers, err := s.customerOptions(true)
	if err != nil {
		return d, err
	}
	funds, err := s.svc.Funds(true)
	if err != nil {
		return d, err
	}
	var list []web.Option
	for _, x := range funds {
		list = append(list, web.Option{Value: web.IDString(x.ID), Label: x.Name + ", " + x.ForText() + ", " + x.Left().String() + " left"})
	}
	d.Lists = map[string][]web.Option{
		"customers": customers, "funds": list, "mechanics": options(domain.Mechanics),
		"funding": {{Value: domain.ClaimBack, Label: "Claimed back by the retailer"}, {Value: domain.OffInvoice, Label: "Off our invoice"}},
	}
	return d, nil
}

func (s *server) promotionNew(c *web.Ctx) error {
	from := domain.Monday(domain.Today()).AddDate(0, 0, 28)
	d, err := s.promotionPage(web.NewForm(map[string]string{
		"from": web.FormatDate(from), "to": web.FormatDate(from.AddDate(0, 0, 13)), "customer_id": c.Query("customer"),
	}), 0)
	if err != nil {
		return err
	}
	return c.Render("promotion_form", d.Title, d)
}

func (s *server) promotionEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, err := s.svc.PromotionByID(id)
	if err != nil {
		return err
	}
	d, err := s.promotionPage(web.NewForm(map[string]string{
		"name": p.Name, "customer_id": web.IDString(p.CustomerID), "fund_id": web.IDString(p.FundID), "mechanic": p.Mechanic, "funding": p.Funding,
		"from": web.FormatDate(p.From), "to": web.FormatDate(p.To), "fixed": p.Fixed.String(), "goal": p.Goal,
	}), id)
	if err != nil {
		return err
	}
	return c.Render("promotion_form", d.Title, d)
}

func (s *server) promotionCreate(c *web.Ctx) error { return s.promotionSave(c, 0) }

func (s *server) promotionUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.promotionSave(c, id)
}

func (s *server) promotionSave(c *web.Ctx, id int64) error {
	f := c.Form()
	d, err := s.promotionPage(f, id)
	if err != nil {
		return err
	}
	f.Choice("customer_id", "Customer", d.Lists["customers"], true)
	f.Choice("fund_id", "Fund", d.Lists["funds"], true)
	in := domain.Promotion{
		Name: f.Text("name", "Name", 100, true), CustomerID: f.ID("customer_id", "Customer", true), FundID: f.ID("fund_id", "Fund", true),
		Mechanic: f.Choice("mechanic", "Mechanic", d.Lists["mechanics"], true), Funding: f.Choice("funding", "Payment", d.Lists["funding"], true),
		From: f.Date("from", "First day", true), To: f.Date("to", "Last day", true),
		Fixed: domain.ToMoney(f.Float("fixed", "Fee", 0, maxAmount, false)), Goal: f.Text("goal", "Goal", 500, false),
	}
	return finish(c, f, "promotion_form", d.Title, d, func() (string, string, error) {
		id, err := s.svc.SavePromotion(c.Actor(), id, in)
		return path("/promotions/%d", id), "Plan saved. Check the products and the expected return.", err
	})
}

type promotionPage struct {
	domain.PromotionView
	Products []web.Option
	CopyFrom string
	Today    string
}

func (s *server) promotionView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.PromotionByID(id)
	if err != nil {
		return err
	}
	d := promotionPage{PromotionView: v, Today: web.FormatDate(domain.Today()), CopyFrom: web.FormatDate(domain.Monday(domain.Today()).AddDate(0, 0, 28))}
	if d.Products, err = s.productOptions(true); err != nil {
		return err
	}
	return c.Render("promotion", v.Number()+" "+v.Name, d)
}

func (s *server) lineSet(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	product := f.ID("product_id", "Product", true)
	baseline := f.Float("baseline", "Baseline", 0, 1e9, false)
	uplift := f.Float("uplift", "Uplift", 0, 5000, true)
	off := domain.ToMoney(f.Float("off", "Discount", 0, 1_000_000, false))
	return act(c, f, path("/promotions/%d", id), "Product saved.", func() error {
		return s.svc.SetLine(c.Actor(), id, product, baseline, uplift, off)
	})
}

func (s *server) lineRemove(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	line, err := strconv.ParseInt(c.R.PathValue("line"), 10, 64)
	if err != nil {
		return store.ErrNotFound
	}
	return act(c, c.Form(), path("/promotions/%d", id), "Product removed.", func() error { return s.svc.RemoveLine(c.Actor(), id, line) })
}

// step runs a button of the promotion page that takes one text.
func (s *server) step(c *web.Ctx, field, label string, required bool, message string, do func(id int64, text string) error) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	text := f.Text(field, label, 500, required)
	return act(c, f, path("/promotions/%d", id), message, func() error { return do(id, text) })
}

func (s *server) submit(c *web.Ctx) error {
	return s.step(c, "reason", "Reason", false, "Sent for approval.", func(id int64, text string) error { return s.svc.Submit(c.Actor(), id, text) })
}

func (s *server) approve(c *web.Ctx) error {
	return s.step(c, "note", "Note", false, "Approved. The money is reserved in the fund.", func(id int64, _ string) error {
		return s.svc.Approve(c.Actor(), c.User.Can(auth.Admin), id)
	})
}

func (s *server) sendBack(c *web.Ctx) error {
	return s.step(c, "note", "What has to change", true, "Sent back to the planner.", func(id int64, text string) error { return s.svc.SendBack(c.Actor(), id, text) })
}

func (s *server) cancel(c *web.Ctx) error {
	return s.step(c, "reason", "Reason", true, "Promotion cancelled.", func(id int64, text string) error { return s.svc.Cancel(c.Actor(), id, text) })
}

func (s *server) endEarly(c *web.Ctx) error {
	last := time.Time{}
	if t, err := time.ParseInLocation("2006-01-02", c.Form().Get("last"), time.Local); err == nil {
		last = t
	}
	return s.step(c, "reason", "Reason", true, "The last day was changed.", func(id int64, text string) error { return s.svc.EndEarly(c.Actor(), id, last, text) })
}

func (s *server) close(c *web.Ctx) error {
	return s.step(c, "lesson", "What we learned", false, "Closed. The rest of the money is back in the fund.", func(id int64, text string) error { return s.svc.Close(c.Actor(), id, text) })
}

func (s *server) copy(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	from := f.Date("from", "First day", true)
	if err := formFault(f); err != nil {
		return err
	}
	n, err := s.svc.Copy(c.Actor(), id, from)
	if err != nil {
		return err
	}
	return c.Redirect(path("/promotions/%d", n), "ok", "Copied as a new draft. Check the baselines and the uplift.")
}

const calendarWeeks = 13

func (s *server) calendar(c *web.Ctx) error {
	start := queryDate(c, "start")
	if start.IsZero() {
		start = domain.Today().AddDate(0, 0, -21)
	}
	start = domain.Monday(start)
	rows, err := s.svc.Calendar(start, calendarWeeks, queryID(c, "customer"))
	if err != nil {
		return err
	}
	customers, err := s.customerOptions(false)
	if err != nil {
		return err
	}
	d := struct {
		F              *web.Form
		Customers      []web.Option
		Weeks          []time.Time
		This           time.Time
		Rows           []domain.CalendarRow
		Before, Behind string
		Customer       string
	}{
		F: web.NewForm(map[string]string{"start": web.FormatDate(start), "customer": c.Query("customer")}), Customers: customers, Rows: rows,
		This: domain.Monday(domain.Today()), Customer: c.Query("customer"),
		Before: web.FormatDate(start.AddDate(0, 0, -7*calendarWeeks)), Behind: web.FormatDate(start.AddDate(0, 0, 7*calendarWeeks)),
	}
	for i := 0; i < calendarWeeks; i++ {
		d.Weeks = append(d.Weeks, start.AddDate(0, 0, 7*i))
	}
	return c.Render("calendar", "Calendar", d)
}

var resultGroups = []web.Option{
	{Value: domain.ByMechanic, Label: "Mechanic"}, {Value: domain.ByCustomer, Label: "Customer"},
	{Value: domain.ByBrand, Label: "Brand"}, {Value: domain.ByDepth, Label: "Size of the discount"},
}

func resultGroup(c *web.Ctx) web.Option {
	for _, g := range resultGroups {
		if g.Value == c.Query("by") {
			return g
		}
	}
	return resultGroups[0]
}

// resultPeriod defaults to the last 365 days.
func resultPeriod(c *web.Ctx) (from, to, until time.Time) {
	from, to, until = period(c)
	if queryDate(c, "from").IsZero() {
		from = to.AddDate(-1, 0, 0)
	}
	return from, to, until
}

func (s *server) results(c *web.Ctx) error {
	by := resultGroup(c)
	from, to, until := resultPeriod(c)
	groups, rows, total, err := s.svc.Results(by.Value, from, until)
	if err != nil {
		return err
	}
	d := struct {
		listPage[domain.PromotionRow]
		By     string
		Groups []domain.GroupRow
		Total  domain.GroupRow
	}{By: by.Label, Groups: groups, Total: total}
	d.Export = exportLink(c, "/results/export.csv")
	d.Lists = map[string][]web.Option{"groups": resultGroups}
	d.F = web.NewForm(map[string]string{"by": by.Value, "from": web.FormatDate(from), "to": web.FormatDate(to)})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("results", "What worked", d)
}

func (s *server) resultExport(c *web.Ctx) error {
	by := resultGroup(c)
	from, _, until := resultPeriod(c)
	groups, _, _, err := s.svc.Results(by.Value, from, until)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, []string{
			g.Name, strconv.Itoa(g.Count), strconv.Itoa(g.Paid), decimal(g.Units), decimal(g.Base), decimal(g.Lift()), decimal(g.Accuracy()),
			g.Cost.String(), g.Earned.String(), g.Profit().String(), decimal(g.ROI()),
		})
	}
	return c.CSV("promotion-results.csv", []string{by.Value, "promotions", "with_profit", "units", "base_units", "uplift_pct", "units_vs_plan_pct", "cost", "extra_margin", "profit", "return_pct"}, out)
}
