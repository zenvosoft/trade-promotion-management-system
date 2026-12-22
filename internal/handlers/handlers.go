// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"zenvosoft.com/trade-promotion-management-system/internal/domain"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/auth"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/web"
)

const maxAmount = 1_000_000_000

type server struct {
	app *web.App
	svc *domain.Service
}

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	s := &server{app: app, svc: svc}

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)
	app.Page("GET /calendar", auth.Viewer, s.calendar)

	app.Page("GET /promotions", auth.Viewer, s.promotionList)
	app.Page("GET /promotions/export.csv", auth.Viewer, s.promotionExport)
	app.Page("GET /promotions/new", auth.Operator, s.promotionNew)
	app.Page("POST /promotions/new", auth.Operator, s.promotionCreate)
	app.Page("GET /promotions/{id}", auth.Viewer, s.promotionView)
	app.Page("GET /promotions/{id}/edit", auth.Operator, s.promotionEdit)
	app.Page("POST /promotions/{id}/edit", auth.Operator, s.promotionUpdate)
	app.Page("POST /promotions/{id}/lines", auth.Operator, s.lineSet)
	app.Page("POST /promotions/{id}/lines/{line}/delete", auth.Operator, s.lineRemove)
	app.Page("POST /promotions/{id}/submit", auth.Operator, s.submit)
	app.Page("POST /promotions/{id}/approve", auth.Supervisor, s.approve)
	app.Page("POST /promotions/{id}/return", auth.Supervisor, s.sendBack)
	app.Page("POST /promotions/{id}/cancel", auth.Operator, s.cancel)
	app.Page("POST /promotions/{id}/end", auth.Supervisor, s.endEarly)
	app.Page("POST /promotions/{id}/close", auth.Supervisor, s.close)
	app.Page("POST /promotions/{id}/copy", auth.Operator, s.copy)

	app.Page("GET /claims", auth.Viewer, s.claimList)
	app.Page("GET /claims/export.csv", auth.Viewer, s.claimExport)
	app.Page("GET /claims/new", auth.Operator, s.claimNew)
	app.Page("POST /claims/new", auth.Operator, s.claimCreate)
	app.Page("GET /claims/{id}", auth.Viewer, s.claimView)
	app.Page("POST /claims/{id}/match", auth.Operator, s.claimMatch)
	app.Page("POST /claims/{id}/settle", auth.Operator, s.claimSettle)
	app.Page("POST /claims/{id}/dispute", auth.Operator, s.claimDispute)
	app.Page("POST /claims/{id}/reject", auth.Supervisor, s.claimReject)
	app.Page("GET /liabilities", auth.Viewer, s.liabilities)
	app.Page("GET /liabilities/export.csv", auth.Viewer, s.liabilityExport)

	app.Page("GET /funds", auth.Viewer, s.fundList)
	app.Page("GET /funds/new", auth.Supervisor, s.fundNew)
	app.Page("POST /funds/new", auth.Supervisor, s.fundCreate)
	app.Page("GET /funds/{id}", auth.Viewer, s.fundView)
	app.Page("GET /funds/{id}/edit", auth.Supervisor, s.fundEdit)
	app.Page("POST /funds/{id}/edit", auth.Supervisor, s.fundUpdate)

	app.Page("GET /sales", auth.Viewer, s.sales)
	app.Page("POST /sales/import", auth.Operator, s.salesImport)

	app.Page("GET /customers", auth.Viewer, s.customerList)
	app.Page("GET /customers/new", auth.Supervisor, s.customerNew)
	app.Page("POST /customers/new", auth.Supervisor, s.customerCreate)
	app.Page("GET /customers/{id}/edit", auth.Supervisor, s.customerEdit)
	app.Page("POST /customers/{id}/edit", auth.Supervisor, s.customerUpdate)

	app.Page("GET /products", auth.Viewer, s.productList)
	app.Page("GET /products/new", auth.Supervisor, s.productNew)
	app.Page("POST /products/new", auth.Supervisor, s.productCreate)
	app.Page("GET /products/{id}/edit", auth.Supervisor, s.productEdit)
	app.Page("POST /products/{id}/edit", auth.Supervisor, s.productUpdate)

	app.Page("GET /results", auth.Viewer, s.results)
	app.Page("GET /results/export.csv", auth.Viewer, s.resultExport)

	app.Page("GET /settings", auth.Supervisor, s.settings)
	app.Page("POST /settings", auth.Supervisor, s.settingsSave)

	app.API("POST /api/v1/sales", auth.Operator, s.apiSales)
	app.API("POST /api/v1/claims", auth.Operator, s.apiClaim)
	app.API("GET /api/v1/promotions", auth.Viewer, s.apiPromotions)
	app.API("GET /api/v1/promotions/{id}", auth.Viewer, s.apiPromotion)
	app.API("GET /api/v1/funds", auth.Viewer, s.apiFunds)
}

func (s *server) dashboard(c *web.Ctx) error {
	d, err := s.svc.Overview()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", d)
}

type formPage struct {
	F      *web.Form
	Title  string
	Action string
	Back   string
	Lists  map[string][]web.Option
}

func (s *server) customerOptions(activeOnly bool) ([]web.Option, error) {
	list, err := s.svc.Customers("", activeOnly)
	out := make([]web.Option, 0, len(list))
	for _, x := range list {
		out = append(out, web.Option{Value: web.IDString(x.ID), Label: x.Label()})
	}
	return out, err
}

func (s *server) productOptions(activeOnly bool) ([]web.Option, error) {
	list, err := s.svc.Products("", activeOnly)
	out := make([]web.Option, 0, len(list))
	for _, x := range list {
		out = append(out, web.Option{Value: web.IDString(x.ID), Label: x.Label()})
	}
	return out, err
}

func (s *server) settings(c *web.Ctx) error {
	x, err := s.svc.Rules()
	if err != nil {
		return err
	}
	return c.Render("settings", "Settings", formPage{F: web.NewForm(map[string]string{
		"base_weeks": whole(x.BaseWeeks), "min_weeks": whole(x.MinWeeks), "post_weeks": whole(x.PostWeeks),
		"approval_limit": x.ApprovalLimit.String(), "tolerance": web.FormatFloat(x.Tolerance), "target_roi": web.FormatFloat(x.TargetROI),
	})})
}

func (s *server) settingsSave(c *web.Ctx) error {
	f := c.Form()
	x := domain.Settings{
		BaseWeeks:     f.Int("base_weeks", "Weeks for the baseline", 1, 52, true),
		MinWeeks:      f.Int("min_weeks", "Fewest usable weeks", 1, 52, true),
		PostWeeks:     f.Int("post_weeks", "Weeks watched after the end", 0, 8, false),
		ApprovalLimit: domain.ToMoney(f.Float("approval_limit", "Approval limit", 0, maxAmount, false)),
		Tolerance:     f.Float("tolerance", "Tolerance", 0, 50, false),
		TargetROI:     f.Float("target_roi", "Target return", -100, 1000, false),
	}
	return finish(c, f, "settings", "Settings", formPage{F: f}, func() (string, string, error) {
		return "/settings", "Settings saved.", s.svc.SaveRules(c.Actor(), x)
	})
}
