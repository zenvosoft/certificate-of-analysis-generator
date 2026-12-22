package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/audit"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/fault"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/store"
)

// book holds what is needed to judge the lots of one product.
type book struct {
	rule    string
	tests   map[int64]Test
	lots    map[int64]Lot
	results map[int64]map[int64][]Result // valid results by lot and test, oldest first
}

func (s *Service) loadBook(tx *store.Tx, productID int64) *book {
	b := &book{rule: s.rules(tx).Rounding, tests: map[int64]Test{}, lots: map[int64]Lot{}, results: map[int64]map[int64][]Result{}}
	for _, t := range s.tests.List(tx, nil) {
		b.tests[t.ID] = t
	}
	for _, l := range s.lots.List(tx, func(l Lot) bool { return l.ProductID == productID }) {
		b.lots[l.ID] = l
	}
	for _, r := range s.results.List(tx, func(r Result) bool { return r.VoidedBy == "" }) {
		if _, ok := b.lots[r.LotID]; !ok {
			continue
		}
		if b.results[r.LotID] == nil {
			b.results[r.LotID] = map[int64][]Result{}
		}
		b.results[r.LotID][r.TestID] = append(b.results[r.LotID][r.TestID], r)
	}
	return b
}

// Assessed is one specification line judged for a lot.
type Assessed struct {
	Line    Line
	Test    Test
	Results []Result
	Outcome Outcome
	From    Lot // the other lot that was tested, for a periodic test
}

// Missing, Failed and Conforms are used by the pages.
func (a Assessed) Missing() bool  { return a.Outcome.State == StateMissing }
func (a Assessed) Failed() bool   { return a.Outcome.State == StateFail }
func (a Assessed) Conforms() bool { return a.Outcome.State == StateOK }

// assess judges a lot against lines. A periodic test may use the latest result
// of another lot of the product that was tested at most PeriodicDays before or
// after the day the lot was made.
func (b *book) assess(lot Lot, lines []Line) []Assessed {
	out := make([]Assessed, 0, len(lines))
	for _, l := range lines {
		a := Assessed{Line: l, Test: b.tests[l.TestID], Results: b.results[lot.ID][l.TestID]}
		if len(a.Results) == 0 && l.PeriodicDays > 0 {
			var latest time.Time
			for id, other := range b.lots {
				for _, r := range b.results[id][l.TestID] {
					gap := lot.Made.Sub(r.TestedAt).Abs()
					newer := r.TestedAt.After(latest) || (r.TestedAt.Equal(latest) && id > a.From.ID)
					if gap <= time.Duration(l.PeriodicDays)*24*time.Hour && newer {
						latest, a.From = r.TestedAt, other
					}
				}
			}
			if a.From.ID != 0 {
				a.Results = b.results[a.From.ID][l.TestID]
			}
		}
		raws := make([]string, len(a.Results))
		for i, r := range a.Results {
			raws[i] = r.Raw
		}
		a.Outcome = judge(l, a.Test.Kind, raws, b.rule)
		out = append(out, a)
	}
	return out
}

// Tally counts the states of assessed lines.
type Tally struct{ OK, Failed, Missing int }

func tally(list []Assessed) (t Tally) {
	for _, a := range list {
		switch a.Outcome.State {
		case StateOK:
			t.OK++
		case StateFail:
			t.Failed++
		default:
			t.Missing++
		}
	}
	return t
}

// Total is the number of tests.
func (t Tally) Total() int { return t.OK + t.Failed + t.Missing }

// LotRow is a lot in a list.
type LotRow struct {
	Lot     Lot
	Product Product
	Tally   Tally
	NoSpec  bool
	Expired bool
}

func (s *Service) lotRows(tx *store.Tx, keep func(Lot) bool) []LotRow {
	books := map[int64]*book{}
	lines := map[int64][]Line{}
	var out []LotRow
	list := s.lots.List(tx, keep)
	for i := len(list) - 1; i >= 0; i-- {
		l := list[i]
		if books[l.ProductID] == nil {
			books[l.ProductID] = s.loadBook(tx, l.ProductID)
			if spec, ok := s.current(tx, l.ProductID, 0); ok {
				lines[l.ProductID] = s.linesOf(tx, spec.ID)
			}
		}
		row := LotRow{Lot: l, NoSpec: lines[l.ProductID] == nil, Expired: l.Expired(time.Now())}
		row.Product, _ = s.products.Get(tx, l.ProductID)
		row.Tally = tally(books[l.ProductID].assess(l, lines[l.ProductID]))
		out = append(out, row)
	}
	return out
}

