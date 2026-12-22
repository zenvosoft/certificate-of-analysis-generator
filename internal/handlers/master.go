package handlers

import (
	"fmt"
	"strconv"

	"zenvosoft.com/certificate-of-analysis-generator/internal/domain"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/web"
)

// save finishes an add or edit form: it stores valid input, or shows the form
// again with the messages.
func save(c *web.Ctx, f *web.Form, page, title string, data any, store func() (path string, err error)) error {
	if f.OK() {
		path, err := store()
		if err == nil {
			return c.Redirect(path, "ok", "Saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid(page, title, data)
}

// optionalID reads the record in the path; add pages have none.
func optionalID(c *web.Ctx) (int64, error) {
	if c.R.PathValue("id") == "" {
		return 0, nil
	}
	return c.PathID()
}

type simpleForm struct {
	F       *web.Form
	ID      int64
	Options []web.Option
}

// Products

var lifeOptions = []web.Option{{Value: "expiry", Label: "Expiry date"}, {Value: "retest", Label: "Retest date"}}

func (h *handler) productList(c *web.Ctx) error {
	q := c.Query("q")
	rows, err := h.svc.Products(q, false)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, rows, 25)
	return c.Render("products", "Products", struct {
		Q     string
		Rows  []domain.ProductRow
		Pager web.Pager
	}{q, items, pager})
}

func (h *handler) productNew(c *web.Ctx) error {
	return c.Render("product_form", "Add a product", simpleForm{web.NewForm(map[string]string{"life_word": "expiry", "unit": "kg"}), 0, lifeOptions})
}

func (h *handler) product(c *web.Ctx) (domain.ProductView, error) {
	id, err := c.PathID()
	if err != nil {
		return domain.ProductView{}, err
	}
	return h.svc.ProductDetail(id)
}

func (h *handler) productEdit(c *web.Ctx) error {
	v, err := h.product(c)
	if err != nil {
		return err
	}
	p := v.Product
	f := web.NewForm(map[string]string{"code": p.Code, "name": p.Name, "identity": p.Identity, "storage": p.Storage, "unit": p.Unit,
		"life_months": strconv.FormatInt(p.LifeMonths, 10), "life_word": p.LifeWord, "active": web.Checked(p.Active)})
	return c.Render("product_form", "Edit "+p.Code, simpleForm{f, p.ID, lifeOptions})
}

func (h *handler) productSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	p := domain.Product{
		Code: f.Text("code", "Code", 40, true), Name: f.Text("name", "Name", 100, true), Identity: f.Text("identity", "Identity", 100, false),
		Storage: f.Text("storage", "Storage", 150, false), Unit: f.Text("unit", "Unit", 15, true),
		LifeMonths: f.Int("life_months", "Shelf life", 0, 240, false), LifeWord: f.Choice("life_word", "Wording", lifeOptions, true), Active: f.Bool("active"),
	}
	p.ID = id
	return save(c, f, "product_form", "Product", simpleForm{f, id, lifeOptions}, func() (string, error) {
		id, err := h.svc.SaveProduct(actor(c), p)
		return fmt.Sprintf("/products/%d", id), err
	})
}

func (h *handler) productShow(c *web.Ctx) error {
	v, err := h.product(c)
	if err != nil {
		return err
	}
	return c.Render("product", v.Product.Label(), v)
}

// Specifications

type specForm struct {
	F         *web.Form
	Product   domain.Product
	Customers []web.Option
	Copies    []web.Option
}

func (h *handler) specForm(c *web.Ctx, f *web.Form) (specForm, error) {
	v, err := h.product(c)
	d := specForm{F: f, Product: v.Product}
	if err != nil {
		return d, err
	}
	for _, r := range v.Specs {
		d.Copies = append(d.Copies, web.Option{Value: web.IDString(r.Spec.ID), Label: fmt.Sprintf("%s, %s (%s)", r.For(), r.Spec.Title(), r.Spec.Status)})
	}
	d.Customers, err = h.customerOptions()
	return d, err
}

func (h *handler) specNew(c *web.Ctx) error {
	d, err := h.specForm(c, web.NewForm(map[string]string{"customer": c.Query("customer"), "copy_from": c.Query("from")}))
	if err != nil {
		return err
	}
	return c.Render("spec_form", "Add a specification version", d)
}

func (h *handler) specAdd(c *web.Ctx) error {
	d, err := h.specForm(c, c.Form())
	if err != nil {
		return err
	}
	f := d.F
	v := domain.Spec{ProductID: d.Product.ID, CustomerID: f.ID("customer", "Customer", false),
		Reference: f.Text("reference", "Reference", 60, false), CustomerItem: f.Text("customer_item", "Customer item", 60, false)}
	from := f.ID("copy_from", "Copy", false)
	return save(c, f, "spec_form", "Add a specification version", d, func() (string, error) {
		id, err := h.svc.AddSpec(actor(c), v, from)
		return specPath(id), err
	})
}

func specPath(id int64) string { return fmt.Sprintf("/specs/%d", id) }

func (h *handler) specShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.SpecDetail(id)
	if err != nil {
		return err
	}
	return c.Render("spec", v.Product.Code+" "+v.Spec.Title(), v)
}

