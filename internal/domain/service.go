package domain

import (
	"sort"
	"strings"
	"time"

	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/audit"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/fault"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/store"
)

// Service is the entry point to all operations.
type Service struct {
	db        *store.DB
	log       *audit.Log
	settings  *store.Table[Settings, *Settings]
	tests     *store.Table[Test, *Test]
	products  *store.Table[Product, *Product]
	customers *store.Table[Customer, *Customer]
	specs     *store.Table[Spec, *Spec]
	lines     *store.Table[Line, *Line]
	lots      *store.Table[Lot, *Lot]
	results   *store.Table[Result, *Result]
	certs     *store.Table[Certificate, *Certificate]
}

// New registers the tables.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, log: log,
		settings:  store.NewTable[Settings](db, "settings"),
		tests:     store.NewTable[Test](db, "tests"),
		products:  store.NewTable[Product](db, "products"),
		customers: store.NewTable[Customer](db, "customers"),
		specs:     store.NewTable[Spec](db, "specs"),
		lines:     store.NewTable[Line](db, "lines"),
		lots:      store.NewTable[Lot](db, "lots"),
		results:   store.NewTable[Result](db, "results"),
		certs:     store.NewTable[Certificate](db, "certificates"),
	}
}

func (s *Service) rules(tx *store.Tx) Settings {
	if v, ok := s.settings.First(tx, nil); ok {
		return v
	}
	return defaults()
}

// Settings returns the issuer data and rules.
func (s *Service) Settings() (v Settings, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		v = s.rules(tx)
		return nil
	})
	return v, err
}

// SaveSettings replaces the issuer data and rules.
func (s *Service) SaveSettings(a Actor, v Settings) error {
	return s.db.Update(func(tx *store.Tx) error {
		old, exists := s.settings.First(tx, nil)
		var err error
		if exists {
			v.Meta = old.Meta
			err = s.settings.Update(tx, &v)
		} else {
			err = s.settings.Insert(tx, &v)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "changed", "settings", v.ID, "Issuer data and rules")
	})
}

// SaveTest adds a test when t.ID is zero and changes it otherwise.
func (s *Service) SaveTest(a Actor, t Test) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.tests.First(tx, func(x Test) bool { return x.ID != t.ID && same(x.Code, t.Code) }); dup {
			return fault.Invalid("code", "Test %s already exists.", t.Code)
		}
		if t.ID == 0 {
			t.Active = true
			if err := s.tests.Insert(tx, &t); err != nil {
				return err
			}
			return s.log.Add(tx, a.Name, "created", "test", t.ID, t.Label())
		}
		old, err := s.tests.Get(tx, t.ID)
		if err != nil {
			return err
		}
		if old.Kind != t.Kind || old.Unit != t.Unit {
			if n := s.results.Count(tx, func(r Result) bool { return r.TestID == t.ID }); n > 0 {
				return fault.Invalid("unit", "The kind and unit cannot change because %d results use them. Add a new test.", n)
			}
		}
		t.Meta = old.Meta
		if err := s.tests.Update(tx, &t); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "changed", "test", t.ID, t.Label()+", method "+t.Method)
	})
}

// Tests lists tests by code.
func (s *Service) Tests(activeOnly bool) (out []Test, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		out = s.tests.List(tx, func(t Test) bool { return !activeOnly || t.Active })
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, err
}

// Test returns one test.
func (s *Service) Test(id int64) (t Test, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		t, err = s.tests.Get(tx, id)
		return err
	})
	return t, err
}

// SaveCustomer adds a customer when c.ID is zero and changes it otherwise.
func (s *Service) SaveCustomer(a Actor, c Customer) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.customers.First(tx, func(x Customer) bool { return x.ID != c.ID && same(x.Code, c.Code) }); dup {
			return fault.Invalid("code", "Customer %s already exists.", c.Code)
		}
		if c.ID == 0 {
			c.Active = true
			if err := s.customers.Insert(tx, &c); err != nil {
				return err
			}
			return s.log.Add(tx, a.Name, "created", "customer", c.ID, c.Label())
		}
		old, err := s.customers.Get(tx, c.ID)
		if err != nil {
			return err
		}
		c.Meta = old.Meta
		if err := s.customers.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "changed", "customer", c.ID, c.Label())
	})
	return c.ID, err
}

// Customers lists customers matching a search.
func (s *Service) Customers(search string, activeOnly bool) (out []Customer, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		out = s.customers.List(tx, func(c Customer) bool { return (!activeOnly || c.Active) && contains(c.Label(), search) })
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, err
}

