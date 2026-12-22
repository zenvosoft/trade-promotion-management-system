package handlers

import (
	"errors"

	"zenvosoft.com/trade-promotion-management-system/internal/domain"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/auth"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/fault"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/web"
)

type listPage[T any] struct {
	F      *web.Form
	Rows   []T
	Pager  web.Pager
	Export string
	Lists  map[string][]web.Option
}

func (s *server) customerList(c *web.Ctx) error {
	rows, err := s.svc.Customers(c.Query("q"), false)
	if err != nil {
		return err
	}
	d := listPage[domain.Customer]{F: web.NewForm(map[string]string{"q": c.Query("q")})}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("customers", "Customers", d)
}

// ownerOptions lists the users who can look after a customer, plus keep, the
// name that is stored now.
func (s *server) ownerOptions(keep string) ([]web.Option, error) {
	users, err := s.app.Auth.Users()
	if err != nil {
		return nil, err
	}
	var out []web.Option
	found := keep == ""
	for _, u := range users {
		if u.Active && u.Can(auth.Operator) {
			out = append(out, web.Option{Value: u.Username, Label: u.Name + " (" + u.Username + ")"})
			found = found || u.Username == keep
		}
	}
	if !found {
		out = append(out, web.Option{Value: keep, Label: keep + " (no longer active)"})
	}
	return out, nil
}

func (s *server) customerPage(f *web.Form, id int64, owner string) (formPage, error) {
	d := formPage{F: f, Title: "Add customer", Action: "/customers/new", Back: "/customers"}
	if id != 0 {
		d.Title, d.Action = "Edit customer", path("/customers/%d/edit", id)
	}
	owners, err := s.ownerOptions(owner)
	d.Lists = map[string][]web.Option{"owners": owners}
	return d, err
}

func (s *server) customerNew(c *web.Ctx) error {
	d, err := s.customerPage(web.NewForm(map[string]string{"active": "on"}), 0, "")
	if err != nil {
		return err
	}
	return c.Render("customer_form", d.Title, d)
}

func (s *server) customerEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := s.svc.CustomerByID(id)
	if err != nil {
		return err
	}
	d, err := s.customerPage(web.NewForm(map[string]string{"code": x.Code, "name": x.Name, "owner": x.Owner, "active": web.Checked(x.Active)}), id, x.Owner)
	if err != nil {
		return err
	}
	return c.Render("customer_form", d.Title, d)
}

func (s *server) customerCreate(c *web.Ctx) error { return s.customerSave(c, 0) }

func (s *server) customerUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.customerSave(c, id)
}

func (s *server) customerSave(c *web.Ctx, id int64) error {
	owner := ""
	if id != 0 {
		old, err := s.svc.CustomerByID(id)
		if err != nil {
			return err
		}
		owner = old.Owner
	}
	f := c.Form()
	d, err := s.customerPage(f, id, owner)
	if err != nil {
		return err
	}
	in := domain.Customer{
		Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 100, true),
		Owner: f.Choice("owner", "Account manager", d.Lists["owners"], false), Active: f.Bool("active"),
	}
	return finish(c, f, "customer_form", d.Title, d, func() (string, string, error) {
		_, err := s.svc.SaveCustomer(c.Actor(), id, in)
		return "/customers", "Customer saved.", err
	})
}

func (s *server) productList(c *web.Ctx) error {
	rows, err := s.svc.Products(c.Query("q"), false)
	if err != nil {
		return err
	}
	d := listPage[domain.Product]{F: web.NewForm(map[string]string{"q": c.Query("q")})}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("products", "Products", d)
}

func productPage(f *web.Form, id int64) formPage {
	if id == 0 {
		return formPage{F: f, Title: "Add product", Action: "/products/new", Back: "/products"}
	}
	return formPage{F: f, Title: "Edit product", Action: path("/products/%d/edit", id), Back: "/products"}
}

func (s *server) productNew(c *web.Ctx) error {
	d := productPage(web.NewForm(map[string]string{"active": "on"}), 0)
	return c.Render("product_form", d.Title, d)
}

func (s *server) productEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := s.svc.ProductByID(id)
	if err != nil {
		return err
	}
	d := productPage(web.NewForm(map[string]string{
		"code": x.Code, "name": x.Name, "brand": x.Brand, "price": x.Price.String(), "cost": x.Cost.String(), "active": web.Checked(x.Active),
	}), id)
	return c.Render("product_form", d.Title, d)
}

func (s *server) productCreate(c *web.Ctx) error { return s.productSave(c, 0) }

func (s *server) productUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.productSave(c, id)
}

func (s *server) productSave(c *web.Ctx, id int64) error {
	f := c.Form()
	in := domain.Product{
		Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 100, true), Brand: f.Text("brand", "Brand", 60, false),
		Price: domain.ToMoney(f.Float("price", "Price", 0.01, 1_000_000, true)), Cost: domain.ToMoney(f.Float("cost", "Cost", 0, 1_000_000, true)),
		Active: f.Bool("active"),
	}
	d := productPage(f, id)
	return finish(c, f, "product_form", d.Title, d, func() (string, string, error) {
		_, err := s.svc.SaveProduct(c.Actor(), id, in)
		return "/products", "Product saved.", err
	})
}

func (s *server) fundList(c *web.Ctx) error {
	rows, err := s.svc.Funds(false)
	if err != nil {
		return err
	}
	d := listPage[domain.FundRow]{}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("funds", "Funds", d)
}

