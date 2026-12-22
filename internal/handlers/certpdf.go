package handlers

import (
	"fmt"
	"strings"
	"time"

	"zenvosoft.com/certificate-of-analysis-generator/internal/domain"
	"zenvosoft.com/certificate-of-analysis-generator/internal/pdf"
)

const margin = 45.0

// column of the result table: share of the width.
var columns = []struct {
	title string
	share float64
}{{"Test", .23}, {"Method", .16}, {"Unit", .09}, {"Limits", .20}, {"Result", .14}, {"Assessment", .18}}

func day(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2 Jan 2006")
}

// sheet keeps the writing position while a certificate is laid out.
type sheet struct {
	*pdf.Page
	doc    *pdf.Doc
	y      float64
	header func(*sheet)
}

func (s *sheet) next() {
	s.doc.AddPage()
	s.Page = s.doc.Select(s.doc.Pages() - 1)
	s.y = margin
	s.header(s)
}

// room starts a new page if less than h points are left.
func (s *sheet) room(h float64) bool {
	if s.y+h <= s.doc.H-margin-30 {
		return false
	}
	s.next()
	return true
}

func (s *sheet) paragraph(text string, size float64, bold bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	for _, l := range pdf.Wrap(text, s.doc.W-2*margin, size, bold) {
		s.room(size * 1.35)
		s.y += size * 1.35
		s.Text(margin, s.y, size, bold, l)
	}
}

// certificatePDF lays out a certificate. It works from the frozen document
// only, so the same certificate always gives the same pages.
func certificatePDF(c domain.Certificate, d domain.Document) []byte {
	size := pdf.A4
	if d.Paper == "letter" {
		size = pdf.Letter
	}
	doc := pdf.New(size, "Certificate of analysis "+c.Number())
	right := doc.W - margin
	s := &sheet{doc: doc}
	s.header = func(s *sheet) {
		s.y += 14
		s.Text(margin, s.y, 14, true, d.Organisation)
		s.Right(right, s.y, 10, true, c.Number())
		if doc.Pages() == 1 {
			for _, l := range pdf.Wrap(d.Address, 300, 9, false) {
				s.y += 12
				s.Text(margin, s.y, 9, false, l)
			}
		}
		s.y += 8
		s.Line(margin, s.y, right, s.y, 1)
		if warning := standing(c); warning != "" {
			s.y += 18
			s.Text(margin, s.y, 12, true, warning)
		}
	}
	s.next()
	s.y += 26
	s.Text(margin, s.y, 18, true, "Certificate of analysis")
	s.y += 10

	left := [][2]string{{"Product", d.Product}, {"Product code", d.ProductCode}, {"Identity", d.Identity}, {"Lot", d.Lot}, {"Manufactured", day(d.Made)}, {d.LifeLabel, day(d.Expires)}, {"Storage", d.Storage}}
	other := [][2]string{{"Customer", d.Customer}, {"Address", d.CustomerAddr}, {"Order", d.OrderNo}, {"Delivery", d.DeliveryNo}, {"Customer item", d.CustomerItem}, {"Quantity", d.Quantity}, {"Specification", d.Spec}}
	half := (right - margin - 20) / 2
	top := s.y
	bottom := s.facts(margin, top, half, left)
	bottom = max(bottom, s.facts(margin+half+20, top, half, other))
	s.y = bottom + 14
	s.table(d.Lines)
	s.y += 8
	for _, n := range d.Notes {
		s.paragraph(n, 9, false)
	}
	s.y += 6
	s.paragraph(d.Statement, 9.5, false)

	s.room(80)
	s.y += 24
	s.Text(margin, s.y, 9, false, "Laboratory: "+d.Laboratory)
	s.y += 15
	if c.Status == domain.CertDraft {
		s.Text(margin, s.y, 10, true, "Not issued")
	} else {
		s.Text(margin, s.y, 10, true, "Released by "+d.ApprovedBy+" on "+c.IssuedAt.Local().Format("2 Jan 2006 15:04"))
		s.y += 13
		s.Text(margin, s.y, 9, false, "Released electronically, valid without a handwritten signature.")
		s.y += 15
		where := d.VerifyURL
		if where != "" {
			where = " at " + where
		}
		s.Text(margin, s.y, 9, false, "Verification code "+c.Code+where)
	}
	foot := pdf.Wrap(d.Footer, right-margin-90, 7.5, false)
	for i := 0; i < doc.Pages(); i++ {
		p := doc.Select(i)
		p.Line(margin, doc.H-margin-16, right, doc.H-margin-16, .5)
		for n, l := range foot[:min(len(foot), 3)] {
			p.Text(margin, doc.H-margin-6+float64(n)*9, 7.5, false, l)
		}
		p.Right(right, doc.H-margin-6, 7.5, false, fmt.Sprintf("Page %d of %d", i+1, doc.Pages()))
	}
	return doc.Bytes()
}