// Lots lists lots, newest first.
func (s *Service) Lots(search, status string) (out []LotRow, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		names := map[int64]string{}
		for _, p := range s.products.List(tx, nil) {
			names[p.ID] = p.Label()
		}
		out = s.lotRows(tx, func(l Lot) bool {
			return (status == "" || l.Status == status) && contains(l.Number+" "+names[l.ProductID], search)
		})
		return nil
	})
	return out, err
}

func (s *Service) checkLot(tx *store.Tx, l *Lot) (Product, error) {
	p, err := s.products.Get(tx, l.ProductID)
	if err != nil || !p.Active {
		return p, fault.Invalid("product", "Choose an active product.")
	}
	if _, dup := s.lots.First(tx, func(x Lot) bool { return x.ID != l.ID && x.ProductID == l.ProductID && same(x.Number, l.Number) }); dup {
		return p, fault.Invalid("number", "Lot %s of %s already exists.", l.Number, p.Code)
	}
	if l.Made.After(time.Now()) {
		return p, fault.Invalid("made", "The manufacturing date is in the future.")
	}
	if l.Expires.IsZero() && p.LifeMonths > 0 {
		l.Expires = AddMonths(l.Made, int(p.LifeMonths)).UTC()
	}
	if !l.Expires.IsZero() && !l.Expires.After(l.Made) {
		return p, fault.Invalid("expires", "The %s must be after the manufacturing date.", strings.ToLower(p.LifeLabel()))
	}
	return p, nil
}

// SaveLot registers a lot when l.ID is zero and changes it otherwise.
func (s *Service) SaveLot(a Actor, l Lot) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		action := "registered"
		if l.ID != 0 {
			old, err := s.openLot(tx, l.ID)
			if err != nil {
				return err
			}
			l.ProductID, action = old.ProductID, "changed"
			old.Number, old.Made, old.Expires, old.Quantity = l.Number, l.Made, l.Expires, l.Quantity
			l = old
		}
		p, err := s.checkLot(tx, &l)
		if err != nil {
			return err
		}
		if l.ID == 0 {
			l.Status, l.RegisterBy = LotTesting, a.Name
			err = s.lots.Insert(tx, &l)
		} else {
			err = s.lots.Update(tx, &l)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, action, "lot", l.ID, p.Code+" lot "+l.Number+", made "+l.Made.Local().Format("2006-01-02"))
	})
	return l.ID, err
}

func (s *Service) openLot(tx *store.Tx, id int64) (Lot, error) {
	l, err := s.lots.Get(tx, id)
	if err == nil && l.Status != LotTesting {
		err = fault.Invalid("", "Lot %s is %s. An approver must reopen it before anything changes.", l.Number, l.Status)
	}
	return l, err
}

// NewResult is one result to record. LotID and TestID are used when set,
// otherwise the names are looked up.
type NewResult struct {
	LotID, TestID      int64
	Product, Lot, Test string
	Raw                string
	TestedAt           time.Time
	Source             string
}

// clean checks one result and returns it in the stored form.
func clean(t Test, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if t.Kind == KindCheck {
		switch v := strings.ToLower(raw); v {
		case ResultPass, "conforms", "ok":
			return ResultPass, nil
		case ResultFail:
			return ResultFail, nil
		}
		return "", fault.Invalid("", "%s: write pass or fail.", t.Code)
	}
	sign, number := splitReading(raw)
	if _, ok := parseDecimal(number); !ok {
		return "", fault.Invalid("", "%s: \"%s\" is not a number. Use a decimal point, and < or > in front if needed.", t.Code, raw)
	}
	if sign != "" {
		return sign + " " + number, nil
	}
	return number, nil
}

