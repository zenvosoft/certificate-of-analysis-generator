package handlers

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"zenvosoft.com/certificate-of-analysis-generator/internal/domain"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/fault"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/web"
)

func lotPath(id int64) string { return fmt.Sprintf("/lots/%d", id) }

func (h *handler) lotList(c *web.Ctx) error {
	q, status := c.Query("q"), c.Query("status")
	rows, err := h.svc.Lots(q, status)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, rows, 25)
	return c.Render("lots", "Lots", struct {
		Q, Status string
		Rows      []domain.LotRow
		Pager     web.Pager
	}{q, status, items, pager})
}

type lotForm struct {
	F        *web.Form
	Lot      domain.Lot
	Products []web.Option
}

func (h *handler) lotForm(f *web.Form, lot domain.Lot) (lotForm, error) {
	d := lotForm{F: f, Lot: lot}
	products, err := h.svc.Products("", true)
	for _, p := range products {
		d.Products = append(d.Products, web.Option{Value: web.IDString(p.Product.ID), Label: p.Product.Label()})
	}
	return d, err
}

func (h *handler) lotNew(c *web.Ctx) error {
	d, err := h.lotForm(web.NewForm(map[string]string{"product": c.Query("product"), "made": web.FormatDate(time.Now())}), domain.Lot{})
	if err != nil {
		return err
	}
	return c.Render("lot_form", "Register a lot", d)
}

func (h *handler) lot(c *web.Ctx) (domain.LotView, error) {
	id, err := c.PathID()
	if err != nil {
		return domain.LotView{}, err
	}
	return h.svc.LotDetail(id)
}

func (h *handler) lotEdit(c *web.Ctx) error {
	v, err := h.lot(c)
	if err != nil {
		return err
	}
	quantity := ""
	if v.Lot.Quantity > 0 {
		quantity = web.FormatFloat(v.Lot.Quantity)
	}
	d, err := h.lotForm(web.NewForm(map[string]string{"number": v.Lot.Number, "made": web.FormatDate(v.Lot.Made),
		"expires": web.FormatDate(v.Lot.Expires), "quantity": quantity}), v.Lot)
	if err != nil {
		return err
	}
	return c.Render("lot_form", "Edit lot "+v.Lot.Number, d)
}