func contains(text, search string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(strings.TrimSpace(search)))
}

// CustomerView is everything shown on a customer page.
type CustomerView struct {
	Customer Customer
	Specs    []SpecRow
	Certs    []CertRow
	History  []audit.Entry
}

// CustomerDetail loads a customer page.
func (s *Service) CustomerDetail(id int64) (v CustomerView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if v.Customer, err = s.customers.Get(tx, id); err != nil {
			return err
		}
		v.Specs = s.specRows(tx, func(x Spec) bool { return x.CustomerID == id })
		v.Certs = s.certRows(tx, func(c Certificate) bool { return c.CustomerID == id })
		v.Certs = v.Certs[:min(len(v.Certs), 20)]
		v.History = s.log.For(tx, "customer", id)
		return nil
	})
	return v, err
}

// SaveProduct adds a product when p.ID is zero and changes it otherwise.
func (s *Service) SaveProduct(a Actor, p Product) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.products.First(tx, func(x Product) bool { return x.ID != p.ID && same(x.Code, p.Code) }); dup {
			return fault.Invalid("code", "Product %s already exists.", p.Code)
		}
		if p.ID == 0 {
			p.Active = true
			if err := s.products.Insert(tx, &p); err != nil {
				return err
			}
			return s.log.Add(tx, a.Name, "created", "product", p.ID, p.Label())
		}
		old, err := s.products.Get(tx, p.ID)
		if err != nil {
			return err
		}
		p.Meta = old.Meta
		if err := s.products.Update(tx, &p); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "changed", "product", p.ID, p.Label())
	})
	return p.ID, err
}

// ProductRow is a product in a list.
type ProductRow struct {
	Product  Product
	Standard Spec // released standard specification, if any
	Lots     int
}

// Products lists products matching a search.
func (s *Service) Products(search string, activeOnly bool) (out []ProductRow, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		lots := map[int64]int{}
		for _, l := range s.lots.List(tx, nil) {
			lots[l.ProductID]++
		}
		for _, p := range s.products.List(tx, func(p Product) bool {
			return (!activeOnly || p.Active) && contains(p.Label()+" "+p.Identity, search)
		}) {
			row := ProductRow{Product: p, Lots: lots[p.ID]}
			row.Standard, _ = s.current(tx, p.ID, 0)
			out = append(out, row)
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Product.Code < out[j].Product.Code })
	return out, err
}

// SpecRow is a specification in a list.
type SpecRow struct {
	Spec     Spec
	Product  Product
	Customer Customer
	Lines    int
}

// For names who the specification is for.
func (r SpecRow) For() string {
	if r.Spec.CustomerID == 0 {
		return "Standard"
	}
	return r.Customer.Name
}

func (s *Service) specRows(tx *store.Tx, keep func(Spec) bool) []SpecRow {
	var out []SpecRow
	list := s.specs.List(tx, keep)
	for i := len(list) - 1; i >= 0; i-- {
		row := SpecRow{Spec: list[i]}
		row.Product, _ = s.products.Get(tx, row.Spec.ProductID)
		row.Customer, _ = s.customers.Get(tx, row.Spec.CustomerID)
		row.Lines = s.lines.Count(tx, func(l Line) bool { return l.SpecID == row.Spec.ID })
		out = append(out, row)
	}
	return out
}

// ProductView is everything shown on a product page.
type ProductView struct {
	Product Product
	Specs   []SpecRow
	Lots    []LotRow
	History []audit.Entry
}

// ProductDetail loads a product page.
func (s *Service) ProductDetail(id int64) (v ProductView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if v.Product, err = s.products.Get(tx, id); err != nil {
			return err
		}
		v.Specs = s.specRows(tx, func(x Spec) bool { return x.ProductID == id })
		v.Lots = s.lotRows(tx, func(l Lot) bool { return l.ProductID == id })
		v.Lots = v.Lots[:min(len(v.Lots), 15)]
		v.History = s.log.For(tx, "product", id)
		return nil
	})
	return v, err
}

// current returns the released specification of a product for a customer,
// without falling back to the standard one.
func (s *Service) current(tx *store.Tx, productID, customerID int64) (Spec, bool) {
	return s.specs.First(tx, func(x Spec) bool {
		return x.ProductID == productID && x.CustomerID == customerID && x.Status == SpecReleased
	})
}

