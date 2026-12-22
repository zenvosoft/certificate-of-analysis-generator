package domain

import (
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/audit"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/fault"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/store"
)

// CertRow is a certificate in a list.
type CertRow struct {
	Cert     Certificate
	Lot      Lot
	Product  Product
	Customer Customer
}

func (s *Service) certRows(tx *store.Tx, keep func(Certificate) bool) []CertRow {
	var out []CertRow
	list := s.certs.List(tx, keep)
	for i := len(list) - 1; i >= 0; i-- {
		out = append(out, s.certRow(tx, list[i]))
	}
	return out
}

func (s *Service) certRow(tx *store.Tx, c Certificate) CertRow {
	row := CertRow{Cert: c}
	row.Lot, _ = s.lots.Get(tx, c.LotID)
	row.Product, _ = s.products.Get(tx, row.Lot.ProductID)
	row.Customer, _ = s.customers.Get(tx, c.CustomerID)
	return row
}

// Certs lists certificates, newest first. Status "review" selects valid ones
// whose data changed after issue.
func (s *Service) Certs(search, status string) (out []CertRow, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, r := range s.certRows(tx, func(c Certificate) bool {
			return status == "" || c.Status == status || (status == "review" && c.Review != "" && c.Status == CertIssued)
		}) {
			if contains(strings.Join([]string{r.Cert.Number(), r.Cert.OrderNo, r.Cert.DeliveryNo, r.Lot.Number, r.Product.Label(), r.Customer.Label()}, " "), search) {
				out = append(out, r)
			}
		}
		return nil
	})
	return out, err
}

// Problem is a reason why a certificate cannot be issued as it is. A customer
// can accept some of them by a written deviation.
type Problem struct {
	Text     string
	Waivable bool
}

// draft is the evaluated content of a certificate that is not issued yet.
type draft struct {
	doc      Document
	problems []Problem
	results  []int64
}

// evaluate builds the document from the present data and finds the problems.
func (s *Service) evaluate(tx *store.Tx, a Actor, c Certificate) (d draft, err error) {
	set := s.rules(tx)
	lot, err := s.lots.Get(tx, c.LotID)
	if err != nil {
		return d, err
	}
	p, err := s.products.Get(tx, lot.ProductID)
	if err != nil {
		return d, err
	}
	customer, err := s.customers.Get(tx, c.CustomerID)
	if err != nil {
		return d, err
	}
	stop := func(waivable bool, format string, args ...any) {
		d.problems = append(d.problems, Problem{Text: fmt.Sprintf(format, args...), Waivable: waivable})
	}
	d.doc = Document{
		Organisation: set.Organisation, Address: set.Address, Laboratory: set.Laboratory, Paper: set.Paper,
		Product: p.Name, ProductCode: p.Code, Identity: p.Identity, Storage: p.Storage,
		Lot: lot.Number, Made: lot.Made, Expires: lot.Expires, LifeLabel: p.LifeLabel(),
		Customer: customer.Name, CustomerAddr: customer.Address, CustomerItem: c.CustomerItem,
		OrderNo: c.OrderNo, DeliveryNo: c.DeliveryNo, Statement: set.Statement, Footer: set.Footer,
		VerifyURL: set.VerifyURL, ApprovedBy: a.FullName,
	}
	if c.Quantity > 0 {
		d.doc.Quantity = strings.TrimSpace(strconv.FormatFloat(c.Quantity, 'f', -1, 64) + " " + p.Unit)
	}
	if set.Organisation == "" {
		stop(false, "Enter the name of your organisation under Settings.")
	}
	if lot.Status != LotReleased {
		stop(false, "Lot %s is not released.", lot.Number)
	}
	if lot.Expired(time.Now()) {
		stop(false, "Lot %s has passed its %s.", lot.Number, strings.ToLower(p.LifeLabel()))
	} else if why := lifeProblem(lot, customer, c.ShipDate); why != "" {
		stop(true, "%s", why)
	}
	spec, ok := s.applicable(tx, p.ID, customer.ID)
	if !ok {
		stop(false, "The product has no released specification.")
		return d, nil
	}
	d.doc.Spec = spec.Title()
	if d.doc.CustomerItem == "" {
		d.doc.CustomerItem = spec.CustomerItem
	}
	own := false
	for _, x := range s.loadBook(tx, p.ID).assess(lot, s.linesOf(tx, spec.ID)) {
		row := DocLine{Test: x.Test.Name, Method: x.Test.Method, Unit: x.Test.Unit, Limits: x.Line.Limits(), Result: x.Outcome.Reported, Verdict: "Conforms"}
		switch x.Outcome.State {
		case StateMissing:
			stop(false, "%s has no result.", x.Test.Name)
			row.Result, row.Verdict = "", "Not tested"
		case StateFail:
			stop(true, "%s: %s.", x.Test.Name, x.Outcome.Reason)
			row.Verdict = "Does not conform"
		}
		if x.Outcome.State == StateOK && x.Line.Limits() == "Report result" {
			row.Verdict = "Information"
		}
		if x.From.ID != 0 {
			row.Mark = strings.Repeat("*", 1+countMarks(d.doc.Lines))
			d.doc.Notes = append(d.doc.Notes, fmt.Sprintf("%s Periodic test. Result of lot %s, tested %s.", row.Mark, x.From.Number, x.Results[len(x.Results)-1].TestedAt.Local().Format("2 Jan 2006")))
		}
		for _, r := range x.Results {
			d.results = append(d.results, r.ID)
			own = own || r.By == a.Name
		}
		if x.Line.Printed {
			d.doc.Lines = append(d.doc.Lines, row)
		} else if row.Mark != "" {
			d.doc.Notes = d.doc.Notes[:len(d.doc.Notes)-1]
		}
	}
	if own && set.SecondPerson && a.Approver {
		stop(false, "You recorded a result on this certificate. Another approver must issue it.")
	}
	if c.Deviation != "" {
		d.doc.Notes = append(d.doc.Notes, "Deviation accepted by the customer, "+c.DeviationRef+": "+c.Deviation)
	}
	if c.Note != "" {
		d.doc.Notes = append(d.doc.Notes, c.Note)
	}
	if c.Revision > 0 {
		if old, err := s.certs.Get(tx, c.Replaces); err == nil {
			d.doc.Notes = append(d.doc.Notes, "This certificate replaces "+old.Number()+". Reason: "+c.Reason)
		}
	}
	return d, nil
}

