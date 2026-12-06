package resume

import (
	"fmt"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/source"
)

// ReportInput is what the report needs besides the doc.
type ReportInput struct {
	JobID int64
	Job   source.Job
	Score int
	Model string // LLM model, empty in deterministic mode
	Files []string
	Lints []LintResult
	// Err is set when a step after tailoring failed (the PDF print).
	Err error
}

// Report renders report.md: what was tailored, which of the job's terms the
// resume covers, the gaps, every refused sentence and the lint verdict.
func Report(d *Doc, in ReportInput) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	w("# Resume for job %d: %s\n\n", in.JobID, in.Job.Title)
	w("- Company: %s\n", orDash(in.Job.Company))
	w("- Apply: %s\n", orDash(in.Job.ApplyURL))
	w("- Score: %d/100\n", in.Score)
	w("- Language: %s\n", langName(d.Lang))
	mode := d.Mode
	if d.Mode == "llm" && in.Model != "" {
		mode += " (" + in.Model + ")"
	}
	w("- Mode: %s\n", mode)
	w("- Headline: %s\n", d.Headline)
	for _, f := range in.Files {
		w("- File: %s\n", f)
	}

	w("\n## Keywords\n\n")
	if len(in.Lints) > 0 {
		l := in.Lints[0]
		w("- In the resume (%d of %d): %s\n", len(l.Covered), len(l.Covered)+len(l.Missing), list(l.Covered))
		w("- Not in the resume: %s\n", list(l.Missing))
	} else {
		w("- Job terms: %s\n", list(d.JobTerms))
	}
	w("- Gaps (the profile lacks them): %s\n", list(d.Gaps))
	w("- Studying, shown as such: %s\n", list(d.Studying))

	w("\n## Validator\n\n")
	if d.Mode != "llm" {
		w("Deterministic mode: every bullet is the original text of its fact.\n")
	} else if len(d.Rejections) == 0 {
		w("Every generated sentence was accepted.\n")
	} else {
		w("%d generated sentences refused; each one fell back to the original fact text.\n\n", len(d.Rejections))
		for _, r := range d.Rejections {
			w("- **%s** %s\n  - %q\n", r.Where, factList(r.FactIDs), r.Text)
			w("  - %s\n", r.Reason)
		}
	}

	w("\n## Bullets and their facts\n\n")
	for _, s := range d.Summary {
		w("- summary %s %s\n", factList(s.FactIDs), origin(s))
	}
	for _, e := range append(append([]Entry(nil), d.Experience...), d.Projects...) {
		for _, s := range e.Bullets {
			w("- %s %s %s\n", e.ID, factList(s.FactIDs), origin(s))
		}
	}

	w("\n## Lint\n\n")
	if in.Err != nil {
		w("- error: %v\n", in.Err)
	}
	for _, l := range in.Lints {
		verdict := "pass"
		if !l.OK() {
			verdict = "FAIL"
		}
		pages := ""
		if l.Pages > 0 {
			pages = fmt.Sprintf(", %d page(s)", l.Pages)
		}
		w("- %s: %s%s\n", l.Format, verdict, pages)
		for _, p := range l.Problems {
			w("  - %s\n", p)
		}
	}
	if len(d.Notes) > 0 {
		w("\n## Notes\n\n")
		for _, n := range d.Notes {
			w("- %s\n", n)
		}
	}
	return b.String()
}

func origin(b Bullet) string {
	if b.Original {
		return "original"
	}
	return "rephrased"
}

func factList(ids []string) string {
	if len(ids) == 0 {
		return "[no fact]"
	}
	return "[" + strings.Join(ids, ", ") + "]"
}

func list(xs []string) string {
	if len(xs) == 0 {
		return "none"
	}
	return strings.Join(xs, ", ")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
