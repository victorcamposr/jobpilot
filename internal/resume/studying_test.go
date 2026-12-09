package resume

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// A studying skill the job asks for (Kafka) stays off the resume, goes to
// report.md as a gap, and the lint never counts it as present.
func TestStudyingOffTheResume(t *testing.T) {
	p := exampleProfile(t)
	for _, lang := range []Lang{PT, EN} {
		d, err := Tailor(context.Background(), exampleJob, p, Options{Lang: lang})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(d.Studying, "Kafka") {
			t.Fatalf("studying %v, want Kafka", d.Studying)
		}
		html, err := RenderHTML(d)
		if err != nil {
			t.Fatal(err)
		}
		docx, err := RenderDOCX(d)
		if err != nil {
			t.Fatal(err)
		}
		text, err := DOCXText(docx)
		if err != nil {
			t.Fatal(err)
		}
		for _, out := range []string{string(html), text} {
			if strings.Contains(out, "Kafka") || strings.Contains(out, "Em estudo") || strings.Contains(out, "Currently learning") {
				t.Errorf("%s: the studying line is on the resume", lang)
			}
		}
		if r := Report(d, ReportInput{}); !strings.Contains(r, "left off the resume (gaps): Kafka") {
			t.Errorf("%s: report does not list Kafka as a gap", lang)
		}
		l := Lint(d, p, "pdf", text+"\nKafka", 1)
		if slices.Contains(l.Covered, "kafka") || slices.Contains(l.Covered, "Kafka") {
			t.Errorf("%s: lint counts the studying Kafka as present: %v", lang, l.Covered)
		}
	}
}