func countMarks(lines []DocLine) (n int) {
	for _, l := range lines {
		if l.Mark != "" {
			n++
		}
	}
	return n
}

// SaveCert adds a draft when c.ID is zero and changes it otherwise.
func (s *Service) SaveCert(a Actor, c Certificate) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if c.ID != 0 {
			old, err := s.draftCert(tx, c.ID)
			if err != nil {
				return err
			}
			c.LotID, c.CustomerID = old.LotID, old.CustomerID
			old.OrderNo, old.DeliveryNo, old.CustomerItem, old.Quantity, old.ShipDate, old.Note =
				c.OrderNo, c.DeliveryNo, c.CustomerItem, c.Quantity, c.ShipDate, c.Note
			c = old
		}
		lot, err := s.lots.Get(tx, c.LotID)
		if err != nil {
			return fault.Invalid("lot", "Choose a lot.")
		}
		if lot.Status == LotRejected {
			return fault.Invalid("lot", "Lot %s is rejected.", lot.Number)
		}
		customer, err := s.customers.Get(tx, c.CustomerID)
		if err != nil || !customer.Active {
			return fault.Invalid("customer", "Choose an active customer.")
		}
		if lot.Quantity > 0 {
			shipped := c.Quantity
			for _, x := range s.certs.List(tx, func(x Certificate) bool {
				return x.LotID == lot.ID && x.ID != c.ID && x.ID != c.Replaces && (x.Status == CertDraft || x.Status == CertIssued)
			}) {
				shipped += x.Quantity
			}
			if shipped > lot.Quantity*(1+1e-9) {
				return fault.Invalid("quantity", "Lot %s has %s. With the other certificates, %s would be certified.", lot.Number, number(lot.Quantity), number(shipped))
			}
		}
		if c.ID == 0 {
			c.Status, c.PreparedBy = CertDraft, a.Name
			if err := s.certs.Insert(tx, &c); err != nil {
				return err
			}
			return s.log.Add(tx, a.Name, "prepared", "certificate", c.ID, "Lot "+lot.Number+" for "+customer.Name)
		}
		if err := s.certs.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "changed", "certificate", c.ID, "Delivery data")
	})
	return c.ID, err
}

