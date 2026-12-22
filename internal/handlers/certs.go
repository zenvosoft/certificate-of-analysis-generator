package handlers

import (
	"fmt"
	"net/url"
	"strconv"
	"time"

	"zenvosoft.com/certificate-of-analysis-generator/internal/domain"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/fault"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/web"
)

func certStates() []web.Option {
	out := []web.Option{{Value: "review", Label: "Valid, to review"}}
	for _, s := range domain.CertStates {
		out = append(out, web.Option{Value: s[0], Label: s[1]})
	}
	return out
}

func (h *handler) certList(c *web.Ctx) error {
	q, status := c.Query("q"), c.Query("status")
	rows, err := h.svc.Certs(q, status)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, rows, 25)
	return c.Render("certs", "Certificates", struct {
		Q, Status string
		States    []web.Option
		Rows      []domain.CertRow
		Pager     web.Pager
		Export    string
	}{q, status, certStates(), items, pager, "/certificates.csv?" + url.Values{"q": {q}, "status": {status}}.Encode()})
}

func (h *handler) certCSV(c *web.Ctx) error {
	list, err := h.svc.Certs(c.Query("q"), c.Query("status"))
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, r := range list {
		x := r.Cert
		rows = append(rows, []string{x.Number(), x.StatusText(), r.Product.Code, r.Product.Name, r.Lot.Number, r.Customer.Code, r.Customer.Name, x.OrderNo, x.DeliveryNo,
			web.FormatFloat(x.Quantity), x.IssuedBy, web.FormatDateTime(x.IssuedAt), x.DeviationRef, x.Reason, x.EndReason, x.Review})
	}
	return c.CSV("certificates.csv", []string{"Certificate", "Status", "Product", "Product name", "Lot", "Customer", "Customer name", "Order", "Delivery",
		"Quantity", "Issued by", "Issued at", "Deviation", "Reason of revision", "End reason", "To review"}, rows)
}

type certForm struct {
	F         *web.Form
	Cert      domain.Certificate
	Lots      []web.Option
	Customers []web.Option
}

func (h *handler) certForm(f *web.Form, cert domain.Certificate) (certForm, error) {
	d := certForm{F: f, Cert: cert}
	if cert.ID != 0 {
		return d, nil
	}
	lots, err := h.svc.Lots("", "")
	if err != nil {
		return d, err
	}
	for _, l := range lots {
		if l.Lot.Status == domain.LotRejected || l.Expired {
			continue
		}
		label := l.Lot.Number + ", " + l.Product.Label()
		if l.Lot.Status == domain.LotTesting {
			label += " (not released yet)"
		}
		d.Lots = append(d.Lots, web.Option{Value: web.IDString(l.Lot.ID), Label: label})
	}
	d.Customers, err = h.customerOptions()
	return d, err
}

func (h *handler) customerOptions() (out []web.Option, err error) {
	list, err := h.svc.Customers("", true)
	for _, x := range list {
		out = append(out, web.Option{Value: web.IDString(x.ID), Label: x.Label()})
	}
	return out, err
}

func (h *handler) certNew(c *web.Ctx) error {
	d, err := h.certForm(web.NewForm(map[string]string{
		"lot": c.Query("lot"), "customer": c.Query("customer"), "ship_date": web.FormatDate(time.Now()),
	}), domain.Certificate{})
	if err != nil {
		return err
	}
	return c.Render("cert_form", "Prepare a certificate", d)
}

func (h *handler) certEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.CertDetail(actor(c), id)
	if err != nil {
		return err
	}
	x := v.Cert
	if x.Status != domain.CertDraft {
		return c.Redirect(certPath(id), "error", x.Number()+" is issued and never changes. Make a revision.")
	}
	quantity := ""
	if x.Quantity > 0 {
		quantity = web.FormatFloat(x.Quantity)
	}
	d, err := h.certForm(web.NewForm(map[string]string{
		"order_no": x.OrderNo, "delivery_no": x.DeliveryNo, "customer_item": x.CustomerItem, "quantity": quantity,
		"ship_date": web.FormatDate(x.ShipDate), "note": x.Note,
	}), x)
	if err != nil {
		return err
	}
	return c.Render("cert_form", "Edit "+x.Number(), d)
}