func (h *handler) specRelease(c *web.Ctx) error {
	return act(c, "/specs/%d", "Released. New certificates use these limits.", func(id int64, _ *web.Form) error {
		return h.svc.ReleaseSpec(actor(c), id)
	})
}

func (h *handler) specEnd(c *web.Ctx) error {
	return act(c, "/specs/%d", "Ended. The standard specification applies to this customer.", func(id int64, _ *web.Form) error {
		return h.svc.EndSpec(actor(c), id)
	})
}

func (h *handler) specDelete(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	product, err := h.svc.DeleteSpec(actor(c), id)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/products/%d", product), "ok", "Draft deleted.")
}

type lineForm struct {
	F     *web.Form
	Spec  domain.SpecView
	ID    int64
	Tests []web.Option
}

func (h *handler) lineForm(f *web.Form, specID, id int64) (lineForm, error) {
	d := lineForm{F: f, ID: id}
	var err error
	if d.Spec, err = h.svc.SpecDetail(specID); err != nil {
		return d, err
	}
	tests, err := h.svc.Tests(true)
	for _, t := range tests {
		label := t.Label()
		if t.Kind == domain.KindCheck {
			label += " (pass or fail)"
		} else if t.Unit != "" {
			label += " (" + t.Unit + ")"
		}
		d.Tests = append(d.Tests, web.Option{Value: web.IDString(t.ID), Label: label})
	}
	return d, err
}

func (h *handler) lineNew(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"decimals": "1", "printed": "on"})
	d, err := h.lineForm(f, id, 0)
	if err != nil {
		return err
	}
	f.Values.Set("position", strconv.Itoa(10*(len(d.Spec.Rows)+1)))
	return c.Render("line_form", "Add a test", d)
}

func (h *handler) lineEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	l, err := h.svc.Line(id)
	if err != nil {
		return err
	}
	d, err := h.lineForm(web.NewForm(map[string]string{"test": web.IDString(l.TestID), "position": strconv.FormatInt(l.Position, 10), "min": l.Min, "max": l.Max,
		"decimals": strconv.Itoa(l.Decimals), "requirement": l.Requirement, "printed": web.Checked(l.Printed), "periodic_days": strconv.FormatInt(l.PeriodicDays, 10)}), l.SpecID, id)
	if err != nil {
		return err
	}
	return c.Render("line_form", "Edit a limit", d)
}

func (h *handler) lineSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	l := domain.Line{
		TestID: f.ID("test", "Test", true), Position: f.Int("position", "Position", 0, 9999, false), Min: f.Text("min", "Minimum", 22, false), Max: f.Text("max", "Maximum", 22, false),
		Decimals: int(f.Int("decimals", "Decimals", 0, 6, false)), Requirement: f.Text("requirement", "Requirement", 150, false),
		Printed: f.Bool("printed"), PeriodicDays: f.Int("periodic_days", "Valid days", 0, 1100, false),
	}
	specID, lineID := id, int64(0)
	if c.R.URL.Path == fmt.Sprintf("/lines/%d/edit", id) {
		old, err := h.svc.Line(id)
		if err != nil {
			return err
		}
		l.ID, lineID, specID = id, id, old.SpecID
	}
	l.SpecID = specID
	d, err := h.lineForm(f, specID, lineID)
	if err != nil {
		return err
	}
	return save(c, f, "line_form", "Limit", d, func() (string, error) { return specPath(specID), h.svc.SaveLine(actor(c), l) })
}