func number(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func (s *Service) draftCert(tx *store.Tx, id int64) (Certificate, error) {
	c, err := s.certs.Get(tx, id)
	if err == nil && c.Status != CertDraft {
		err = fault.Invalid("", "%s is issued and never changes. Make a revision.", c.Number())
	}
	return c, err
}

// SetDeviation records what the customer accepted in writing. An empty
// reference removes it.
func (s *Service) SetDeviation(a Actor, id int64, reference, text string) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.draftCert(tx, id)
		if err != nil {
			return err
		}
		if (reference == "") != (text == "") {
			return fault.Invalid("", "Enter both the reference and what the customer accepted.")
		}
		c.DeviationRef, c.Deviation, c.DeviationBy = reference, text, a.Name
		if err := s.certs.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "set deviation", "certificate", id, reference+" "+text)
	})
}

// DiscardCert deletes a draft. A draft has no number, so none is lost.
func (s *Service) DiscardCert(a Actor, id int64) (lotID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		c, err := s.draftCert(tx, id)
		if err != nil {
			return err
		}
		lotID = c.LotID
		if err := s.certs.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "discarded certificate draft", "lot", c.LotID, c.OrderNo)
	})
	return lotID, err
}

// Issue numbers a draft, freezes its content and replaces the revision before.
func (s *Service) Issue(a Actor, id int64) (c Certificate, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		if c, err = s.draftCert(tx, id); err != nil {
			return err
		}
		d, err := s.evaluate(tx, a, c)
		if err != nil {
			return err
		}
		for _, p := range d.problems {
			if !p.Waivable {
				return fault.Invalid("", "%s", p.Text)
			}
			if c.Deviation == "" {
				return fault.Invalid("", "%s The customer must accept this in writing. Record the deviation first.", p.Text)
			}
		}
		if c.Deviation != "" && len(d.problems) == 0 {
			return fault.Invalid("", "The certificate states a deviation, but nothing deviates any more. Remove the deviation.")
		}
		now := time.Now()
		if c.Replaces != 0 {
			old, err := s.certs.Get(tx, c.Replaces)
			if err != nil {
				return err
			}
			if old.Status != CertIssued {
				return fault.Invalid("", "%s is %s and cannot be replaced.", old.Number(), old.Status)
			}
			old.Status, old.EndedBy, old.EndedAt, old.EndReason, old.Review = CertReplaced, a.Name, now.UTC(), c.Reason, ""
			if err := s.certs.Update(tx, &old); err != nil {
				return err
			}
			if err := s.log.Add(tx, a.Name, "replaced", "certificate", old.ID, "By revision "+strconv.Itoa(c.Revision)+". "+c.Reason); err != nil {
				return err
			}
		} else {
			c.Prefix, c.Year = s.rules(tx).Prefix, now.Year()
			for _, x := range s.certs.List(tx, func(x Certificate) bool { return x.Year == c.Year }) {
				c.Seq = max(c.Seq, x.Seq)
			}
			c.Seq++
		}
		if c.Code, err = newCode(); err != nil {
			return err
		}
		c.Status, c.IssuedBy, c.IssuedAt = CertIssued, a.Name, now.UTC()
		c.Doc, c.ResultIDs = d.doc, d.results
		if err := s.certs.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "issued", "certificate", id, c.Number()+" for "+d.doc.Customer)
	})
	return c, err
}

// newCode makes a verification code that cannot be guessed (60 random bits).
func newCode() (string, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	t := base32.StdEncoding.EncodeToString(raw)[:12]
	return t[:4] + "-" + t[4:8] + "-" + t[8:], nil
}

// Revise prepares the next revision of a valid certificate.
func (s *Service) Revise(a Actor, id int64, reason string) (next int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		c, err := s.certs.Get(tx, id)
		if err != nil {
			return err
		}
		if c.Status != CertIssued {
			return fault.Invalid("", "Only a valid certificate can be revised. This one is %s.", strings.ToLower(c.StatusText()))
		}
		if x, open := s.certs.First(tx, func(x Certificate) bool { return x.Replaces == id && x.Status == CertDraft }); open {
			return fault.Invalid("", "A revision is already open: draft %d.", x.ID)
		}
		n := Certificate{Prefix: c.Prefix, Year: c.Year, Seq: c.Seq, Revision: c.Revision + 1, LotID: c.LotID, CustomerID: c.CustomerID,
			OrderNo: c.OrderNo, DeliveryNo: c.DeliveryNo, CustomerItem: c.CustomerItem, Quantity: c.Quantity, ShipDate: c.ShipDate, Note: c.Note,
			Status: CertDraft, PreparedBy: a.Name, Reason: reason, Replaces: c.ID}
		if err := s.certs.Insert(tx, &n); err != nil {
			return err
		}
		next = n.ID
		return s.log.Add(tx, a.Name, "opened revision", "certificate", id, reason)
	})
	return next, err
}

