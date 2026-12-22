// Package domain holds products, specifications, lots, results and the
// certificates issued from them.
package domain

import (
	"fmt"
	"strings"
	"time"

	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/store"
)

// Actor is the person or system doing something.
type Actor struct {
	Name     string // user name, kept in the audit trail
	FullName string // printed on certificates
	Approver bool
}

// Settings hold the issuer data printed on certificates. There is one record.
type Settings struct {
	store.Meta
	Organisation string `json:"organisation"`
	Address      string `json:"address"`
	Laboratory   string `json:"laboratory"`
	Prefix       string `json:"prefix"`
	Statement    string `json:"statement"`
	Footer       string `json:"footer"`
	VerifyURL    string `json:"verify_url"`
	Paper        string `json:"paper"` // a4 or letter
	Rounding     string `json:"rounding"`
	SecondPerson bool   `json:"second_person"`
}

func defaults() Settings {
	return Settings{Prefix: "COA", Paper: "a4", Rounding: RoundHalfUp, SecondPerson: true,
		Statement: "The lot named above was tested as shown. The results apply to the tested lot."}
}

// Kinds of tests.
const (
	KindNumber = "number"
	KindCheck  = "check"
)

// Results of a test of kind check.
const (
	ResultPass = "pass"
	ResultFail = "fail"
)

// Test is a property the laboratory can determine.
type Test struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Method string `json:"method"`
	Unit   string `json:"unit"`
	Kind   string `json:"kind"`
	Active bool   `json:"active"`
}

// Label names the test in lists.
func (t Test) Label() string { return t.Code + " " + t.Name }

// Product is something that is made in lots.
type Product struct {
	store.Meta
	Code       string `json:"code"`
	Name       string `json:"name"`
	Identity   string `json:"identity"` // CAS number, grade or similar
	Storage    string `json:"storage"`
	Unit       string `json:"unit"`
	LifeMonths int64  `json:"life_months"`
	LifeWord   string `json:"life_word"` // expiry or retest
	Active     bool   `json:"active"`
}

// Label names the product in lists.
func (p Product) Label() string { return p.Code + " " + p.Name }

// LifeLabel is the wording of the end of shelf life.
func (p Product) LifeLabel() string {
	if p.LifeWord == "retest" {
		return "Retest date"
	}
	return "Expiry date"
}

// Customer receives certificates.
type Customer struct {
	store.Meta
	Code    string `json:"code"`
	Name    string `json:"name"`
	Address string `json:"address"`
	MinLife int64  `json:"min_life"` // days of life left that the customer demands
	Notes   string `json:"notes"`
	Active  bool   `json:"active"`
}

// Label names the customer in lists.
func (c Customer) Label() string { return c.Code + " " + c.Name }

// Specification states.
const (
	SpecDraft      = "draft"
	SpecReleased   = "released"
	SpecSuperseded = "superseded"
)

// Spec is one version of the limits of a product, either the standard one or
// one agreed with a customer.
type Spec struct {
	store.Meta
	ProductID    int64     `json:"product_id"`
	CustomerID   int64     `json:"customer_id"` // 0 = standard
	Number       int       `json:"number"`      // version
	Reference    string    `json:"reference"`
	CustomerItem string    `json:"customer_item"`
	Status       string    `json:"status"`
	ReleasedBy   string    `json:"released_by"`
	ReleasedAt   time.Time `json:"released_at"`
}

// Title is the reference and version printed on the certificate.
func (s Spec) Title() string {
	if s.Reference == "" {
		return fmt.Sprintf("version %d", s.Number)
	}
	return fmt.Sprintf("%s version %d", s.Reference, s.Number)
}

// Line is one test with its limits.
type Line struct {
	store.Meta
	SpecID       int64  `json:"spec_id"`
	TestID       int64  `json:"test_id"`
	Position     int64  `json:"position"`
	Min          string `json:"min"`
	Max          string `json:"max"`
	Decimals     int    `json:"decimals"`
	Requirement  string `json:"requirement"`
	Printed      bool   `json:"printed"`
	PeriodicDays int64  `json:"periodic_days"` // 0 = every lot
}

// Limits prints the acceptance criterion.
func (l Line) Limits() string {
	switch {
	case l.Requirement != "":
		return l.Requirement
	case l.Min != "" && l.Max != "":
		return l.Min + " to " + l.Max
	case l.Min != "":
		return "min. " + l.Min
	case l.Max != "":
		return "max. " + l.Max
	}
	return "Report result"
}

// Lot states.
const (
	LotTesting  = "testing"
	LotReleased = "released"
	LotRejected = "rejected"
)

// Lot is one batch of a product.
type Lot struct {
	store.Meta
	ProductID  int64     `json:"product_id"`
	Number     string    `json:"number"`
	Made       time.Time `json:"made"`
	Expires    time.Time `json:"expires"`
	Quantity   float64   `json:"quantity"`
	Status     string    `json:"status"`
	DecidedBy  string    `json:"decided_by"`
	DecidedAt  time.Time `json:"decided_at"`
	Decision   string    `json:"decision"`
	RegisterBy string    `json:"register_by"`
}

// Expired reports whether the life of the lot has ended. The last day counts
// as still valid.
func (l Lot) Expired(now time.Time) bool {
	return !l.Expires.IsZero() && !now.Before(l.Expires.Local().AddDate(0, 0, 1))
}