// standing warns on every page of a certificate that must not be used.
func standing(c domain.Certificate) string {
	switch c.Status {
	case domain.CertDraft:
		return "DRAFT, NOT VALID"
	case domain.CertReplaced:
		return "REPLACED ON " + strings.ToUpper(day(c.EndedAt)) + ", NO LONGER VALID"
	case domain.CertWithdrawn:
		return "WITHDRAWN ON " + strings.ToUpper(day(c.EndedAt)) + ", NOT VALID"
	}
	return ""
}

func (s *sheet) facts(x, y, width float64, rows [][2]string) float64 {
	const label = 78.0
	for _, r := range rows {
		if r[1] == "" {
			continue
		}
		y += 14
		s.Text(x, y, 9, false, r[0])
		for i, l := range pdf.Wrap(r[1], width-label, 9.5, true) {
			if i > 0 {
				y += 12
			}
			s.Text(x+label, y, 9.5, r[0] != "Address", l)
		}
	}
	return y
}

func (s *sheet) table(lines []domain.DocLine) {
	width := s.doc.W - 2*margin
	head := func() {
		s.Box(margin, s.y, width, 18, .9)
		x := margin
		for _, c := range columns {
			s.Text(x+4, s.y+12.5, 9, true, c.title)
			x += c.share * width
		}
		s.y += 18
	}
	head()
	for _, l := range lines {
		result := strings.TrimSpace(l.Result + " " + l.Mark)
		cells := make([][]string, len(columns))
		rows := 1
		fails := l.Verdict == "Does not conform"
		for i, text := range []string{l.Test, l.Method, l.Unit, l.Limits, result, l.Verdict} {
			cells[i] = pdf.Wrap(text, columns[i].share*width-8, 9, i == 4 || fails)
			rows = max(rows, len(cells[i]))
		}
		h := float64(rows)*11.5 + 7
		if s.room(h) {
			s.y += 14
			head()
		}
		x := margin
		for i, c := range columns {
			for n, t := range cells[i] {
				s.Text(x+4, s.y+12+float64(n)*11.5, 9, i == 4 || fails, t)
			}
			x += c.share * width
		}
		s.y += h
		s.Line(margin, s.y, margin+width, s.y, .4)
	}
}

// unprintable lists characters of the certificate that the PDF fonts lack.
func unprintable(d domain.Document) string {
	all := []string{d.Organisation, d.Address, d.Laboratory, d.Product, d.ProductCode, d.Identity, d.Storage, d.Lot, d.Quantity, d.Customer, d.CustomerAddr,
		d.CustomerItem, d.OrderNo, d.DeliveryNo, d.Spec, d.Statement, d.Footer, d.VerifyURL, d.ApprovedBy, strings.Join(d.Notes, " ")}
	for _, l := range d.Lines {
		all = append(all, l.Test, l.Method, l.Unit, l.Limits, l.Result)
	}
	return pdf.Unprintable(strings.Join(all, " "))
}