// Withdraw ends a valid certificate without a replacement.
func (s *Service) Withdraw(a Actor, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.certs.Get(tx, id)
		if err != nil {
			return err
		}
		if c.Status != CertIssued {
			return fault.Invalid("", "Only a valid certificate can be withdrawn. This one is %s.", strings.ToLower(c.StatusText()))
		}
		c.Status, c.EndedBy, c.EndedAt, c.EndReason, c.Review = CertWithdrawn, a.Name, time.Now().UTC(), reason, ""
		if err := s.certs.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "withdrawn", "certificate", id, reason)
	})
}

// Confirm closes the review of a certificate that is still right.
func (s *Service) Confirm(a Actor, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.certs.Get(tx, id)
		if err != nil {
			return err
		}
		if c.Status != CertIssued || c.Review == "" {
			return fault.Invalid("", "Nothing is waiting for review.")
		}
		lot, err := s.lots.Get(tx, c.LotID)
		if err != nil {
			return err
		}
		if lot.Status != LotReleased {
			return fault.Invalid("", "Lot %s is not released. Decide on the lot first.", lot.Number)
		}
		c.Review = ""
		if err := s.certs.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "confirmed after review", "certificate", id, reason)
	})
}

// CertView is everything shown on a certificate page.
type CertView struct {
	CertRow
	Doc      Document
	Problems []Problem
	Family   []Certificate // all revisions
	Open     int64         // draft revision, if any
	History  []audit.Entry
}

// Issuable reports whether the current user can issue the draft now.
func (v CertView) Issuable() bool {
	for _, p := range v.Problems {
		if !p.Waivable || v.Cert.Deviation == "" {
			return false
		}
	}
	return v.Cert.Deviation == "" || len(v.Problems) > 0
}

// CertDetail loads a certificate page. A draft is evaluated with the present
// data; an issued certificate shows its frozen content.
func (s *Service) CertDetail(a Actor, id int64) (v CertView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		c, err := s.certs.Get(tx, id)
		if err != nil {
			return err
		}
		v.CertRow, v.Doc = s.certRow(tx, c), c.Doc
		if c.Status == CertDraft {
			d, err := s.evaluate(tx, a, c)
			if err != nil {
				return err
			}
			v.Doc, v.Problems = d.doc, d.problems
			v.Doc.ApprovedBy = ""
		}
		if c.Seq != 0 {
			v.Family = s.certs.List(tx, func(x Certificate) bool { return x.Year == c.Year && x.Seq == c.Seq })
			sort.SliceStable(v.Family, func(i, j int) bool { return v.Family[i].Revision < v.Family[j].Revision })
			for _, x := range v.Family {
				if x.Replaces == id && x.Status == CertDraft {
					v.Open = x.ID
				}
			}
		}
		v.History = s.log.For(tx, "certificate", id)
		return nil
	})
	return v, err
}

// CertByNumber finds an issued certificate by its printed number.
func (s *Service) CertByNumber(text string) (id int64, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		c, ok := s.certs.First(tx, func(c Certificate) bool { return c.Status != CertDraft && same(c.Number(), text) })
		if !ok {
			return store.ErrNotFound
		}
		id = c.ID
		return nil
	})
	return id, err
}

// Verification is what the public page tells about a certificate.
type Verification struct {
	Found   bool
	Cert    Certificate
	Current string // number of the valid revision that replaced it
}

// Verify looks up a verification code.
func (s *Service) Verify(code string) (v Verification, err error) {
	plain := func(t string) string {
		return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(t))
	}
	code = plain(code)
	if len(code) != 12 {
		return v, nil
	}
	err = s.db.View(func(tx *store.Tx) error {
		v.Cert, v.Found = s.certs.First(tx, func(c Certificate) bool { return c.Code != "" && plain(c.Code) == code })
		if v.Found && v.Cert.Status == CertReplaced {
			if n, ok := s.certs.First(tx, func(x Certificate) bool {
				return x.Year == v.Cert.Year && x.Seq == v.Cert.Seq && x.Status == CertIssued
			}); ok {
				v.Current = n.Number()
			}
		}
		return nil
	})
	return v, err
}

