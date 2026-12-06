package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/resume"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// maxShrinkSteps bounds the reprints of one resume while it is fit to one
// page.
const maxShrinkSteps = 16

// Seams for tests.
var (
	newProvider = func(c llm.Config) (llm.Provider, string, error) {
		p, err := llm.NewClaudeCLI(c)
		if err != nil {
			return nil, "", err
		}
		return p, p.Model, nil
	}
	findBrowser = resume.FindBrowser
)

func cmdTailor(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("tailor")
	noLLM := fs.Bool("no-llm", false, "select and reorder the original fact texts; no rephrasing or translation")
	langFlag := fs.String("lang", "", "resume language: pt or en (default: the job's language)")
	top := fs.Int("top", 0, "tailor the N best jobs that pass the filter and were not applied to")
	model := fs.String("model", "", "LLM model (default from settings.yaml, else "+llm.DefaultModel+")")
	var idArg string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		idArg, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if idArg == "" && fs.NArg() > 0 {
		idArg = fs.Arg(0)
	}
	lang, err := resume.ParseLang(*langFlag)
	if err != nil {
		return err
	}
	if (idArg == "") == (*top <= 0) {
		return fmt.Errorf("tailor needs a job id or --top N: %w", errUsage)
	}

	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()

	opts := resume.Options{Lang: lang}
	modelName := ""
	if !*noLLM {
		cfg, err := llm.LoadConfig(filepath.Join(e.dir, "settings.yaml"))
		if err != nil {
			return err
		}
		if *model != "" {
			cfg.Model = *model
		}
		opts.LLM, modelName, err = newProvider(cfg)
		if err != nil {
			return err
		}
	}

	var ids []int64
	if *top > 0 {
		rows, err := e.store.List(ctx, store.ListFilter{})
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Status == store.StatusNew || r.Status == store.StatusTailored {
				ids = append(ids, r.ID)
			}
			if len(ids) == *top {
				break
			}
		}
		if len(ids) == 0 {
			fmt.Fprintln(out, "no jobs to tailor; run jobpilot fetch first")
			return nil
		}
	} else {
		id, err := strconv.ParseInt(idArg, 10, 64)
		if err != nil {
			return fmt.Errorf("tailor needs a job id: %w", errUsage)
		}
		ids = []int64{id}
	}

	browser, browserErr := findBrowser()
	var failed []string
	for _, id := range ids {
		line, err := tailorJob(ctx, e, id, opts, modelName, browser, browserErr)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed = append(failed, fmt.Sprintf("job %d: %v", id, err))
			fmt.Fprintf(out, "#%d FAILED: %v\n", id, err)
			continue
		}
		fmt.Fprintln(out, line)
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, "; "))
	}
	return nil
}

// tailorJob writes out/<id>/resume.{html,pdf,docx} and report.md and marks
// the job tailored when the lint passes.
func tailorJob(ctx context.Context, e *env, id int64, opts resume.Options, model, browser string, browserErr error) (string, error) {
	j, err := e.store.Job(ctx, id)
	if err != nil {
		return "", err
	}
	score := e.matcher.Evaluate(j.Job).Score
	doc, err := resume.Tailor(ctx, j.Job, e.profile, opts)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(e.dir, "out", strconv.FormatInt(id, 10))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	base := filepath.Join(dir, resume.FileBase(e.profile.Name, j.Company))
	htmlPath, pdfPath, docxPath := base+".html", base+".pdf", base+".docx"

	writeHTML := func() error {
		html, err := resume.RenderHTML(doc)
		if err != nil {
			return err
		}
		return os.WriteFile(htmlPath, html, 0o600)
	}
	if err := writeHTML(); err != nil {
		return "", err
	}

	var stepErr error
	lintPDF := ""
	if browserErr != nil {
		stepErr = browserErr
		_ = os.Remove(pdfPath)
	} else if err := resume.PrintPDF(ctx, browser, htmlPath, pdfPath); err != nil {
		stepErr = err
	} else {
		lintPDF = pdfPath
		// One page is the target: shrink one step at a time while it
		// spills, skills lines first (one line per step), then bullets.
		level, steps := 1, map[int]int{}
		for range maxShrinkSteps {
			_, pages, err := resume.PDFText(pdfPath)
			if err != nil || pages <= 1 {
				break
			}
			for level <= 3 && !doc.Shrink(level) {
				level++
			}
			if level > 3 {
				break
			}
			steps[level]++
			if err := writeHTML(); err != nil {
				return "", err
			}
			if err := resume.PrintPDF(ctx, browser, htmlPath, pdfPath); err != nil {
				stepErr, lintPDF = err, ""
				break
			}
		}
		for l := 1; l <= 3; l++ {
			if steps[l] > 0 {
				doc.Notes = append(doc.Notes, fmt.Sprintf("to fit one page: shrink level %d applied %d time(s)", l, steps[l]))
			}
		}
		if lintPDF != "" {
			if err := resume.SetPDFInfo(pdfPath, doc.Title, doc.Name); err != nil {
				stepErr = err
			}
		}
	}
	docx, err := resume.RenderDOCX(doc)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(docxPath, docx, 0o600); err != nil {
		return "", err
	}
	files := []string{htmlPath, docxPath}
	if lintPDF != "" {
		files = append(files, pdfPath)
	}
	lints, err := resume.LintFiles(doc, e.profile, lintPDF, docxPath)
	if err != nil && stepErr == nil {
		stepErr = err
	}

	if doc.Mode != "llm" {
		model = ""
	}
	report := resume.Report(doc, resume.ReportInput{
		JobID: id, Job: j.Job, Score: score, Model: model, Files: files, Lints: lints, Err: stepErr,
	})
	reportPath := filepath.Join(dir, "report.md")
	if err := os.WriteFile(reportPath, []byte(report), 0o600); err != nil {
		return "", err
	}

	var problems []string
	for _, l := range lints {
		for _, p := range l.Problems {
			problems = append(problems, l.Format+": "+p)
		}
	}
	if stepErr != nil {
		problems = append([]string{stepErr.Error()}, problems...)
	}
	if len(problems) > 0 {
		return "", fmt.Errorf("lint failed (%s), see %s", strings.Join(problems, "; "), reportPath)
	}
	if err := e.store.SetStatus(ctx, id, store.StatusTailored, dir); err != nil {
		return "", err
	}
	pages := 0
	if len(lints) > 0 {
		pages = lints[0].Pages
	}
	return fmt.Sprintf("#%d %s | %s | score %d | %s %s | %d refused | %d page(s), lint ok | %s",
		id, cut(j.Company, 24), cut(j.Title, 50), score, doc.Lang, doc.Mode, len(doc.Rejections), pages, dir), nil
}
