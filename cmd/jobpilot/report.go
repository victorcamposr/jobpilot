package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// reportSettings is the report: block of settings.yaml.
type reportSettings struct {
	Lang string `yaml:"lang"` // en (default) or pt
	Gaps int    `yaml:"gaps"` // study gaps listed (default 10)

	noAdapter []hostJobs // the good jobs no adapter takes, by site
}

func loadReportSettings(path string) (reportSettings, error) {
	s := reportSettings{Lang: "en", Gaps: 10}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var top struct {
		Report *reportSettings `yaml:"report"`
	}
	top.Report = &s
	if err := yaml.Unmarshal(data, &top); err != nil {
		return s, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if _, ok := reportText[s.Lang]; !ok && s.Lang != "en" {
		return s, fmt.Errorf("settings.yaml report: lang must be en or pt, not %q", s.Lang)
	}
	if s.Gaps < 0 {
		return s, errors.New("settings.yaml report: gaps must be 0 or more")
	}
	return s, nil
}

// reportText translates the report's English strings; a missing key prints
// as written.
var reportText = map[string]map[string]string{
	"pt": {
		"jobpilot report, %s":      "Relatório do jobpilot, %s",
		"Generated at %s.":         "Gerado em %s.",
		"Applications sent (%d)":   "Candidaturas enviadas (%d)",
		"None.":                    "Nenhuma.",
		"Job":                      "Vaga",
		"Company":                  "Empresa",
		"Platform":                 "Plataforma",
		"Score":                    "Nota",
		"Link":                     "Link",
		"Resume":                   "Currículo",
		"Other attempts (%d)":      "Outras tentativas (%d)",
		"Result":                   "Resultado",
		"Note":                     "Observação",
		"Blocked":                  "Travadas",
		"Questions to answer (%d)": "Perguntas para responder (%d)",
		"Answer in answers.yaml `custom` (the entries are ready in questions.yaml), then run `jobpilot apply <id>`.": "Responda em `custom` do answers.yaml (as entradas já estão prontas no questions.yaml) e rode `jobpilot apply <id>`.",
		"Needs you (%d)":                    "Precisam de você (%d)",
		"Good jobs without an adapter (%d)": "Vagas boas sem adaptador (%d)",
		"The run cannot apply to these: open the link and apply by hand, or `jobpilot skip <id>`.": "A rodada não envia estas: abra o link e candidate-se à mão, ou `jobpilot skip <id>`.",
		"Paused platforms (%d)":                                          "Plataformas pausadas (%d)",
		"paused until %s: %s.":                                           "pausada até %s: %s.",
		"and %d optional question(s), left empty":                        "e %d pergunta(s) opcional(is), deixada(s) em branco",
		"the last dry run passed: it waits for live.%s in settings.yaml": "o último dry run passou: espera o live.%s no settings.yaml",
		"`jobpilot unpause %s` lifts it once solved.":                    "`jobpilot unpause %s` libera depois de resolver.",
		"Study gaps (top %d)":                                            "Lacunas para estudar (top %d)",
		"Skill":                                                          "Competência",
		"Jobs":                                                           "Vagas",
		"Share":                                                          "Fatia",
		"Totals since %s":                                                "Totais desde %s",
		"Jobs stored: %d":                                                "Vagas guardadas: %d",
		"Passing the filter: %d":                                         "Passam no filtro: %d",
		"Applications sent: %d":                                          "Candidaturas enviadas: %d",
		"Marked applied (sent, or applied before): %d":                   "Marcadas como aplicadas (enviadas ou já aplicadas antes): %d",
		"Dry runs: %d":                                                   "Dry runs: %d",
		"Attempts that failed: %d":                                       "Tentativas com falha: %d",
		"Waiting for an answer: %d":                                      "Esperando resposta: %d",
		"Waiting for you: %d":                                            "Esperando você: %d",
		"(optional)":                                                     "(opcional)",
		"no question recorded; note: %s":                                 "nenhuma pergunta registrada; nota: %s",
		"submitted":                                                      "enviada",
		"dry_run_ok":                                                     "dry run ok",
		"needs_input":                                                    "falta resposta",
		"needs_owner":                                                    "precisa de você",
		"failed":                                                         "falhou",
		"challenge":                                                      "desafio (captcha, bloqueio)",
		"already_applied":                                                "já aplicada antes",
		"dry run":                                                        "dry run",
		"live":                                                           "envio",
	},
}

// tr returns the translation of an English report string.
func tr(lang, s string) string {
	if t, ok := reportText[lang][s]; ok {
		return t
	}
	return s
}

func trf(lang, format string, args ...any) string { return fmt.Sprintf(tr(lang, format), args...) }

func cmdReport(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("report")
	date := fs.String("date", "", "day to report, YYYY-MM-DD (default today)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	day := time.Now()
	if *date != "" {
		d, err := time.ParseInLocation("2006-01-02", *date, time.Local)
		if err != nil {
			return fmt.Errorf("--date: %w", err)
		}
		day = d
	}
	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()
	rs, err := loadReportSettings(filepath.Join(e.dir, "settings.yaml"))
	if err != nil {
		return err
	}
	run, err := loadRunSettings(settingsPath(e.dir))
	if err != nil {
		return err
	}
	if rs.noAdapter, err = withoutAdapter(ctx, e, run, ""); err != nil {
		return err
	}
	path, err := writeReport(ctx, e.store, e.dir, day, rs)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "report:", path)
	return nil
}

// writeReport builds the report of the local day and writes it to
// out/report-YYYY-MM-DD.md in the data dir.
func writeReport(ctx context.Context, st *store.Store, dir string, day time.Time, rs reportSettings) (string, error) {
	from := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)
	md, err := buildReport(ctx, st, from, time.Now(), rs)
	if err != nil {
		return "", err
	}
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(outDir, "report-"+from.Format("2006-01-02")+".md")
	return path, os.WriteFile(path, []byte(md), 0o600)
}