// applicable returns the customer's own specification or the standard one.
func (s *Service) applicable(tx *store.Tx, productID, customerID int64) (Spec, bool) {
	if customerID != 0 {
		if v, ok := s.current(tx, productID, customerID); ok {
			return v, true
		}
	}
	return s.current(tx, productID, 0)
}

func (s *Service) linesOf(tx *store.Tx, specID int64) []Line {
	list := s.lines.List(tx, func(l Line) bool { return l.SpecID == specID })
	sort.SliceStable(list, func(i, j int) bool { return list[i].Position < list[j].Position })
	return list
}

// AddSpec adds a draft version. It can copy the lines of another version of
// the same product, for example the standard one as a start for a customer.
func (s *Service) AddSpec(a Actor, v Spec, copyFrom int64) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		p, err := s.products.Get(tx, v.ProductID)
		if err != nil {
			return err
		}
		if v.CustomerID != 0 {
			if c, err := s.customers.Get(tx, v.CustomerID); err != nil || !c.Active {
				return fault.Invalid("customer", "Choose an active customer.")
			}
		}
		for _, x := range s.specs.List(tx, func(x Spec) bool { return x.ProductID == v.ProductID && x.CustomerID == v.CustomerID }) {
			if x.Status == SpecDraft {
				return fault.Invalid("customer", "Version %d is still a draft. Finish or delete it first.", x.Number)
			}
			v.Number = max(v.Number, x.Number)
		}
		v.Number, v.Status = v.Number+1, SpecDraft
		if err := s.specs.Insert(tx, &v); err != nil {
			return err
		}
		if copyFrom != 0 {
			src, err := s.specs.Get(tx, copyFrom)
			if err != nil || src.ProductID != v.ProductID {
				return fault.Invalid("copy_from", "Choose a specification of this product.")
			}
			for _, l := range s.linesOf(tx, copyFrom) {
				l.SpecID = v.ID
				if err := s.lines.Insert(tx, &l); err != nil {
					return err
				}
			}
		}
		return s.log.Add(tx, a.Name, "created", "specification", v.ID, p.Code+" "+v.Title())
	})
	return v.ID, err
}

func (s *Service) draftSpec(tx *store.Tx, id int64) (Spec, error) {
	v, err := s.specs.Get(tx, id)
	if err == nil && v.Status != SpecDraft {
		err = fault.Invalid("", "Version %d is %s and cannot change. Add a new version.", v.Number, v.Status)
	}
	return v, err
}

// SaveLine adds or changes a line of a draft.
func (s *Service) SaveLine(a Actor, l Line) error {
	return s.db.Update(func(tx *store.Tx) error {
		if l.ID != 0 {
			old, err := s.lines.Get(tx, l.ID)
			if err != nil {
				return err
			}
			l.Meta, l.SpecID = old.Meta, old.SpecID
		}
		if _, err := s.draftSpec(tx, l.SpecID); err != nil {
			return err
		}
		t, err := s.tests.Get(tx, l.TestID)
		if err != nil || !t.Active {
			return fault.Invalid("test", "Choose an active test.")
		}
		if _, dup := s.lines.First(tx, func(x Line) bool { return x.ID != l.ID && x.SpecID == l.SpecID && x.TestID == l.TestID }); dup {
			return fault.Invalid("test", "%s is already in this specification.", t.Code)
		}
		if err := l.complete(t, s.rules(tx).Rounding); err != nil {
			return err
		}
		if l.ID == 0 {
			err = s.lines.Insert(tx, &l)
		} else {
			err = s.lines.Update(tx, &l)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "set limit", "specification", l.SpecID, t.Code+": "+l.Limits())
	})
}

// complete checks the limits against the kind of test and prints them with the
// decimals of the line, so that the certificate shows how exactly they apply.
func (l *Line) complete(t Test, rule string) error {
	if t.Kind == KindCheck {
		l.Min, l.Max, l.Decimals = "", "", 0
		if l.Requirement == "" {
			return fault.Invalid("requirement", "Describe what is accepted, for example: White powder, no lumps.")
		}
		return nil
	}
	l.Requirement = ""
	for _, side := range []struct {
		field string
		value *string
	}{{"min", &l.Min}, {"max", &l.Max}} {
		if *side.value == "" {
			continue
		}
		v, ok := parseDecimal(*side.value)
		if !ok {
			return fault.Invalid(side.field, "Write the limit as a plain number with a decimal point, for example 98.5.")
		}
		if places(*side.value) > l.Decimals {
			return fault.Invalid("decimals", "The limit %s has more decimals than the reported result.", *side.value)
		}
		*side.value = roundTo(v, l.Decimals, rule)
	}
	low, a := parseDecimal(l.Min)
	high, b := parseDecimal(l.Max)
	if a && b && low.Cmp(high) > 0 {
		return fault.Invalid("max", "The maximum is below the minimum.")
	}
	return nil
}