// AddResults records results. All of them are saved, or none.
func (s *Service) AddResults(a Actor, list []NewResult) error {
	if len(list) == 0 {
		return fault.Invalid("", "Enter at least one result.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		tests, products := map[string]Test{}, map[string]Product{}
		for _, t := range s.tests.List(tx, nil) {
			tests[strings.ToLower(t.Code)] = t
			tests[fmt.Sprint("#", t.ID)] = t
		}
		for _, p := range s.products.List(tx, nil) {
			products[strings.ToLower(p.Code)] = p
		}
		count := map[int64]int{}
		for i, n := range list {
			at := ""
			if n.LotID == 0 {
				at = fmt.Sprintf("Row %d: ", i+1)
			}
			key := strings.ToLower(strings.TrimSpace(n.Test))
			if n.TestID != 0 {
				key = fmt.Sprint("#", n.TestID)
			}
			t, ok := tests[key]
			if !ok {
				return fault.Invalid("", "%sthere is no test %q.", at, n.Test)
			}
			if n.LotID == 0 {
				p, ok := products[strings.ToLower(strings.TrimSpace(n.Product))]
				if !ok {
					return fault.Invalid("", "%sthere is no product %q.", at, n.Product)
				}
				l, ok := s.lots.First(tx, func(l Lot) bool { return l.ProductID == p.ID && same(l.Number, n.Lot) })
				if !ok {
					return fault.Invalid("", "%sthere is no lot %q of %s.", at, n.Lot, p.Code)
				}
				n.LotID = l.ID
			}
			lot, err := s.openLot(tx, n.LotID)
			if err != nil {
				return err
			}
			raw, err := clean(t, n.Raw)
			if err != nil {
				return fault.Invalid("", "%s%s", at, err.Error())
			}
			if n.TestedAt.IsZero() {
				n.TestedAt = time.Now()
			}
			if n.TestedAt.After(time.Now().Add(5 * time.Minute)) {
				return fault.Invalid("", "%s%s: the test date is in the future.", at, t.Code)
			}
			if n.TestedAt.Before(lot.Made) {
				return fault.Invalid("", "%s%s: the test date is before lot %s was made.", at, t.Code, lot.Number)
			}
			r := Result{LotID: n.LotID, TestID: t.ID, Raw: raw, TestedAt: n.TestedAt.UTC(), By: a.Name, Source: n.Source}
			if err := s.results.Insert(tx, &r); err != nil {
				return err
			}
			count[n.LotID]++
		}
		ids := make([]int64, 0, len(count))
		for id := range count {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			if err := s.log.Add(tx, a.Name, "recorded results", "lot", id, fmt.Sprintf("%d recorded, %s", count[id], list[0].Source)); err != nil {
				return err
			}
		}
		return nil
	})
}

// Correct voids a result and, when raw is not empty, records the right value.
// A failing result can only be voided by an approver who did not record it, so
// that nobody makes a failure of their own disappear.
func (s *Service) Correct(a Actor, id int64, raw, reason string) (lotID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		r, err := s.results.Get(tx, id)
		if err != nil {
			return err
		}
		lotID = r.LotID
		if r.VoidedBy != "" {
			return fault.Invalid("", "This result is already void.")
		}
		lot, err := s.openLot(tx, r.LotID)
		if err != nil {
			return err
		}
		t, err := s.tests.Get(tx, r.TestID)
		if err != nil {
			return err
		}
		if s.failing(tx, lot, r) && (!a.Approver || r.By == a.Name) {
			return fault.Invalid("", "This result is out of specification. An approver who did not record it must decide, after an investigation.")
		}
		r.VoidedBy, r.VoidedAt, r.VoidReason = a.Name, time.Now().UTC(), reason
		if err := s.results.Update(tx, &r); err != nil {
			return err
		}
		detail := t.Code + ": " + r.Raw + " is void"
		if raw != "" {
			value, err := clean(t, raw)
			if err != nil {
				return err
			}
			n := Result{LotID: r.LotID, TestID: r.TestID, Raw: value, TestedAt: r.TestedAt, By: a.Name, Source: "correction", Corrects: r.ID}
			if err := s.results.Insert(tx, &n); err != nil {
				return err
			}
			detail += ", now " + value
		}
		// Certificates of other lots may rest on this result as a periodic test.
		if err := s.flag(tx, a, t.Code+" result "+r.Raw+" of lot "+lot.Number+" was voided: "+reason, func(c Certificate) bool {
			for _, used := range c.ResultIDs {
				if used == id {
					return true
				}
			}
			return false
		}); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "corrected result", "lot", r.LotID, detail+". "+reason)
	})
	return lotID, err
}

