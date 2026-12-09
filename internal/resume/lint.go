package resume

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/ledongthuc/pdf"

	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

// MaxPages is the page limit of the lint; one page is the target.
const MaxPages = 2

// LintResult is what an ATS would read from one output file.
type LintResult struct {
	Format   string   // "pdf" or "docx"
	Pages    int      // 0 when unknown (DOCX)
	Problems []string // empty: the file passes
	// Covered and Missing split the job's recognized terms by whether the
	// extracted text names them.
	Covered []string
	Missing []string
}

// OK reports whether the file passed.
func (r LintResult) OK() bool { return len(r.Problems) == 0 }

// PDFText extracts the text and page count of a PDF.
func PDFText(path string) (string, int, error) {
	f, r, err := pdf.Open(path)
	if err != nil {
		return "", 0, fmt.Errorf("read PDF: %w", err)
	}
	defer f.Close()
	var b strings.Builder
	for i := 1; i <= r.NumPage(); i++ {
		pg := r.Page(i)
		if pg.V.IsNull() {
			continue
		}
		text, err := pg.GetPlainText(nil)
		if err != nil {
			return "", 0, fmt.Errorf("read PDF page %d: %w", i, err)
		}
		b.WriteString(text)
		b.WriteString("\n")
	}
	return b.String(), r.NumPage(), nil
}

// PDFMeta reads the Title and Author of a PDF's Info dictionary.
func PDFMeta(path string) (title, author string, err error) {
	f, r, err := pdf.Open(path)
	if err != nil {
		return "", "", fmt.Errorf("read PDF: %w", err)
	}
	defer f.Close()
	info := r.Trailer().Key("Info")
	return info.Key("Title").Text(), info.Key("Author").Text(), nil
}

// DOCXText extracts the paragraphs of a DOCX, one per line.
func DOCXText(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("read DOCX: %w", err)
	}
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		defer rc.Close()
		return documentText(rc)
	}
	return "", errors.New("read DOCX: no word/document.xml")
}

func documentText(r io.Reader) (string, error) {
	dec := xml.NewDecoder(r)
	var b strings.Builder
	inText := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return b.String(), nil
		}
		if err != nil {
			return "", fmt.Errorf("read DOCX: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			inText = t.Name.Local == "t"
		case xml.EndElement:
			if t.Name.Local == "p" {
				b.WriteString("\n")
			}
			inText = false
		case xml.CharData:
			if inText {
				b.Write(t)
			}
		}
	}
}

// FileBase names the output files: First-Last-CV-company, ASCII only.
func FileBase(name, company string) string {
	words := strings.Fields(foldASCII(name))
	person := "CV"
	switch len(words) {
	case 0:
	case 1:
		person = words[0] + "-CV"
	default:
		person = words[0] + "-" + words[len(words)-1] + "-CV"
	}
	if slug := slugify(company); slug != "" {
		return person + "-" + slug
	}
	return person
}

var accentFold = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "é", "e", "ê", "e", "è", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ç", "c", "ñ", "n",
	"Á", "A", "À", "A", "Â", "A", "Ã", "A", "Ä", "A", "É", "E", "Ê", "E", "È", "E", "Ë", "E",
	"Í", "I", "Ì", "I", "Î", "I", "Ï", "I", "Ó", "O", "Ò", "O", "Ô", "O", "Õ", "O", "Ö", "O",
	"Ú", "U", "Ù", "U", "Û", "U", "Ü", "U", "Ç", "C", "Ñ", "N",
)

// foldASCII drops accents and keeps letters, digits and spaces.
func foldASCII(s string) string {
	s = accentFold.Replace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
		case unicode.IsSpace(r) || r == '-' || r == '.' || r == '_':
			b.WriteRune(' ')
		}
	}
	return b.String()
}

func slugify(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(foldASCII(s)), "-"))
}

