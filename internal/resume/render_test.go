package resume

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func tailorExample(t *testing.T) *Doc {
	t.Helper()
	d, err := Tailor(context.Background(), exampleJob, exampleProfile(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The deterministic resume of the example profile is stable: same input,
// same HTML, byte for byte.
func TestGoldenHTML(t *testing.T) {
	html, err := RenderHTML(tailorExample(t))
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "example.html")
	if *update {
		if err := os.WriteFile(golden, html, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run go test -update once)", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), html) {
		t.Errorf("HTML differs from %s; run go test ./internal/resume -update and review the diff", golden)
	}
	again, _ := RenderHTML(tailorExample(t))
	if !bytes.Equal(html, again) {
		t.Error("two runs render different HTML")
	}
}

func TestDOCX(t *testing.T) {
	d := tailorExample(t)
	data, err := RenderDOCX(d)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		dec := xml.NewDecoder(rc)
		for {
			_, err := dec.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Errorf("%s: malformed XML: %v", f.Name, err)
				break
			}
		}
		rc.Close()
	}
	for _, want := range []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml", "word/styles.xml", "word/numbering.xml"} {
		if !names[want] {
			t.Errorf("missing part %s", want)
		}
	}
	text, err := DOCXText(data)
	if err != nil {
		t.Fatal(err)
	}
	r := Lint(d, exampleProfile(t), "docx", text, 0)
	if !r.OK() {
		t.Errorf("DOCX lint: %v\n%s", r.Problems, text)
	}
	if again, _ := RenderDOCX(d); !bytes.Equal(data, again) {
		t.Error("two runs build different DOCX files")
	}
}

func TestLintCatchesLoss(t *testing.T) {
	d := tailorExample(t)
	data, _ := RenderDOCX(d)
	text, _ := DOCXText(data)
	text = strings.Replace(text, d.Email, "", 1)
	text = strings.Replace(text, "Projects", "", 1)
	r := Lint(d, exampleProfile(t), "docx", text, 3)
	if len(r.Problems) != 3 {
		t.Errorf("want email, heading and page problems, got %v", r.Problems)
	}
}

// The PDF printed by a headless browser passes the lint. Skipped when no
// browser is installed.
func TestPDFLint(t *testing.T) {
	browser, err := FindBrowser()
	if err != nil {
		t.Skip(err)
	}
	d := tailorExample(t)
	dir := t.TempDir()
	html, err := RenderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	htmlPath := filepath.Join(dir, "resume.html")
	if err := os.WriteFile(htmlPath, html, 0o644); err != nil {
		t.Fatal(err)
	}
	pdfPath := filepath.Join(dir, "resume.pdf")
	if err := PrintPDF(context.Background(), browser, htmlPath, pdfPath); err != nil {
		t.Fatal(err)
	}
	if err := SetPDFInfo(pdfPath, d.Title, d.Name); err != nil {
		t.Fatal(err)
	}
	docx, err := RenderDOCX(d)
	if err != nil {
		t.Fatal(err)
	}
	docxPath := filepath.Join(dir, "resume.docx")
	if err := os.WriteFile(docxPath, docx, 0o644); err != nil {
		t.Fatal(err)
	}
	lints, err := LintFiles(d, exampleProfile(t), pdfPath, docxPath)
	if err != nil {
		t.Fatal(err)
	}
	text, _, _ := PDFText(pdfPath)
	r, pages := lints[0], lints[0].Pages
	if !r.OK() || pages != 1 || !lints[1].OK() {
		t.Errorf("PDF lint: pages %d, problems %v\n%s", pages, r.Problems, text)
	}
	if testing.Verbose() {
		t.Logf("pages %d covered %v missing %v\n%s", pages, r.Covered, r.Missing, text)
	}
}

// Education, languages, titles and concept skills follow the resume's
// language; technology names do not change.
func TestLanguageFields(t *testing.T) {
	p := exampleProfile(t)
	p.Projects[0].Name, p.Projects[0].NameEN = "Fila de tarefas", "Job queue"
	for _, tc := range []struct {
		lang Lang
		want []string
	}{
		{PT, []string{"Ciência da Computação", "(concluído)", "Português (nativo)", "Desenvolvedora Python", "Microsserviços", "Docker", "Fila de tarefas"}},
		{EN, []string{"Computer Science", "(completed)", "Portuguese (native)", "Python Developer", "Microservices", "Docker", "Job queue"}},
	} {
		d, err := Tailor(context.Background(), exampleJob, p, Options{Lang: tc.lang})
		if err != nil {
			t.Fatal(err)
		}
		html, err := RenderHTML(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range tc.want {
			if !strings.Contains(string(html), w) {
				t.Errorf("%s resume lacks %q", tc.lang, w)
			}
		}
	}
}