// DeleteLine removes a line from a draft.
func (s *Service) DeleteLine(a Actor, id int64) (specID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		l, err := s.lines.Get(tx, id)
		if err != nil {
			return err
		}
		specID = l.SpecID
		if _, err := s.draftSpec(tx, specID); err != nil {
			return err
		}
		if err := s.lines.Delete(tx, id); err != nil {
			return err
		}
		t, _ := s.tests.Get(tx, l.TestID)
		return s.log.Add(tx, a.Name, "removed limit", "specification", specID, t.Code)
	})
	return specID, err
}

// DeleteSpec removes a draft that was never used.
func (s *Service) DeleteSpec(a Actor, id int64) (productID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		v, err := s.draftSpec(tx, id)
		if err != nil {
			return err
		}
		productID = v.ProductID
		for _, l := range s.linesOf(tx, id) {
			if err := s.lines.Delete(tx, l.ID); err != nil {
				return err
			}
		}
		if err := s.specs.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "deleted draft", "product", productID, "Specification "+v.Title())
	})
	return productID, err
}

// ReleaseSpec puts a draft into force and supersedes the version before it.
func (s *Service) ReleaseSpec(a Actor, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.draftSpec(tx, id)
		if err != nil {
			return err
		}
		lines := s.linesOf(tx, id)
		printed := 0
		for _, l := range lines {
			if l.Printed {
				printed++
			}
		}
		if printed == 0 {
			return fault.Invalid("", "Add at least one test that is printed on the certificate.")
		}
		if v.CustomerID != 0 {
			if _, ok := s.current(tx, v.ProductID, 0); !ok {
				return fault.Invalid("", "Release the standard specification first. Lots are released against it.")
			}
		}
		if old, ok := s.current(tx, v.ProductID, v.CustomerID); ok {
			old.Status = SpecSuperseded
			if err := s.specs.Update(tx, &old); err != nil {
				return err
			}
			if err := s.log.Add(tx, a.Name, "superseded", "specification", old.ID, "By version "+v.Title()); err != nil {
				return err
			}
		}
		v.Status, v.ReleasedBy, v.ReleasedAt = SpecReleased, a.Name, time.Now().UTC()
		if err := s.specs.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "released", "specification", id, v.Title())
	})
}

// EndSpec takes a customer specification out of force. The standard one then
// applies to the customer again.
func (s *Service) EndSpec(a Actor, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.specs.Get(tx, id)
		if err != nil {
			return err
		}
		if v.Status != SpecReleased || v.CustomerID == 0 {
			return fault.Invalid("", "Only a released customer specification can be ended.")
		}
		v.Status = SpecSuperseded
		if err := s.specs.Update(tx, &v); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "ended", "specification", id, v.Title())
	})
}

// LineRow is a limit line with its test and the standard limit to compare.
type LineRow struct {
	Line     Line
	Test     Test
	Standard string // limit of the standard specification, for customer versions
}

// SpecView is everything shown on a specification page.
type SpecView struct {
	SpecRow
	Rows    []LineRow
	History []audit.Entry
}

// SpecDetail loads a specification page.
func (s *Service) SpecDetail(id int64) (v SpecView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		rows := s.specRows(tx, func(x Spec) bool { return x.ID == id })
		if len(rows) == 0 {
			return store.ErrNotFound
		}
		v.SpecRow = rows[0]
		standard := map[int64]string{}
		if v.Spec.CustomerID != 0 {
			if base, ok := s.current(tx, v.Spec.ProductID, 0); ok {
				for _, l := range s.linesOf(tx, base.ID) {
					standard[l.TestID] = l.Limits()
				}
			}
		}
		for _, l := range s.linesOf(tx, id) {
			row := LineRow{Line: l, Standard: standard[l.TestID]}
			if row.Test, err = s.tests.Get(tx, l.TestID); err != nil {
				return err
			}
			v.Rows = append(v.Rows, row)
		}
		v.History = s.log.For(tx, "specification", id)
		return nil
	})
	return v, err
}

// Line returns one limit line.
func (s *Service) Line(id int64) (l Line, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		l, err = s.lines.Get(tx, id)
		return err
	})
	return l, err
}