func (h *handler) lotSave(c *web.Ctx) error {
	f := c.Form()
	l := domain.Lot{
		Number:   f.Text("number", "Lot number", 40, true),
		Made:     f.Date("made", "Manufacturing date", true).UTC(),
		Expires:  f.Date("expires", "End of life", false).UTC(),
		Quantity: f.Float("quantity", "Quantity", 0, 1e9, false),
	}
	if f.Get("expires") == "" {
		l.Expires = time.Time{}
	}
	if c.R.PathValue("id") != "" {
		id, err := c.PathID()
		if err != nil {
			return err
		}
		l.ID = id
	} else {
		l.ProductID = f.ID("product", "Product", true)
	}
	if f.OK() {
		id, err := h.svc.SaveLot(actor(c), l)
		if err == nil {
			return c.Redirect(lotPath(id), "ok", "Lot saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := h.lotForm(f, l)
	if err != nil {
		return err
	}
	return c.RenderInvalid("lot_form", "Lot", d)
}

func (h *handler) lotShow(c *web.Ctx) error {
	v, err := h.lot(c)
	if err != nil {
		return err
	}
	return c.Render("lot", "Lot "+v.Lot.Number, v)
}

type resultForm struct {
	domain.LotView
	F    *web.Form
	Rows []resultRow
}

type resultRow struct {
	domain.TestRow
	Field string
	Value string
	Valid int
}

func (h *handler) resultData(c *web.Ctx, f *web.Form) (resultForm, error) {
	v, err := h.lot(c)
	d := resultForm{LotView: v, F: f}
	for _, t := range v.Tests {
		row := resultRow{TestRow: t, Field: fmt.Sprintf("t%d", t.Test.ID)}
		row.Value = f.Get(row.Field)
		for _, r := range t.All {
			if r.VoidedBy == "" {
				row.Valid++
			}
		}
		d.Rows = append(d.Rows, row)
	}
	return d, err
}

func (h *handler) resultForm(c *web.Ctx) error {
	d, err := h.resultData(c, web.NewForm(map[string]string{"tested_at": web.FormatDateTime(time.Now())}))
	if err != nil {
		return err
	}
	return c.Render("results", "Results of lot "+d.Lot.Number, d)
}

// resultSave reads one field per test. Several values are separated by spaces.
func (h *handler) resultSave(c *web.Ctx) error {
	d, err := h.resultData(c, c.Form())
	if err != nil {
		return err
	}
	at := d.F.DateTime("tested_at", "Tested at", true)
	var list []domain.NewResult
	for _, row := range d.Rows {
		values := strings.Fields(strings.NewReplacer("< ", "<", "> ", ">", ";", " ").Replace(row.Value))
		if len(values) > 12 {
			d.F.Fail(row.Field, row.Test.Code+": enter at most 12 values.")
			break
		}
		for _, v := range values {
			list = append(list, domain.NewResult{LotID: d.Lot.ID, TestID: row.Test.ID, Raw: v, TestedAt: at, Source: "entered by hand"})
		}
	}
	if d.F.OK() {
		err := h.svc.AddResults(actor(c), list)
		if err == nil {
			return c.Redirect(lotPath(d.Lot.ID), "ok", fmt.Sprintf("%d results saved.", len(list)))
		}
		if !d.F.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("results", "Results of lot "+d.Lot.Number, d)
}

func (h *handler) resultCorrect(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	value, reason := f.Text("value", "Right value", 30, false), f.Text("reason", "Reason", 300, true)
	if !f.OK() {
		return formFault(f)
	}
	lot, err := h.svc.Correct(actor(c), id, value, reason)
	if err != nil {
		return err
	}
	return c.Redirect(lotPath(lot), "ok", "Correction saved. The first value stays visible.")
}

func (h *handler) lotRelease(c *web.Ctx) error {
	return h.decide(c, true, "Lot released.")
}

func (h *handler) lotReject(c *web.Ctx) error {
	return h.decide(c, false, "Lot rejected.")
}

func (h *handler) decide(c *web.Ctx, release bool, message string) error {
	return act(c, "/lots/%d", message, func(id int64, f *web.Form) error {
		note := f.Text("note", "Note", 300, false)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.DecideLot(actor(c), id, release, note)
	})
}

func (h *handler) lotReopen(c *web.Ctx) error {
	return withReason(c, "/lots/%d", "Lot reopened. Its valid certificates are marked for review.", func(id int64, reason string) error {
		return h.svc.ReopenLot(actor(c), id, reason)
	})
}

func (h *handler) importForm(c *web.Ctx) error {
	return c.Render("import", "Import results", web.NewForm(nil))
}

// importSave reads an uploaded file or pasted lines. A wrong row stops the
// whole import.
func (h *handler) importSave(c *web.Ctx) error {
	f := c.Form()
	text := f.Get("text")
	if raw, err := c.Upload("file"); err == nil && len(raw) > 0 {
		text = string(raw)
	}
	list, err := readResults(text)
	if err == nil {
		err = h.svc.AddResults(actor(c), list)
	}
	if err == nil {
		return c.Redirect("/lots", "ok", fmt.Sprintf("%d results imported.", len(list)))
	}
	if !f.Absorb(err) {
		return err
	}
	return c.RenderInvalid("import", "Import results", f)
}

// readResults reads CSV with a header line. Columns may be in any order:
// product, lot, test, result and, optional, tested.
func readResults(text string) ([]domain.NewResult, error) {
	// Files from old systems may end lines with a carriage return alone.
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.TrimPrefix(text, "\ufeff"))
	if strings.TrimSpace(text) == "" {
		return nil, fault.Invalid("text", "Choose a file or paste the lines.")
	}
	r := csv.NewReader(bytes.NewReader([]byte(text)))
	r.TrimLeadingSpace, r.FieldsPerRecord = true, -1
	if first, _, _ := strings.Cut(text, "\n"); strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	}
	head, err := r.Read()
	if err != nil {
		return nil, fault.Invalid("text", "The header line cannot be read: %v", err)
	}
	at := map[string]int{}
	for i, name := range head {
		at[strings.ToLower(strings.TrimSpace(name))] = i
	}
	for _, need := range []string{"product", "lot", "test", "result"} {
		if _, ok := at[need]; !ok {
			return nil, fault.Invalid("text", "The first line must name the columns product, lot, test and result. %q is missing.", need)
		}
	}
	var out []domain.NewResult
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fault.Invalid("text", "The file cannot be read: %v", err)
		}
		get := func(name string) string {
			if i, ok := at[name]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		n := domain.NewResult{Product: get("product"), Lot: get("lot"), Test: get("test"), Raw: get("result"), Source: "CSV import"}
		if v := get("tested"); v != "" {
			if n.TestedAt, err = parseWhen(v); err != nil {
				return nil, fault.Invalid("text", "Row %d: write the test date as 2026-03-31 or 2026-03-31 14:30.", len(out)+1)
			}
		}
		if out = append(out, n); len(out) > 5000 {
			return nil, fault.Invalid("text", "Import at most 5000 rows at once.")
		}
	}
	if len(out) == 0 {
		return nil, fault.Invalid("text", "The file has no rows below the header.")
	}
	return out, nil
}

// parseWhen reads a date or time. Without a zone it is server local time. A
// date alone means the end of that day, but not later than now, so that a test
// on the day of manufacture is not before it.
func parseWhen(v string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, v, time.Local); err == nil {
			return t, nil
		}
	}
	t, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if now := time.Now(); err == nil && now.Format("2006-01-02") == v {
		return now, nil
	}
	return t, err
}