// DaysLeft counts full days from a date to the end of life.
func (l Lot) DaysLeft(from time.Time) int64 {
	f, e := from.Local(), l.Expires.Local()
	a := time.Date(f.Year(), f.Month(), f.Day(), 0, 0, 0, 0, time.UTC)
	b := time.Date(e.Year(), e.Month(), e.Day(), 0, 0, 0, 0, time.UTC)
	return int64(b.Sub(a).Hours() / 24)
}

// Result is one determination. It is never changed: a correction voids it and
// adds a new one.
type Result struct {
	store.Meta
	LotID      int64     `json:"lot_id"`
	TestID     int64     `json:"test_id"`
	Raw        string    `json:"raw"` // "98.52", "< 0.05", "pass" or "fail"
	TestedAt   time.Time `json:"tested_at"`
	By         string    `json:"by"`
	Source     string    `json:"source"`
	Corrects   int64     `json:"corrects"`
	VoidedBy   string    `json:"voided_by"`
	VoidedAt   time.Time `json:"voided_at"`
	VoidReason string    `json:"void_reason"`
}

// Certificate states.
const (
	CertDraft     = "draft"
	CertIssued    = "issued"
	CertReplaced  = "replaced"
	CertWithdrawn = "withdrawn"
)

// CertStates lists the states with their wording.
var CertStates = [][2]string{{CertDraft, "Draft"}, {CertIssued, "Valid"}, {CertReplaced, "Replaced"}, {CertWithdrawn, "Withdrawn"}}

// Certificate is a certificate of analysis for one delivery of one lot.
type Certificate struct {
	store.Meta
	Year         int       `json:"year"`
	Seq          int       `json:"seq"`
	Revision     int       `json:"revision"`
	Prefix       string    `json:"prefix"`
	LotID        int64     `json:"lot_id"`
	CustomerID   int64     `json:"customer_id"`
	OrderNo      string    `json:"order_no"`
	DeliveryNo   string    `json:"delivery_no"`
	CustomerItem string    `json:"customer_item"`
	Quantity     float64   `json:"quantity"`
	ShipDate     time.Time `json:"ship_date"`
	Note         string    `json:"note"`
	Status       string    `json:"status"`
	PreparedBy   string    `json:"prepared_by"`
	DeviationRef string    `json:"deviation_ref"`
	Deviation    string    `json:"deviation"`
	DeviationBy  string    `json:"deviation_by"`
	IssuedBy     string    `json:"issued_by"`
	IssuedAt     time.Time `json:"issued_at"`
	Reason       string    `json:"reason"` // why this revision exists
	Replaces     int64     `json:"replaces"`
	EndedBy      string    `json:"ended_by"`
	EndedAt      time.Time `json:"ended_at"`
	EndReason    string    `json:"end_reason"`
	Review       string    `json:"review"` // what changed after issue; empty = nothing
	ResultIDs    []int64   `json:"result_ids"`
	Code         string    `json:"code"` // verification code
	Doc          Document  `json:"doc"`  // frozen at issue
}

// Number is the printed certificate number.
func (c Certificate) Number() string {
	if c.Seq == 0 {
		return fmt.Sprintf("Draft %d", c.ID)
	}
	n := fmt.Sprintf("%s-%d-%04d", c.Prefix, c.Year, c.Seq)
	if c.Revision > 0 {
		n += fmt.Sprintf("-R%d", c.Revision)
	}
	return n
}

// StatusText is the wording shown to people.
func (c Certificate) StatusText() string {
	for _, s := range CertStates {
		if s[0] == c.Status {
			return s[1]
		}
	}
	return c.Status
}

// Document is the content of a certificate. It is copied at issue, so that
// later changes of master data never change a certificate that was sent.
type Document struct {
	Organisation string    `json:"organisation"`
	Address      string    `json:"address"`
	Laboratory   string    `json:"laboratory"`
	Paper        string    `json:"paper"`
	Product      string    `json:"product"`
	ProductCode  string    `json:"product_code"`
	Identity     string    `json:"identity"`
	Storage      string    `json:"storage"`
	Lot          string    `json:"lot"`
	Made         time.Time `json:"made"`
	Expires      time.Time `json:"expires"`
	LifeLabel    string    `json:"life_label"`
	Quantity     string    `json:"quantity"`
	Customer     string    `json:"customer"`
	CustomerAddr string    `json:"customer_address"`
	CustomerItem string    `json:"customer_item"`
	OrderNo      string    `json:"order_no"`
	DeliveryNo   string    `json:"delivery_no"`
	Spec         string    `json:"specification"`
	Lines        []DocLine `json:"lines"`
	Notes        []string  `json:"notes"`
	Statement    string    `json:"statement"`
	Footer       string    `json:"footer"`
	VerifyURL    string    `json:"verify_url"`
	ApprovedBy   string    `json:"approved_by"`
}

// DocLine is one row of the result table.
type DocLine struct {
	Test    string `json:"test"`
	Method  string `json:"method"`
	Unit    string `json:"unit"`
	Limits  string `json:"limits"`
	Result  string `json:"result"`
	Verdict string `json:"verdict"`
	Mark    string `json:"mark"` // footnote sign
}

func same(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

// AddMonths moves a date by whole months and stays inside the target month:
// 31 January plus one month is the last day of February.
func AddMonths(t time.Time, months int) time.Time {
	t = t.Local()
	first := time.Date(t.Year(), t.Month()+time.Month(months), 1, 0, 0, 0, 0, time.Local)
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(t.Day(), last), 0, 0, 0, 0, time.Local)
}
