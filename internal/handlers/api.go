package handlers

import (
	"net/http"
	"time"

	"zenvosoft.com/certificate-of-analysis-generator/internal/domain"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/auth"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/fault"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/web"
)

func (h *handler) registerAPI(app *web.App) {
	app.API("POST /api/v1/lots", auth.Operator, h.apiLotAdd)
	app.API("GET /api/v1/products/{code}/lots/{lot}", auth.Viewer, h.apiLot)
	app.API("POST /api/v1/results", auth.Operator, h.apiResults)
	app.API("GET /api/v1/certificates", auth.Viewer, h.apiCerts)
	app.API("GET /api/v1/certificates/{number}", auth.Viewer, h.apiCert)
	app.API("GET /api/v1/certificates/{number}/pdf", auth.Viewer, h.apiCertPDF)
}

type apiLot struct {
	Product  string   `json:"product"`
	Lot      string   `json:"lot"`
	Status   string   `json:"status"`
	Made     string   `json:"made"`
	Expires  string   `json:"expires,omitempty"`
	Tests    int      `json:"tests"`
	Conform  int      `json:"conforming"`
	Failing  int      `json:"failing"`
	Missing  int      `json:"missing"`
	Fits     []string `json:"fits_customers"`
	Decision string   `json:"decision,omitempty"`
}

func (h *handler) sendLot(c *web.Ctx, status int, id int64) error {
	v, err := h.svc.LotDetail(id)
	if err != nil {
		return err
	}
	out := apiLot{Product: v.Product.Code, Lot: v.Lot.Number, Status: v.Lot.Status, Made: web.FormatDate(v.Lot.Made), Expires: web.FormatDate(v.Lot.Expires),
		Tests: v.Tally.Total(), Conform: v.Tally.OK, Failing: v.Tally.Failed, Missing: v.Tally.Missing, Fits: []string{}, Decision: v.Lot.Decision}
	for _, m := range v.Matches {
		if m.Tally.Failed+m.Tally.Missing == 0 {
			out.Fits = append(out.Fits, m.Customer.Code)
		}
	}
	return c.JSON(status, out)
}

func (h *handler) apiLot(c *web.Ctx) error {
	id, err := h.svc.LotByNumber(c.R.PathValue("code"), c.R.PathValue("lot"))
	if err != nil {
		return err
	}
	return h.sendLot(c, http.StatusOK, id)
}

func apiDate(field, v string, required bool) (time.Time, error) {
	if v == "" && !required {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		return t, fault.Invalid(field, "%s must be a date such as 2026-03-31.", field)
	}
	return t.UTC(), nil
}

func (h *handler) apiLotAdd(c *web.Ctx) error {
	var in struct {
		Product  string  `json:"product"`
		Lot      string  `json:"lot"`
		Made     string  `json:"made"`
		Expires  string  `json:"expires"`
		Quantity float64 `json:"quantity"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if in.Lot == "" || len([]rune(in.Lot)) > 40 || in.Quantity < 0 || in.Quantity > 1e9 {
		return fault.Invalid("", "lot needs 1 to 40 characters and quantity must be from 0 to 1000000000.")
	}
	made, err := apiDate("made", in.Made, true)
	if err != nil {
		return err
	}
	expires, err := apiDate("expires", in.Expires, false)
	if err != nil {
		return err
	}
	products, err := h.svc.Products("", true)
	if err != nil {
		return err
	}
	for _, p := range products {
		if p.Product.Code == in.Product {
			id, err := h.svc.SaveLot(actor(c), domain.Lot{ProductID: p.Product.ID, Number: in.Lot, Made: made, Expires: expires, Quantity: in.Quantity})
			if err != nil {
				return err
			}
			return h.sendLot(c, http.StatusCreated, id)
		}
	}
	return fault.Invalid("product", "There is no active product %q.", in.Product)
}

// apiResults records results from a laboratory system. All rows are saved, or
// none.
func (h *handler) apiResults(c *web.Ctx) error {
	var in struct {
		Results []struct {
			Product string `json:"product"`
			Lot     string `json:"lot"`
			Test    string `json:"test"`
			Result  string `json:"result"`
			Tested  string `json:"tested"`
		} `json:"results"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if len(in.Results) > 5000 {
		return fault.Invalid("results", "Send at most 5000 results at once.")
	}
	list := make([]domain.NewResult, len(in.Results))
	for i, r := range in.Results {
		list[i] = domain.NewResult{Product: r.Product, Lot: r.Lot, Test: r.Test, Raw: r.Result, Source: "API"}
		if r.Tested != "" {
			at, err := parseWhen(r.Tested)
			if err != nil {
				return fault.Invalid("results", "Row %d: tested must be a time such as 2026-03-31T14:30:00Z.", i+1)
			}
			list[i].TestedAt = at
		}
	}
	if err := h.svc.AddResults(actor(c), list); err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, map[string]int{"saved": len(list)})
}

type apiCert struct {
	Number   string           `json:"number"`
	Status   string           `json:"status"`
	Review   string           `json:"review,omitempty"`
	Product  string           `json:"product"`
	Lot      string           `json:"lot"`
	Customer string           `json:"customer"`
	Order    string           `json:"order"`
	Delivery string           `json:"delivery"`
	IssuedAt time.Time        `json:"issued_at"`
	Code     string           `json:"verification_code"`
	Document *domain.Document `json:"document,omitempty"`
}

func apiCertOf(r domain.CertRow) apiCert {
	x := r.Cert
	return apiCert{Number: x.Number(), Status: x.Status, Review: x.Review, Product: r.Product.Code, Lot: r.Lot.Number, Customer: r.Customer.Code,
		Order: x.OrderNo, Delivery: x.DeliveryNo, IssuedAt: x.IssuedAt, Code: x.Code}
}

// apiCerts lists issued certificates. The filters order, delivery, lot and
// customer must match exactly.
func (h *handler) apiCerts(c *web.Ctx) error {
	list, err := h.svc.Certs("", "")
	if err != nil {
		return err
	}
	out := []apiCert{}
	for _, r := range list {
		a := apiCertOf(r)
		ok := r.Cert.Status != domain.CertDraft
		for name, have := range map[string]string{"order": a.Order, "delivery": a.Delivery, "lot": a.Lot, "customer": a.Customer, "status": a.Status} {
			if want := c.Query(name); want != "" && want != have {
				ok = false
			}
		}
		if ok && len(out) < 500 {
			out = append(out, a)
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"certificates": out})
}

func (h *handler) apiCert(c *web.Ctx) error {
	id, err := h.svc.CertByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	v, err := h.svc.CertDetail(actor(c), id)
	if err != nil {
		return err
	}
	out := apiCertOf(v.CertRow)
	out.Document = &v.Doc
	return c.JSON(http.StatusOK, out)
}

func (h *handler) apiCertPDF(c *web.Ctx) error {
	id, err := h.svc.CertByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	return h.sendPDF(c, id)
}
