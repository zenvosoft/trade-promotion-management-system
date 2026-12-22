// Command trade-promotion-management-system plans discounts at retailers, pays
// for them from funds, checks the claims and measures what came back.
package main

import (
	"log"

	"zenvosoft.com/trade-promotion-management-system/internal/domain"
	"zenvosoft.com/trade-promotion-management-system/internal/handlers"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/auth"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/web"
	"zenvosoft.com/trade-promotion-management-system/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Trade Promotions",
		Tagline:   "Plan discounts, keep to the budget, check the claims and see which promotions earn their money.",
		Accent:    "#7c3aed",
		Port:      8127,
		RoleNames: map[string]string{auth.Operator: "Account manager", auth.Supervisor: "Sales director"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Calendar", Path: "/calendar", Role: auth.Viewer},
			{Label: "Promotions", Path: "/promotions", Role: auth.Viewer},
			{Label: "Claims", Path: "/claims", Role: auth.Viewer},
			{Label: "Money still to come", Path: "/liabilities", Role: auth.Viewer},
			{Label: "What worked", Path: "/results", Role: auth.Viewer},
			{Label: "Funds", Path: "/funds", Role: auth.Viewer},
			{Label: "Weekly sales", Path: "/sales", Role: auth.Viewer},
			{Label: "Customers", Path: "/customers", Role: auth.Viewer},
			{Label: "Products", Path: "/products", Role: auth.Viewer},
			{Label: "Settings", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	handlers.Register(app, domain.New(app.DB, app.Audit))
	return app.Run()
}