// Board is the dashboard.
type Board struct {
	Waiting []LotRow // results missing
	Ready   []LotRow // complete, waiting for a decision
	Drafts  []CertRow
	Review  []CertRow
	Issued  int // valid certificates of the last 30 days
	Setup   bool
}

// Board loads the dashboard.
func (s *Service) Board() (b Board, err error) {
	since := time.Now().AddDate(0, 0, -30)
	err = s.db.View(func(tx *store.Tx) error {
		b.Setup = s.rules(tx).Organisation == ""
		for _, l := range s.lotRows(tx, func(l Lot) bool { return l.Status == LotTesting }) {
			if l.NoSpec || l.Tally.Missing > 0 {
				b.Waiting = append(b.Waiting, l)
			} else {
				b.Ready = append(b.Ready, l)
			}
		}
		b.Drafts = s.certRows(tx, func(c Certificate) bool { return c.Status == CertDraft })
		b.Review = s.certRows(tx, func(c Certificate) bool { return c.Status == CertIssued && c.Review != "" })
		b.Issued = s.certs.Count(tx, func(c Certificate) bool { return c.Status == CertIssued && c.IssuedAt.After(since) })
		return nil
	})
	return b, err
}

// Count is a named number.
type Count struct {
	Label string
	N     int
}

// Report covers a period.
type Report struct {
	Issued, Revised, Withdrawn, Deviations int
	LotsDecided, LotsReleased              int
	Turnaround                             time.Duration // mean time from lot registration to release
	Results, Failing                       int
	Customers, FailingTests                []Count
}

// Report evaluates certificates, lots and results from a day up to an end that
// is not included.
func (s *Service) Report(from, to time.Time) (r Report, err error) {
	in := func(t time.Time) bool { return !t.Before(from) && t.Before(to) }
	err = s.db.View(func(tx *store.Tx) error {
		customers, tests := map[string]int{}, map[string]int{}
		names := map[int64]string{}
		for _, c := range s.customers.List(tx, nil) {
			names[c.ID] = c.Name
		}
		for _, c := range s.certs.List(tx, func(c Certificate) bool { return c.Status != CertDraft }) {
			if in(c.IssuedAt) {
				r.Issued++
				customers[names[c.CustomerID]]++
				if c.Revision > 0 {
					r.Revised++
				}
				if c.Deviation != "" {
					r.Deviations++
				}
			}
			if c.Status == CertWithdrawn && in(c.EndedAt) {
				r.Withdrawn++
			}
		}
		var total time.Duration
		products := map[int64]int64{}
		for _, l := range s.lots.List(tx, nil) {
			products[l.ID] = l.ProductID
			if l.Status == LotTesting || !in(l.DecidedAt) {
				continue
			}
			r.LotsDecided++
			if l.Status == LotReleased {
				r.LotsReleased++
				total += l.DecidedAt.Sub(l.CreatedAt)
			}
		}
		if r.LotsReleased > 0 {
			r.Turnaround = total / time.Duration(r.LotsReleased)
		}
		// Single results against the standard specification in force today.
		type key struct{ product, test int64 }
		limits := map[key]Line{}
		for _, spec := range s.specs.List(tx, func(x Spec) bool { return x.Status == SpecReleased && x.CustomerID == 0 }) {
			for _, l := range s.linesOf(tx, spec.ID) {
				limits[key{spec.ProductID, l.TestID}] = l
			}
		}
		kinds := map[int64]Test{}
		for _, t := range s.tests.List(tx, nil) {
			kinds[t.ID] = t
		}
		rule := s.rules(tx).Rounding
		for _, x := range s.results.List(tx, func(x Result) bool { return x.VoidedBy == "" && in(x.TestedAt) }) {
			l, ok := limits[key{products[x.LotID], x.TestID}]
			if !ok {
				continue
			}
			r.Results++
			if judge(l, kinds[x.TestID].Kind, []string{x.Raw}, rule).State == StateFail {
				r.Failing++
				tests[kinds[x.TestID].Name]++
			}
		}
		r.Customers, r.FailingTests = ranked(customers), ranked(tests)
		return nil
	})
	return r, err
}

// FailRate is the share of failing results in percent.
func (r Report) FailRate() float64 {
	if r.Results == 0 {
		return 0
	}
	return float64(r.Failing) / float64(r.Results) * 100
}

func ranked(m map[string]int) []Count {
	out := make([]Count, 0, len(m))
	for k, n := range m {
		out = append(out, Count{k, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Label < out[j].Label
	})
	return out[:min(len(out), 10)]
}
