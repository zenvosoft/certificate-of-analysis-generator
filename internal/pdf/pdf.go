// Package pdf writes simple PDF files with text, lines and grey boxes. It uses
// the Helvetica fonts that every PDF reader has, so nothing is embedded and
// only characters of the Windows-1252 code page can be printed.
package pdf

import (
	"bytes"
	"fmt"
	"strings"
)

// Page sizes in points (1/72 inch).
var (
	A4     = [2]float64{595.28, 841.89}
	Letter = [2]float64{612, 792}
)

// Doc is a document under construction. Positions are measured in points from
// the top left corner.
type Doc struct {
	W, H  float64
	Title string
	pages []*bytes.Buffer
}

// New starts a document without pages.
func New(size [2]float64, title string) *Doc { return &Doc{W: size[0], H: size[1], Title: title} }

// AddPage starts a new page.
func (d *Doc) AddPage() { d.pages = append(d.pages, &bytes.Buffer{}) }

// Pages is the number of pages so far.
func (d *Doc) Pages() int { return len(d.pages) }

// Select continues on an earlier page, counted from 0.
func (d *Doc) Select(page int) *Page { return &Page{d: d, b: d.pages[page]} }

// Page draws on one page.
type Page struct {
	d *Doc
	b *bytes.Buffer
}

// Text prints one line with its baseline at y.
func (p *Page) Text(x, y, size float64, bold bool, text string) {
	font := "F1"
	if bold {
		font = "F2"
	}
	fmt.Fprintf(p.b, "BT /%s %.2f Tf %.2f %.2f Td (%s) Tj ET\n", font, size, x, p.d.H-y, escape(encode(text)))
}

// Right prints one line that ends at x.
func (p *Page) Right(x, y, size float64, bold bool, text string) {
	p.Text(x-Width(text, size, bold), y, size, bold, text)
}

// Line draws a straight line.
func (p *Page) Line(x1, y1, x2, y2, width float64) {
	fmt.Fprintf(p.b, "%.2f w %.2f %.2f m %.2f %.2f l S\n", width, x1, p.d.H-y1, x2, p.d.H-y2)
}

// Box fills a rectangle with grey: 0 is black, 1 is white.
func (p *Page) Box(x, y, w, h, grey float64) {
	fmt.Fprintf(p.b, "q %.2f g %.2f %.2f %.2f %.2f re f Q\n", grey, x, p.d.H-y-h, w, h)
}

// Bytes finishes the file.
func (d *Doc) Bytes() []byte {
	var out bytes.Buffer
	var offsets []int
	object := func(body string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	object("<< /Type /Catalog /Pages 2 0 R >>")
	kids := make([]string, len(d.pages))
	for i := range d.pages {
		kids[i] = fmt.Sprintf("%d 0 R", 6+2*i)
	}
	object(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(d.pages)))
	object("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	object("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	object(fmt.Sprintf("<< /Title (%s) >>", escape(encode(d.Title))))
	for i, p := range d.pages {
		object(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>", d.W, d.H, 7+2*i))
		object(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", p.Len(), p.String()))
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)
	return out.Bytes()
}

func escape(s []byte) string {
	return strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`, "\r", " ", "\n", " ").Replace(string(s))
}

// high maps the characters that Windows-1252 keeps in 0x80 to 0x9f.
var high = map[rune]byte{'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87, 'ˆ': 0x88, '‰': 0x89, 'Š': 0x8a, '‹': 0x8b, 'Œ': 0x8c,
	'Ž': 0x8e, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97, '˜': 0x98, '™': 0x99, 'š': 0x9a, '›': 0x9b, 'œ': 0x9c, 'ž': 0x9e, 'Ÿ': 0x9f}

// alike are characters of laboratory texts with an equal meaning in the code page.
var alike = strings.NewReplacer("≤", "<=", "≥", ">=", "μ", "µ", "−", "-", "₀", "0", "₁", "1", "₂", "2", "₃", "3", "₄", "4", "₅", "5", "₆", "6", "₇", "7", "₈", "8", "₉", "9", "\u202f", " ", "\u2009", " ")

func encode(s string) []byte {
	var out []byte
	for _, r := range alike.Replace(s) {
		switch b, ok := high[r]; {
		case ok:
			out = append(out, b)
		case r == '\n' || r == '\t':
			out = append(out, ' ')
		case r >= 0x20 && r < 0x7f || r >= 0xa0 && r <= 0xff:
			out = append(out, byte(r))
		default:
			out = append(out, '?')
		}
	}
	return out
}

// Unprintable returns the characters of a text that the fonts do not have.
func Unprintable(s string) string {
	var out []rune
	for _, r := range alike.Replace(s) {
		_, ok := high[r]
		if !ok && r != '\n' && r != '\r' && r != '\t' && (r < 0x20 || r >= 0x7f && r < 0xa0 || r > 0xff) && !strings.ContainsRune(string(out), r) {
			out = append(out, r)
		}
	}
	return string(out)
}

// Character widths of code 32 to 126 in 1/1000 of the font size.
var regular = [95]int{278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278, 556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556, 1015,
	667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556, 333,
	556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556, 556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584}

var boldface = [95]int{278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278, 556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611, 975,
	722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556, 333,
	556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611, 611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584}

// Width measures a text. Accented letters count like an average letter, which
// is close enough to wrap lines.
func Width(text string, size float64, bold bool) float64 {
	table := &regular
	if bold {
		table = &boldface
	}
	total := 0
	for _, c := range encode(text) {
		switch {
		case c >= 32 && c <= 126:
			total += table[c-32]
		case c == 0xb0:
			total += 400
		case c >= 0xc0 && c < 0xe0:
			total += 722
		default:
			total += 584
		}
	}
	return float64(total) * size / 1000
}

// Wrap breaks a text into lines that fit. A word that is too long is cut.
func Wrap(text string, width, size float64, bold bool) []string {
	var out []string
	for _, paragraph := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		line := ""
		for _, word := range strings.Fields(paragraph) {
			for Width(word, size, bold) > width && len([]rune(word)) > 1 {
				runes, cut := []rune(word), 1
				for cut < len(runes) && Width(string(runes[:cut+1]), size, bold) <= width {
					cut++
				}
				if line != "" {
					out, line = append(out, line), ""
				}
				out, word = append(out, string(runes[:cut])), string(runes[cut:])
			}
			switch {
			case line == "":
				line = word
			case Width(line+" "+word, size, bold) <= width:
				line += " " + word
			default:
				out, line = append(out, line), word
			}
		}
		out = append(out, line)
	}
	return out
}
