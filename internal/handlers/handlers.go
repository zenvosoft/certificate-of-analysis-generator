// Package handlers connects HTTP routes to the certificate service.
package handlers

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/certificate-of-analysis-generator/internal/domain"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/auth"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/fault"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/web"
)

type handler struct{ svc *domain.Service }

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	h := &handler{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, h.board)
	app.Public("GET /verify", h.verify)

	app.Page("GET /certificates", auth.Viewer, h.certList)
	app.Page("GET /certificates.csv", auth.Viewer, h.certCSV)
	app.Page("GET /certificates/new", auth.Operator, h.certNew)
	app.Page("POST /certificates/new", auth.Operator, h.certSave)
	app.Page("GET /certificates/{id}", auth.Viewer, h.certShow)
	app.Page("GET /certificates/{id}/pdf", auth.Viewer, h.certPDF)
	app.Page("GET /certificates/{id}/edit", auth.Operator, h.certEdit)
	app.Page("POST /certificates/{id}/edit", auth.Operator, h.certSave)
	app.Page("POST /certificates/{id}/deviation", auth.Supervisor, h.certDeviation)
	app.Page("POST /certificates/{id}/issue", auth.Supervisor, h.certIssue)
	app.Page("POST /certificates/{id}/delete", auth.Operator, h.certDelete)
	app.Page("POST /certificates/{id}/revise", auth.Operator, h.certRevise)
	app.Page("POST /certificates/{id}/withdraw", auth.Supervisor, h.certWithdraw)
	app.Page("POST /certificates/{id}/confirm", auth.Supervisor, h.certConfirm)
	app.Page("GET /find", auth.Viewer, h.find)

	app.Page("GET /lots", auth.Viewer, h.lotList)
	app.Page("GET /lots/new", auth.Operator, h.lotNew)
	app.Page("POST /lots/new", auth.Operator, h.lotSave)
	app.Page("GET /lots/{id}", auth.Viewer, h.lotShow)
	app.Page("GET /lots/{id}/edit", auth.Operator, h.lotEdit)
	app.Page("POST /lots/{id}/edit", auth.Operator, h.lotSave)
	app.Page("GET /lots/{id}/results", auth.Operator, h.resultForm)
	app.Page("POST /lots/{id}/results", auth.Operator, h.resultSave)
	app.Page("POST /results/{id}/correct", auth.Operator, h.resultCorrect)
	app.Page("POST /lots/{id}/release", auth.Supervisor, h.lotRelease)
	app.Page("POST /lots/{id}/reject", auth.Supervisor, h.lotReject)
	app.Page("POST /lots/{id}/reopen", auth.Supervisor, h.lotReopen)
	app.Page("GET /import", auth.Operator, h.importForm)
	app.Page("POST /import", auth.Operator, h.importSave)

	app.Page("GET /products", auth.Viewer, h.productList)
	app.Page("GET /products/new", auth.Supervisor, h.productNew)
	app.Page("POST /products/new", auth.Supervisor, h.productSave)
	app.Page("GET /products/{id}", auth.Viewer, h.productShow)
	app.Page("GET /products/{id}/edit", auth.Supervisor, h.productEdit)
	app.Page("POST /products/{id}/edit", auth.Supervisor, h.productSave)
	app.Page("GET /products/{id}/spec", auth.Supervisor, h.specNew)
	app.Page("POST /products/{id}/spec", auth.Supervisor, h.specAdd)
	app.Page("GET /specs/{id}", auth.Viewer, h.specShow)
	app.Page("POST /specs/{id}/release", auth.Supervisor, h.specRelease)
	app.Page("POST /specs/{id}/end", auth.Supervisor, h.specEnd)
	app.Page("POST /specs/{id}/delete", auth.Supervisor, h.specDelete)
	app.Page("GET /specs/{id}/line", auth.Supervisor, h.lineNew)
	app.Page("POST /specs/{id}/line", auth.Supervisor, h.lineSave)
	app.Page("GET /lines/{id}/edit", auth.Supervisor, h.lineEdit)
	app.Page("POST /lines/{id}/edit", auth.Supervisor, h.lineSave)
	app.Page("POST /lines/{id}/delete", auth.Supervisor, h.lineDelete)

	app.Page("GET /tests", auth.Viewer, h.testList)
	app.Page("GET /tests/new", auth.Supervisor, h.testNew)
	app.Page("POST /tests/new", auth.Supervisor, h.testSave)
	app.Page("GET /tests/{id}/edit", auth.Supervisor, h.testEdit)
	app.Page("POST /tests/{id}/edit", auth.Supervisor, h.testSave)

	app.Page("GET /customers", auth.Viewer, h.customerList)
	app.Page("GET /customers/new", auth.Supervisor, h.customerNew)
	app.Page("POST /customers/new", auth.Supervisor, h.customerSave)
	app.Page("GET /customers/{id}", auth.Viewer, h.customerShow)
	app.Page("GET /customers/{id}/edit", auth.Supervisor, h.customerEdit)
	app.Page("POST /customers/{id}/edit", auth.Supervisor, h.customerSave)

	app.Page("GET /reports", auth.Viewer, h.reports)
	app.Page("GET /settings", auth.Supervisor, h.settingsForm)
	app.Page("POST /settings", auth.Supervisor, h.settingsSave)

	h.registerAPI(app)
}