// failing reports whether a single result breaks a released limit.
func (s *Service) failing(tx *store.Tx, lot Lot, r Result) bool {
	t, err := s.tests.Get(tx, r.TestID)
	if err != nil {
		return false
	}
	rule := s.rules(tx).Rounding
	for _, spec := range s.specs.List(tx, func(x Spec) bool { return x.ProductID == lot.ProductID && x.Status == SpecReleased }) {
		for _, l := range s.linesOf(tx, spec.ID) {
			if l.TestID == r.TestID && judge(l, t.Kind, []string{r.Raw}, rule).State == StateFail {
				return true
			}
		}
	}
	return false
}

// DecideLot releases or rejects a lot against the standard specification.
// Failures need a written justification; missing results cannot be justified.
func (s *Service) DecideLot(a Actor, id int64, release bool, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		l, err := s.openLot(tx, id)
		if err != nil {
			return err
		}
		l.Status = LotRejected
		if release {
			spec, ok := s.current(tx, l.ProductID, 0)
			if !ok {
				return fault.Invalid("", "The product has no released standard specification.")
			}
			b := s.loadBook(tx, l.ProductID)
			t := tally(b.assess(l, s.linesOf(tx, spec.ID)))
			switch {
			case t.Missing > 0:
				return fault.Invalid("", "%s no result yet.", countTests(t.Missing, "has", "have"))
			case l.Expired(time.Now()):
				return fault.Invalid("", "The lot has expired.")
			case t.Failed > 0 && note == "":
				return fault.Invalid("", "%s. Reject the lot, or write the number of the approved deviation.", countTests(t.Failed, "fails", "fail"))
			}
			if s.rules(tx).SecondPerson {
				for _, list := range b.results[id] {
					for _, r := range list {
						if r.By == a.Name {
							return fault.Invalid("", "You recorded results of this lot. Another approver must release it.")
						}
					}
				}
			}
			l.Status = LotReleased
		} else if note == "" {
			return fault.Invalid("", "Write why the lot is rejected.")
		}
		l.DecidedBy, l.DecidedAt, l.Decision = a.Name, time.Now().UTC(), note
		if err := s.lots.Update(tx, &l); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, l.Status, "lot", id, note)
	})
}

func countTests(n int, one, many string) string {
	if n == 1 {
		return "1 test " + one
	}
	return fmt.Sprintf("%d tests %s", n, many)
}

// ReopenLot takes back the decision. Certificates of the lot stay valid but
// are marked for review.
func (s *Service) ReopenLot(a Actor, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		l, err := s.lots.Get(tx, id)
		if err != nil {
			return err
		}
		if l.Status == LotTesting {
			return fault.Invalid("", "Lot %s is already open.", l.Number)
		}
		l.Status, l.DecidedBy, l.DecidedAt, l.Decision = LotTesting, "", time.Time{}, ""
		if err := s.lots.Update(tx, &l); err != nil {
			return err
		}
		if err := s.flag(tx, a, "Lot "+l.Number+" was reopened: "+reason, func(c Certificate) bool { return c.LotID == id }); err != nil {
			return err
		}
		return s.log.Add(tx, a.Name, "reopened", "lot", id, reason)
	})
}

// flag marks valid certificates for review.
func (s *Service) flag(tx *store.Tx, a Actor, text string, hit func(Certificate) bool) error {
	for _, c := range s.certs.List(tx, func(c Certificate) bool { return c.Status == CertIssued && hit(c) }) {
		c.Review = strings.TrimSpace(c.Review + " " + text)
		if err := s.certs.Update(tx, &c); err != nil {
			return err
		}
		if err := s.log.Add(tx, a.Name, "marked for review", "certificate", c.ID, text); err != nil {
			return err
		}
	}
	return nil
}

// TestRow is one test on the lot page.
type TestRow struct {
	Test     Test
	Standard Assessed // Line.ID is zero when the test is not in the standard specification
	All      []Result // with voided results
}

// Match is the judgement of a lot for one specification.
type Match struct {
	Spec     Spec
	Customer Customer
	Rows     []Assessed
	Tally    Tally
}

// LotView is everything shown on a lot page.
type LotView struct {
	LotRow
	Spec    Spec
	Tests   []TestRow
	Matches []Match // customer specifications
	Certs   []CertRow
	History []audit.Entry
}