func buildReport(ctx context.Context, st *store.Store, from, now time.Time, rs reportSettings) (string, error) {
	l := rs.Lang
	dayFmt, timeFmt := "2006-01-02", "2006-01-02 15:04"
	if l == "pt" {
		dayFmt, timeFmt = "02/01/2006", "02/01/2006 15:04"
	}
	runs, err := st.RunsBetween(ctx, from, from.AddDate(0, 0, 1))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s\n\n", trf(l, "jobpilot report, %s", from.Format(dayFmt)), trf(l, "Generated at %s.", now.Local().Format(timeFmt)))

	// What the e-mails of the day ask of the owner comes first.
	acts, err := actionSections(ctx, st, from, from.AddDate(0, 0, 1), l)
	if err != nil {
		return "", err
	}
	b.WriteString(acts)

	var sent, other []store.RunRow
	for _, r := range runs {
		if r.Live && r.Status == string(apply.StatusSubmitted) {
			sent = append(sent, r)
		} else {
			other = append(other, r)
		}
	}
	fmt.Fprintf(&b, "## %s\n\n", trf(l, "Applications sent (%d)", len(sent)))
	if len(sent) == 0 {
		fmt.Fprintf(&b, "%s\n\n", tr(l, "None."))
	} else {
		fmt.Fprintf(&b, "| # | %s | %s | %s | %s | %s | %s |\n|---|---|---|---|---|---|---|\n",
			tr(l, "Job"), tr(l, "Company"), tr(l, "Platform"), tr(l, "Score"), tr(l, "Link"), tr(l, "Resume"))
		for _, r := range sent {
			fmt.Fprintf(&b, "| %d | %s | %s | %s | %d | [link](%s) | %s |\n", r.JobID, cell(r.Title), cell(r.Company),
				r.Platform, r.Score, r.ApplyURL, cell(resumeOf(r.Detail)))
		}
		b.WriteString("\n")
	}

	if len(other) > 0 {
		// One line per job, platform and result, the latest note, with a
		// count when the same thing happened several times.
		type key struct {
			job      int64
			platform string
			status   string
			live     bool
		}
		count := map[key]int{}
		last := map[key]store.RunRow{}
		var order []key
		for _, r := range other {
			k := key{r.JobID, r.Platform, r.Status, r.Live}
			if count[k] == 0 {
				order = append(order, k)
			}
			count[k]++
			last[k] = r
		}
		fmt.Fprintf(&b, "## %s\n\n", trf(l, "Other attempts (%d)", len(other)))
		fmt.Fprintf(&b, "| # | %s | %s | %s | %s |\n|---|---|---|---|---|\n", tr(l, "Job"), tr(l, "Platform"), tr(l, "Result"), tr(l, "Note"))
		for _, k := range order {
			r := last[k]
			mode := tr(l, "dry run")
			if r.Live {
				mode = tr(l, "live")
			}
			result := tr(l, r.Status)
			if count[k] > 1 {
				result += fmt.Sprintf(" (%dx)", count[k])
			}
			fmt.Fprintf(&b, "| %d | %s | %s (%s) | %s | %s |\n", r.JobID, cell(cut(r.Title, 60)), r.Platform, mode,
				result, cell(cut(noteOf(r.Detail), 120)))
		}
		b.WriteString("\n")
	}

	mail, err := inboxSection(ctx, st, from, from.AddDate(0, 0, 1), l)
	if err != nil {
		return "", err
	}
	b.WriteString(mail)

	fmt.Fprintf(&b, "## %s\n\n", tr(l, "Blocked"))
	pending, err := st.Pending(ctx, store.StatusNeedsInput, store.StatusNeedsOwner)
	if err != nil {
		return "", err
	}
	var input, owner []store.PendingJob
	for _, p := range pending {
		if p.Status == store.StatusNeedsInput {
			input = append(input, p)
		} else {
			owner = append(owner, p)
		}
	}
	fmt.Fprintf(&b, "### %s\n\n", trf(l, "Questions to answer (%d)", len(input)))
	if len(input) == 0 {
		fmt.Fprintf(&b, "%s\n\n", tr(l, "None."))
	} else {
		fmt.Fprintf(&b, "%s\n\n", tr(l, "Answer in answers.yaml `custom` (the entries are ready in questions.yaml), then run `jobpilot apply <id>`."))
		for _, p := range input {
			fmt.Fprintf(&b, "- **#%d %s**, %s (%s, %s %d): %s\n", p.JobID, p.Title, p.Company, orDash(p.Platform), strings.ToLower(tr(l, "Score")), p.Score, p.ApplyURL)
			if p.RunStatus == string(apply.StatusDryRunOK) {
				fmt.Fprintf(&b, "  - %s\n", trf(l, "the last dry run passed: it waits for live.%s in settings.yaml", p.Platform))
				continue
			}
			qs := questionsOf(p.Detail)
			if len(qs) == 0 {
				fmt.Fprintf(&b, "  - %s\n", trf(l, "no question recorded; note: %s", p.Note))
			}
			optional := 0
			for _, q := range qs {
				if !q.Required {
					optional++
					continue
				}
				line := "  - " + q.Label
				if len(q.Options) > 0 {
					opts := q.Options
					if len(opts) > 6 {
						opts = append(opts[:6:6], "…")
					}
					line += ": " + strings.Join(opts, " / ")
				}
				b.WriteString(cut(line, 300) + "\n")
			}
			if optional > 0 {
				fmt.Fprintf(&b, "  - %s\n", trf(l, "and %d optional question(s), left empty", optional))
			}
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "### %s\n\n", trf(l, "Needs you (%d)", len(owner)))
	if len(owner) == 0 {
		fmt.Fprintf(&b, "%s\n\n", tr(l, "None."))
	} else {
		for _, p := range owner {
			fmt.Fprintf(&b, "- **#%d %s**, %s (%s): %s\n", p.JobID, p.Title, p.Company, orDash(p.Platform), p.Note)
		}
		b.WriteString("\n")
	}
	if len(rs.noAdapter) > 0 {
		n := 0
		for _, h := range rs.noAdapter {
			n += len(h.jobs)
		}
		fmt.Fprintf(&b, "### %s\n\n%s\n\n", trf(l, "Good jobs without an adapter (%d)", n),
			tr(l, "The run cannot apply to these: open the link and apply by hand, or `jobpilot skip <id>`."))
		for _, h := range rs.noAdapter {
			fmt.Fprintf(&b, "- **%s** (%d)\n", h.host, len(h.jobs))
			for i, j := range h.jobs {
				fmt.Fprintf(&b, "  - [#%d %s](%s), %s (%s %d)\n", j.ID, cell(j.Title), j.ApplyURL, j.Company, strings.ToLower(tr(l, "Score")), h.scores[i])
			}
		}
		b.WriteString("\n")
	}
	pauses, err := st.ActivePauses(ctx)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "### %s\n\n", trf(l, "Paused platforms (%d)", len(pauses)))
	if len(pauses) == 0 {
		fmt.Fprintf(&b, "%s\n\n", tr(l, "None."))
	} else {
		for _, p := range pauses {
			fmt.Fprintf(&b, "- **%s** %s %s\n", p.Platform, trf(l, "paused until %s: %s.", p.Until.Local().Format(timeFmt), strings.TrimRight(p.Reason, ". …")),
				trf(l, "`jobpilot unpause %s` lifts it once solved.", p.Platform))
		}
		b.WriteString("\n")
	}

	gaps, matched, err := st.GapCounts(ctx)
	if err != nil {
		return "", err
	}
	if rs.Gaps > 0 && matched > 0 && len(gaps) > 0 {
		sort.SliceStable(gaps, func(i, k int) bool { return gaps[i].Jobs > gaps[k].Jobs })
		if len(gaps) > rs.Gaps {
			gaps = gaps[:rs.Gaps]
		}
		fmt.Fprintf(&b, "## %s\n\n| %s | %s | %s |\n|---|---|---|\n", trf(l, "Study gaps (top %d)", rs.Gaps), tr(l, "Skill"), tr(l, "Jobs"), tr(l, "Share"))
		for _, g := range gaps {
			fmt.Fprintf(&b, "| %s | %d | %d%% |\n", g.Term, g.Jobs, (100*g.Jobs+matched/2)/matched)
		}
		b.WriteString("\n")
	}

	t, err := st.Totals(ctx)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "## %s\n\n", trf(l, "Totals since %s", t.Since.Local().Format(dayFmt)))
	sentLine := trf(l, "Applications sent: %d", t.Submitted)
	if len(t.ByPlatform) > 0 {
		var parts []string
		for p, n := range t.ByPlatform {
			parts = append(parts, fmt.Sprintf("%s %d", p, n))
		}
		sort.Strings(parts)
		sentLine += " (" + strings.Join(parts, ", ") + ")"
	}
	for _, line := range []string{
		trf(l, "Jobs stored: %d", t.Jobs),
		trf(l, "Passing the filter: %d", t.Matched),
		sentLine,
		trf(l, "Marked applied (sent, or applied before): %d", t.Applied),
		trf(l, "Dry runs: %d", t.DryRuns),
		trf(l, "Attempts that failed: %d", t.Failed),
		trf(l, "Waiting for an answer: %d", t.NeedsInput),
		trf(l, "Waiting for you: %d", t.NeedsOwner),
	} {
		b.WriteString("- " + line + "\n")
	}
	return b.String(), nil
}