func (h *handler) certSave(c *web.Ctx) error {
	f := c.Form()
	x := domain.Certificate{
		OrderNo:      f.Text("order_no", "Order number", 60, false),
		DeliveryNo:   f.Text("delivery_no", "Delivery number", 60, false),
		CustomerItem: f.Text("customer_item", "Customer item", 60, false),
		Quantity:     f.Float("quantity", "Quantity", 0, 1e9, false),
		ShipDate:     f.Date("ship_date", "Shipping date", true),
		Note:         f.Text("note", "Remark", 500, false),
	}
	if c.R.PathValue("id") != "" {
		id, err := c.PathID()
		if err != nil {
			return err
		}
		v, err := h.svc.CertDetail(actor(c), id)
		if err != nil {
			return err
		}
		x.ID, x.Seq, x.Prefix, x.Year, x.Revision = id, v.Cert.Seq, v.Cert.Prefix, v.Cert.Year, v.Cert.Revision
	} else {
		x.LotID, x.CustomerID = f.ID("lot", "Lot", true), f.ID("customer", "Customer", true)
	}
	if f.OK() {
		id, err := h.svc.SaveCert(actor(c), x)
		if err == nil {
			return c.Redirect(certPath(id), "ok", "Draft saved. Check it below, then an approver issues it.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := h.certForm(f, x)
	if err != nil {
		return err
	}
	return c.RenderInvalid("cert_form", "Prepare a certificate", d)
}

func certPath(id int64) string { return fmt.Sprintf("/certificates/%d", id) }

func (h *handler) certShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.CertDetail(actor(c), id)
	if err != nil {
		return err
	}
	return c.Render("cert", v.Cert.Number(), struct {
		domain.CertView
		NoPDF    string
		Standing string
	}{v, unprintable(v.Doc), standing(v.Cert)})
}

func (h *handler) certPDF(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return h.sendPDF(c, id)
}

func (h *handler) sendPDF(c *web.Ctx, id int64) error {
	v, err := h.svc.CertDetail(actor(c), id)
	if err != nil {
		return err
	}
	if bad := unprintable(v.Doc); bad != "" {
		return fault.Invalid("", "The PDF fonts do not have these characters: %s. Print the page from the browser instead.", bad)
	}
	raw := certificatePDF(v.Cert, v.Doc)
	head := c.W.Header()
	head.Set("Content-Type", "application/pdf")
	head.Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", v.Cert.Number()+".pdf"))
	head.Set("Content-Length", strconv.Itoa(len(raw)))
	head.Set("Cache-Control", "no-store")
	_, _ = c.W.Write(raw)
	return nil
}

func (h *handler) certDeviation(c *web.Ctx) error {
	return act(c, "/certificates/%d", "Deviation saved.", func(id int64, f *web.Form) error {
		ref := f.Text("reference", "Reference", 60, false)
		text := f.Text("deviation", "What the customer accepted", 300, false)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.SetDeviation(actor(c), id, ref, text)
	})
}

func (h *handler) certIssue(c *web.Ctx) error {
	return act(c, "/certificates/%d", "Issued. The content is frozen now.", func(id int64, _ *web.Form) error {
		_, err := h.svc.Issue(actor(c), id)
		return err
	})
}

func (h *handler) certDelete(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	lot, err := h.svc.DiscardCert(actor(c), id)
	if err != nil {
		return err
	}
	return c.Redirect(lotPath(lot), "ok", "Draft discarded.")
}

func (h *handler) certRevise(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	reason := f.Text("reason", "Reason", 300, true)
	if !f.OK() {
		return formFault(f)
	}
	next, err := h.svc.Revise(actor(c), id, reason)
	if err != nil {
		return err
	}
	return c.Redirect(certPath(next), "ok", "Revision opened with the present data. The old certificate stays valid until this one is issued.")
}

func (h *handler) certWithdraw(c *web.Ctx) error {
	return withReason(c, "/certificates/%d", "Withdrawn. Tell the customer: the application sends no messages.", func(id int64, reason string) error {
		return h.svc.Withdraw(actor(c), id, reason)
	})
}

func (h *handler) certConfirm(c *web.Ctx) error {
	return withReason(c, "/certificates/%d", "Confirmed. The certificate stays valid.", func(id int64, reason string) error {
		return h.svc.Confirm(actor(c), id, reason)
	})
}

type findData struct {
	F                   *web.Form
	Products, Customers []web.Option
	Asked               bool
	Spec                domain.Spec
	Fits                []domain.Fit
	Customer            string
}

// find lists the released lots that fit a customer.
func (h *handler) find(c *web.Ctx) error {
	f := web.NewForm(map[string]string{"product": c.Query("product"), "customer": c.Query("customer"), "ship": c.Query("ship")})
	if f.Get("ship") == "" {
		f.Values.Set("ship", web.FormatDate(time.Now()))
	}
	d := findData{F: f, Customer: f.Get("customer")}
	var err error
	if d.Customers, err = h.customerOptions(); err != nil {
		return err
	}
	products, err := h.svc.Products("", true)
	if err != nil {
		return err
	}
	for _, p := range products {
		if p.Standard.ID != 0 {
			d.Products = append(d.Products, web.Option{Value: web.IDString(p.Product.ID), Label: p.Product.Label()})
		}
	}
	if f.Get("product") == "" || f.Get("customer") == "" {
		return c.Render("find", "Find a lot", d)
	}
	product, customer, ship := f.ID("product", "Product", true), f.ID("customer", "Customer", true), f.Date("ship", "Shipping date", true)
	if f.OK() {
		d.Spec, d.Fits, err = h.svc.FindLots(product, customer, ship)
		if err == nil {
			d.Asked = true
			return c.Render("find", "Find a lot", d)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("find", "Find a lot", d)
}