// LotDetail loads a lot page.
func (s *Service) LotDetail(id int64) (v LotView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		lot, err := s.lots.Get(tx, id)
		if err != nil {
			return err
		}
		v.LotRow = s.lotRows(tx, func(l Lot) bool { return l.ID == id })[0]
		b := s.loadBook(tx, lot.ProductID)
		all := map[int64][]Result{}
		for _, r := range s.results.List(tx, func(r Result) bool { return r.LotID == id }) {
			all[r.TestID] = append(all[r.TestID], r)
		}
		seen := map[int64]bool{}
		add := func(testID int64, a Assessed) {
			if !seen[testID] {
				seen[testID] = true
				v.Tests = append(v.Tests, TestRow{Test: b.tests[testID], Standard: a, All: all[testID]})
			}
		}
		if spec, ok := s.current(tx, lot.ProductID, 0); ok {
			v.Spec = spec
			for _, a := range b.assess(lot, s.linesOf(tx, spec.ID)) {
				add(a.Test.ID, a)
			}
		}
		for _, spec := range s.specs.List(tx, func(x Spec) bool {
			return x.ProductID == lot.ProductID && x.CustomerID != 0 && x.Status == SpecReleased
		}) {
			m := Match{Spec: spec, Rows: b.assess(lot, s.linesOf(tx, spec.ID))}
			m.Customer, _ = s.customers.Get(tx, spec.CustomerID)
			m.Tally = tally(m.Rows)
			v.Matches = append(v.Matches, m)
			for _, a := range m.Rows {
				add(a.Test.ID, Assessed{})
			}
		}
		rest := make([]int64, 0, len(all))
		for testID := range all {
			rest = append(rest, testID)
		}
		sort.Slice(rest, func(i, j int) bool { return rest[i] < rest[j] })
		for _, testID := range rest {
			add(testID, Assessed{})
		}
		v.Certs = s.certRows(tx, func(c Certificate) bool { return c.LotID == id })
		v.History = s.log.For(tx, "lot", id)
		return nil
	})
	return v, err
}

// LotByNumber finds a lot by product code and lot number.
func (s *Service) LotByNumber(product, number string) (id int64, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		p, ok := s.products.First(tx, func(p Product) bool { return same(p.Code, product) })
		if !ok {
			return store.ErrNotFound
		}
		l, ok := s.lots.First(tx, func(l Lot) bool { return l.ProductID == p.ID && same(l.Number, number) })
		if !ok {
			return store.ErrNotFound
		}
		id = l.ID
		return nil
	})
	return id, err
}

// Fit is a lot checked for a planned delivery to a customer.
type Fit struct {
	Lot      Lot
	DaysLeft int64
	Problems []string
}

// FindLots checks all released lots of a product for a customer. Fitting lots
// come first, oldest expiry first.
func (s *Service) FindLots(productID, customerID int64, ship time.Time) (spec Spec, out []Fit, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		var ok bool
		if spec, ok = s.applicable(tx, productID, customerID); !ok {
			return fault.Invalid("product", "This product has no released specification.")
		}
		customer, err := s.customers.Get(tx, customerID)
		if err != nil {
			return fault.Invalid("customer", "Choose a customer.")
		}
		b, lines := s.loadBook(tx, productID), s.linesOf(tx, spec.ID)
		for _, l := range b.lots {
			if l.Status != LotReleased {
				continue
			}
			f := Fit{Lot: l, DaysLeft: l.DaysLeft(ship)}
			for _, a := range b.assess(l, lines) {
				if a.Failed() {
					f.Problems = append(f.Problems, a.Test.Name+": "+a.Outcome.Reason)
				} else if a.Missing() {
					f.Problems = append(f.Problems, a.Test.Name+": no result")
				}
			}
			if why := lifeProblem(l, customer, ship); why != "" {
				f.Problems = append(f.Problems, why)
			}
			out = append(out, f)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (len(a.Problems) == 0) != (len(b.Problems) == 0) {
			return len(a.Problems) == 0
		}
		if !a.Lot.Expires.Equal(b.Lot.Expires) {
			return a.Lot.Expires.Before(b.Lot.Expires)
		}
		return a.Lot.ID < b.Lot.ID
	})
	return spec, out, err
}

func lifeProblem(l Lot, c Customer, ship time.Time) string {
	if l.Expires.IsZero() {
		return ""
	}
	left := l.DaysLeft(ship)
	if left < 0 {
		return "The lot is past its date on the shipping day."
	}
	if left < c.MinLife {
		return fmt.Sprintf("%d days of life left on the shipping day, %s asks for %d.", left, c.Name, c.MinLife)
	}
	return ""
}