// resultOf reads the stored apply result of an attempt.
func resultOf(detail json.RawMessage) apply.Result {
	var r apply.Result
	_ = json.Unmarshal(detail, &r)
	return r
}

// resumeOf is the file name of the resume an attempt uploaded or picked.
func resumeOf(detail json.RawMessage) string {
	for _, f := range resultOf(detail).Filled {
		if strings.HasPrefix(f.Value, "file ") && strings.HasPrefix(f.Source, "resume") {
			return filepath.Base(strings.TrimPrefix(f.Value, "file "))
		}
	}
	for _, f := range resultOf(detail).Filled {
		if strings.HasPrefix(f.Source, "resume") || strings.Contains(strings.ToLower(f.Label), "resume") {
			return cut(f.Value, 80)
		}
	}
	return "-"
}

func noteOf(detail json.RawMessage) string { return resultOf(detail).Note }

// questionsOf lists the unanswered questions of an attempt, required first.
func questionsOf(detail json.RawMessage) []apply.Question {
	qs := resultOf(detail).Unanswered
	sort.SliceStable(qs, func(i, k int) bool { return qs[i].Required && !qs[k].Required })
	seen := map[string]bool{}
	out := qs[:0]
	for _, q := range qs {
		if seen[q.Label] {
			continue
		}
		seen[q.Label] = true
		out = append(out, q)
	}
	return out
}

// cell keeps a value inside one Markdown table cell.
func cell(s string) string {
	return strings.NewReplacer("|", "/", "\n", " ", "\r", "").Replace(s)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