func (s *server) fundView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FundByID(id)
	if err != nil {
		return err
	}
	return c.Render("fund", v.Name, v)
}

func (s *server) fundPage(f *web.Form, id int64) (formPage, error) {
	d := formPage{F: f, Title: "Add fund", Action: "/funds/new", Back: "/funds"}
	if id != 0 {
		d.Title, d.Action, d.Back = "Edit fund", path("/funds/%d/edit", id), path("/funds/%d", id)
	}
	customers, err := s.customerOptions(false)
	d.Lists = map[string][]web.Option{"customers": customers}
	return d, err
}

func (s *server) fundNew(c *web.Ctx) error {
	year := domain.Today().Year()
	d, err := s.fundPage(web.NewForm(map[string]string{"from": whole(int64(year)) + "-01-01", "to": whole(int64(year)) + "-12-31"}), 0)
	if err != nil {
		return err
	}
	return c.Render("fund_form", d.Title, d)
}

func (s *server) fundEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := s.svc.FundByID(id)
	if err != nil {
		return err
	}
	d, err := s.fundPage(web.NewForm(map[string]string{
		"name": x.Name, "customer_id": web.IDString(x.CustomerID), "from": web.FormatDate(x.From), "to": web.FormatDate(x.To),
		"amount": x.Amount.String(), "closed": web.Checked(x.Closed),
	}), id)
	if err != nil {
		return err
	}
	return c.Render("fund_form", d.Title, d)
}

func (s *server) fundCreate(c *web.Ctx) error { return s.fundSave(c, 0) }

func (s *server) fundUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.fundSave(c, id)
}

func (s *server) fundSave(c *web.Ctx, id int64) error {
	f := c.Form()
	d, err := s.fundPage(f, id)
	if err != nil {
		return err
	}
	f.Choice("customer_id", "Customer", d.Lists["customers"], false)
	in := domain.Fund{
		Name: f.Text("name", "Name", 100, true), CustomerID: f.ID("customer_id", "Customer", false),
		From: f.Date("from", "First day", true), To: f.Date("to", "Last day", true),
		Amount: domain.ToMoney(f.Float("amount", "Amount", 0.01, maxAmount, true)), Closed: f.Bool("closed"),
	}
	return finish(c, f, "fund_form", d.Title, d, func() (string, string, error) {
		id, err := s.svc.SaveFund(c.Actor(), id, in)
		return path("/funds/%d", id), "Fund saved.", err
	})
}

type salesPage struct {
	F        *web.Form // choice of customer and product
	Import   *web.Form
	Lists    map[string][]web.Option
	Coverage []domain.Coverage
	Shown    bool
	Points   []domain.SeriesPoint
	Base     domain.Baseline
	Rules    domain.Settings
	Top      float64
}

// Height is the bar of a week in percent of the best week.
func (d salesPage) Height(p domain.SeriesPoint) float64 {
	if d.Top == 0 {
		return 0
	}
	return p.Units / d.Top * 100
}

// BaseHeight is the baseline in percent of the best week.
func (d salesPage) BaseHeight() float64 {
	if d.Top == 0 {
		return 0
	}
	return d.Base.Units / d.Top * 100
}

func (s *server) salesData(c *web.Ctx, imported *web.Form) (salesPage, error) {
	d := salesPage{Import: imported, F: web.NewForm(map[string]string{"customer": c.Query("customer"), "product": c.Query("product")})}
	customers, err := s.customerOptions(false)
	if err != nil {
		return d, err
	}
	products, err := s.productOptions(false)
	if err != nil {
		return d, err
	}
	d.Lists = map[string][]web.Option{"customers": customers, "products": products}
	if d.Coverage, err = s.svc.SalesCoverage(); err != nil {
		return d, err
	}
	if d.Rules, err = s.svc.Rules(); err != nil {
		return d, err
	}
	customer, product := queryID(c, "customer"), queryID(c, "product")
	if customer == 0 || product == 0 {
		return d, nil
	}
	d.Shown = true
	d.Points, d.Base, err = s.svc.SalesSeries(customer, product, 26)
	for _, p := range d.Points {
		d.Top = max(d.Top, p.Units)
	}
	return d, err
}

func (s *server) sales(c *web.Ctx) error {
	d, err := s.salesData(c, web.NewForm(nil))
	if err != nil {
		return err
	}
	return c.Render("sales", "Weekly sales", d)
}

func (s *server) salesImport(c *web.Ctx) error {
	f := c.Form()
	raw, source := []byte(f.Get("text")), "pasted text"
	if len(raw) == 0 {
		var err error
		if raw, err = c.Upload("file"); err != nil {
			var bad *fault.Error
			if !errors.As(err, &bad) {
				return err
			}
			f.Fail("file", "Choose a file or paste the lines.")
		}
		source = "file"
	}
	d, err := s.salesData(c, f)
	if err != nil {
		return err
	}
	return finish(c, f, "sales", "Weekly sales", d, func() (string, string, error) {
		rows, err := domain.ParseSales(raw)
		if err != nil {
			return "", "", err
		}
		r, err := s.svc.ImportSales(c.Actor(), source, rows)
		return "/sales", whole(int64(r.Added)) + " weeks added, " + whole(int64(r.Changed)) + " changed, " + whole(int64(r.Same)) + " were already known.", err
	})
}