// squeeze lowercases text and drops everything but letters and digits, so a
// PDF that splits or joins words still matches.
func squeeze(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Lint checks the text an ATS extracts from an output file: name, email,
// every heading in order, every role and project with its dates, the page
// count, and which of the job's terms the text names.
func Lint(d *Doc, p *profile.Profile, format, text string, pages int) LintResult {
	r := LintResult{Format: format, Pages: pages}
	hay := squeeze(text)
	need := func(what, s string) {
		if s != "" && !strings.Contains(hay, squeeze(s)) {
			r.Problems = append(r.Problems, what+" not found: "+s)
		}
	}
	need("name", d.Name)
	need("email", d.Email)

	pos := 0
	for _, h := range d.Headings() {
		i := strings.Index(hay[pos:], squeeze(h))
		if i < 0 {
			if strings.Contains(hay, squeeze(h)) {
				r.Problems = append(r.Problems, "heading out of order: "+h)
			} else {
				r.Problems = append(r.Problems, "heading not found: "+h)
			}
			continue
		}
		pos += i + len(squeeze(h))
	}
	for _, e := range append(append([]Entry(nil), d.Experience...), d.Projects...) {
		need("title", e.Title)
		need("dates of "+e.Title, d.DateRange(e.Start, e.End))
	}
	if pages > MaxPages {
		r.Problems = append(r.Problems, fmt.Sprintf("%d pages, the limit is %d", pages, MaxPages))
	}

	// The summary opens with the function and speaks like the bullets.
	if len(d.Summary) > 0 && opensWithVerb(d.Summary[0].Text) {
		r.Problems = append(r.Problems, "summary opens with a verb, not the function: "+d.Summary[0].Text)
	}
	for _, b := range d.Summary {
		if reason := summaryVoice(b.Text); reason != "" {
			r.Problems = append(r.Problems, "summary sentence with a "+reason+": "+b.Text)
		}
	}

	vocab := match.NewVocab(p)
	// Studying skills belong only in the skills section.
	var prose strings.Builder
	prose.WriteString(d.Headline + "\n")
	for _, e := range append(append([]Entry(nil), d.Experience...), d.Projects...) {
		prose.WriteString(e.Line + "\n")
	}
	for _, b := range d.allBullets() {
		prose.WriteString(b.Text + "\n")
	}
	for _, s := range p.Skills {
		if s.Evidence != profile.EvidenceStudying {
			continue
		}
		if vt, ok := vocab.ForSkill(s.Name); ok && vt.InProse(prose.String()) {
			r.Problems = append(r.Problems, "studying skill outside the skills section: "+s.Name)
		}
	}
	for _, term := range d.JobTerms {
		vt, ok := vocab.Term(term)
		// A studying skill is a gap even when the text happens to name it.
		studying := ok && vt.Skill != nil && vt.Skill.Evidence == profile.EvidenceStudying
		if ok && !studying && vt.InProse(text) {
			r.Covered = append(r.Covered, term)
		} else {
			r.Missing = append(r.Missing, term)
		}
	}
	return r
}

// LintFiles lints the PDF (when pdfPath is not empty) and the DOCX.
func LintFiles(d *Doc, p *profile.Profile, pdfPath, docxPath string) ([]LintResult, error) {
	var out []LintResult
	if pdfPath != "" {
		text, pages, err := PDFText(pdfPath)
		if err != nil {
			return nil, err
		}
		r := Lint(d, p, "pdf", text, pages)
		title, author, err := PDFMeta(pdfPath)
		if err != nil {
			return nil, err
		}
		if author != d.Name {
			r.Problems = append(r.Problems, fmt.Sprintf("metadata author %q, want %q", author, d.Name))
		}
		if title != d.Title {
			r.Problems = append(r.Problems, fmt.Sprintf("metadata title %q, want %q", title, d.Title))
		}
		out = append(out, r)
	}
	data, err := os.ReadFile(docxPath)
	if err != nil {
		return nil, err
	}
	text, err := DOCXText(data)
	if err != nil {
		return nil, err
	}
	return append(out, Lint(d, p, "docx", text, 0)), nil
}