func actor(c *web.Ctx) domain.Actor {
	full := c.User.Name
	if full == "" {
		full = c.Actor()
	}
	return domain.Actor{Name: c.Actor(), FullName: full, Approver: c.User.Can(auth.Supervisor)}
}

// formFault turns the errors of a small form into one message.
func formFault(f *web.Form) error {
	msgs := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	return fault.Invalid("", "%s", strings.Join(msgs, " "))
}

// act runs a button or small form that acts on the record in the path.
func act(c *web.Ctx, back, message string, do func(id int64, f *web.Form) error) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := do(id, c.Form()); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf(back, id), "ok", message)
}

// withReason is act for a form with a required reason.
func withReason(c *web.Ctx, back, message string, do func(id int64, reason string) error) error {
	return act(c, back, message, func(id int64, f *web.Form) error {
		reason := f.Text("reason", "Reason", 500, true)
		if !f.OK() {
			return formFault(f)
		}
		return do(id, reason)
	})
}

func (h *handler) board(c *web.Ctx) error {
	b, err := h.svc.Board()
	if err != nil {
		return err
	}
	return c.Render("board", "Dashboard", b)
}

func (h *handler) verify(c *web.Ctx) error {
	code := c.Query("code")
	v, err := h.svc.Verify(code)
	if err != nil {
		return err
	}
	return c.Render("verify", "Check a certificate", struct {
		Code string
		V    domain.Verification
	}{code, v})
}

type reportData struct {
	F                *web.Form
	R                domain.Report
	Customers, Tests []web.Point
}

func points(counts []domain.Count) (out []web.Point) {
	for _, c := range counts {
		out = append(out, web.Point{Label: c.Label, Value: float64(c.N)})
	}
	return out
}

// reports covers the last 90 days unless dates are given. The end date is
// included.
func (h *handler) reports(c *web.Ctx) error {
	now := time.Now()
	f := web.NewForm(map[string]string{"from": c.Query("from"), "to": c.Query("to")})
	if f.Get("from") == "" {
		f.Values.Set("from", web.FormatDate(now.AddDate(0, 0, -89)))
	}
	if f.Get("to") == "" {
		f.Values.Set("to", web.FormatDate(now))
	}
	from, to := f.Date("from", "From", true), f.Date("to", "To", true)
	if f.OK() && to.Before(from) {
		f.Fail("to", "The end date is before the start date.")
	}
	d := reportData{F: f}
	if !f.OK() {
		return c.RenderInvalid("reports", "Reports", d)
	}
	r, err := h.svc.Report(from, to.AddDate(0, 0, 1))
	if err != nil {
		return err
	}
	d.R, d.Customers, d.Tests = r, points(r.Customers), points(r.FailingTests)
	return c.Render("reports", "Reports", d)
}

var (
	paperOptions = []web.Option{{Value: "a4", Label: "A4"}, {Value: "letter", Label: "Letter"}}
	roundOptions = []web.Option{
		{Value: domain.RoundHalfUp, Label: "Half away from zero: 0.25 becomes 0.3"},
		{Value: domain.RoundHalfEven, Label: "Half to even: 0.25 becomes 0.2"},
	}
)

type settingsData struct {
	F             *web.Form
	Papers, Rules []web.Option
}

func (h *handler) settingsForm(c *web.Ctx) error {
	v, err := h.svc.Settings()
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{
		"organisation": v.Organisation, "address": v.Address, "laboratory": v.Laboratory, "prefix": v.Prefix, "statement": v.Statement,
		"footer": v.Footer, "verify_url": v.VerifyURL, "paper": v.Paper, "rounding": v.Rounding, "second_person": web.Checked(v.SecondPerson),
	})
	return c.Render("settings", "Settings", settingsData{f, paperOptions, roundOptions})
}

func (h *handler) settingsSave(c *web.Ctx) error {
	f := c.Form()
	v := domain.Settings{
		Organisation: f.Text("organisation", "Organisation", 100, true),
		Address:      f.Text("address", "Address", 300, false),
		Laboratory:   f.Text("laboratory", "Laboratory", 100, false),
		Prefix:       f.Text("prefix", "Number prefix", 10, true),
		Statement:    f.Text("statement", "Statement", 1000, false),
		Footer:       f.Text("footer", "Footer", 300, false),
		VerifyURL:    f.Text("verify_url", "Verification address", 100, false),
		Paper:        f.Choice("paper", "Paper", paperOptions, true),
		Rounding:     f.Choice("rounding", "Rounding", roundOptions, true),
		SecondPerson: f.Bool("second_person"),
	}
	if f.OK() {
		err := h.svc.SaveSettings(actor(c), v)
		if err == nil {
			return c.Redirect("/settings", "ok", "Settings saved. Certificates already issued do not change.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("settings", "Settings", settingsData{f, paperOptions, roundOptions})
}