func (h *handler) lineDelete(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	spec, err := h.svc.DeleteLine(actor(c), id)
	if err != nil {
		return err
	}
	return c.Redirect(specPath(spec), "ok", "Test removed.")
}

// Tests

var kindOptions = []web.Option{{Value: domain.KindNumber, Label: "Number"}, {Value: domain.KindCheck, Label: "Pass or fail"}}

func (h *handler) testList(c *web.Ctx) error {
	tests, err := h.svc.Tests(false)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, tests, 50)
	return c.Render("tests", "Tests and methods", struct {
		Rows  []domain.Test
		Pager web.Pager
	}{items, pager})
}

func (h *handler) testNew(c *web.Ctx) error {
	return c.Render("test_form", "Add a test", simpleForm{web.NewForm(map[string]string{"kind": domain.KindNumber}), 0, kindOptions})
}

func (h *handler) testEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	t, err := h.svc.Test(id)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"code": t.Code, "name": t.Name, "method": t.Method, "unit": t.Unit, "kind": t.Kind, "active": web.Checked(t.Active)})
	return c.Render("test_form", "Edit "+t.Code, simpleForm{f, id, kindOptions})
}

func (h *handler) testSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	t := domain.Test{Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 100, true), Method: f.Text("method", "Method", 80, false),
		Unit: f.Text("unit", "Unit", 20, false), Kind: f.Choice("kind", "Kind", kindOptions, true), Active: f.Bool("active")}
	t.ID = id
	return save(c, f, "test_form", "Test", simpleForm{f, id, kindOptions}, func() (string, error) { return "/tests", h.svc.SaveTest(actor(c), t) })
}

// Customers

func (h *handler) customerList(c *web.Ctx) error {
	q := c.Query("q")
	rows, err := h.svc.Customers(q, false)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, rows, 25)
	return c.Render("customers", "Customers", struct {
		Q     string
		Rows  []domain.Customer
		Pager web.Pager
	}{q, items, pager})
}

func (h *handler) customerNew(c *web.Ctx) error {
	return c.Render("customer_form", "Add a customer", simpleForm{F: web.NewForm(nil)})
}

func (h *handler) customer(c *web.Ctx) (domain.CustomerView, error) {
	id, err := c.PathID()
	if err != nil {
		return domain.CustomerView{}, err
	}
	return h.svc.CustomerDetail(id)
}

func (h *handler) customerShow(c *web.Ctx) error {
	v, err := h.customer(c)
	if err != nil {
		return err
	}
	return c.Render("customer", v.Customer.Label(), v)
}

func (h *handler) customerEdit(c *web.Ctx) error {
	v, err := h.customer(c)
	if err != nil {
		return err
	}
	x := v.Customer
	f := web.NewForm(map[string]string{"code": x.Code, "name": x.Name, "address": x.Address, "min_life": strconv.FormatInt(x.MinLife, 10), "notes": x.Notes, "active": web.Checked(x.Active)})
	return c.Render("customer_form", "Edit "+x.Code, simpleForm{F: f, ID: x.ID})
}

func (h *handler) customerSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	x := domain.Customer{Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 100, true), Address: f.Text("address", "Address", 300, false),
		MinLife: f.Int("min_life", "Days of life left", 0, 3650, false), Notes: f.Text("notes", "Notes", 500, false), Active: f.Bool("active")}
	x.ID = id
	return save(c, f, "customer_form", "Customer", simpleForm{F: f, ID: id}, func() (string, error) {
		id, err := h.svc.SaveCustomer(actor(c), x)
		return fmt.Sprintf("/customers/%d", id), err
	})
}
