package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/inbox"
	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/store"
)

func init() {
	for k, v := range map[string]string{
		"Company e-mails, %s": "Respostas por e-mail, %s",
		"Window: the last %d day(s), since %s. Folders read: %s.":                                                                                   "Janela: últimos %d dia(s), desde %s. Pastas lidas: %s.",
		"Read only: no e-mail was answered and no link was opened. Unread messages opened to be read were marked unread again: %d (left read: %d).": "Só leitura: nenhum e-mail foi respondido e nenhum link foi aberto. Mensagens não lidas que foram abertas voltaram para não lidas: %d (ficaram lidas: %d).",
		"Next steps (%d)":    "Próximas etapas (%d)",
		"Rejections (%d)":    "Recusas (%d)",
		"Confirmations (%d)": "Confirmações (%d)",
		"Other replies (%d)": "Outras respostas (%d)",
		"Count by kind":      "Contagem por tipo",
		"next steps %d, rejections %d, confirmations %d, other %d": "próximas etapas %d, recusas %d, confirmações %d, outras %d",
		"asks: %s":              "pedem: %s",
		"deadline: %s":          "prazo: %s",
		"received %s":           "recebido em %s",
		"no application linked": "sem candidatura ligada",
		"form":                  "formulário",
		"test":                  "teste",
		"schedule":              "agendamento",
		"document":              "documento",
		"other":                 "outro",
		"Company e-mails":       "Respostas das empresas por e-mail",
		"Read in this day's runs: %s. Next steps:": "Lidas nas rodadas do dia: %s. Próximas etapas:",
		"Read in this day's runs: %s.":             "Lidas nas rodadas do dia: %s.",
		"Full list: `out/inbox-%s.md`.":            "Lista completa: `out/inbox-%s.md`.",
	} {
		reportText["pt"][k] = v
	}
}

func cmdInbox(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("inbox")
	days := fs.Int("days", 3, "read the e-mails of the last N days")
	noLLM := fs.Bool("no-llm", false, "rules only; undecided e-mails stay as the rules guessed")
	mode := browserFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *days < 1 || *days > 60 {
		return fmt.Errorf("--days must be between 1 and 60")
	}
	m, err := mode()
	if err != nil {
		return err
	}
	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()
	rs, err := loadReportSettings(settingsPath(e.dir))
	if err != nil {
		return err
	}
	var prov llm.Provider
	if !*noLLM {
		cfg, err := llm.LoadConfig(settingsPath(e.dir))
		if err != nil {
			return err
		}
		if prov, _, err = newProvider(cfg); err != nil {
			fmt.Fprintf(out, "warning: no LLM (%v); the rules alone classify\n", err)
			prov = nil
		}
	}
	jobs, err := e.store.AppliedJobs(ctx)
	if err != nil {
		return err
	}
	linker := &inbox.Linker{Jobs: jobs}

	now := time.Now()
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, 1-*days)
	b, err := browser.Launch(ctx, browser.Options{Home: e.dir, Mode: m})
	if err != nil {
		return err
	}
	r := &inbox.Reader{Browser: b, Since: since, Want: linker.Relevant, Log: out}
	if c, err := secretStore().Get("outlook"); err == nil {
		r.Account = c.User
	}
	msgs, st, err := r.Read(ctx)
	b.Close()
	if err != nil {
		return fmt.Errorf("inbox: %w", err)
	}
	for _, f := range st.FolderFailures {
		fmt.Fprintf(out, "warning: folder %s\n", f)
	}
	p := &inbox.Processor{Store: e.store, LLM: prov, Log: out}
	sum, err := p.Process(ctx, linker, msgs)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "inbox: %d messages since %s in %s, %d opened (%d marked unread again, %d left read); %d about applications, %d new, %d known, %d LLM calls\n",
		st.Listed, since.Format("2006-01-02"), strings.Join(st.FoldersRead, ", "), st.Opened, st.Restored, st.RestoreFailed,
		sum.Relevant, sum.New, sum.Known, sum.LLMCalls)
	if sum.New > 0 {
		fmt.Fprintf(out, "new: %d next steps, %d rejections, %d confirmations, %d other\n",
			sum.ByKind[inbox.KindNextStep], sum.ByKind[inbox.KindRejection], sum.ByKind[inbox.KindConfirmation], sum.ByKind[inbox.KindOther])
	}
	for _, c := range sum.Changes {
		fmt.Fprintln(out, "status:", c)
	}
	stored, err := e.store.InboxReceivedSince(ctx, since)
	if err != nil {
		return err
	}
	md := buildInboxReport(stored, inboxRun{Days: *days, Since: since, Now: now, Folders: st.FoldersRead,
		Restored: st.Restored, LeftRead: st.RestoreFailed}, rs.Lang)
	outDir := filepath.Join(e.dir, "out")
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(outDir, "inbox-"+now.Format("2006-01-02")+".md")
	if err := os.WriteFile(path, []byte(md), 0o600); err != nil {
		return err
	}
	fmt.Fprintln(out, "inbox report:", path)
	return nil
}

// inboxRun describes the run for the report header.
type inboxRun struct {
	Days     int
	Since    time.Time
	Now      time.Time
	Folders  []string
	Restored int
	LeftRead int
}

// buildInboxReport lists the stored e-mails of the window: next steps
// first, then rejections, confirmations and the rest.
func buildInboxReport(msgs []store.InboxMessage, run inboxRun, l string) string {
	dayFmt, timeFmt := "2006-01-02", "2006-01-02 15:04"
	if l == "pt" {
		dayFmt, timeFmt = "02/01/2006", "02/01/2006 15:04"
	}
	by := map[string][]store.InboxMessage{}
	for i := len(msgs) - 1; i >= 0; i-- { // newest first
		by[msgs[i].Kind] = append(by[msgs[i].Kind], msgs[i])
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s\n\n", trf(l, "Company e-mails, %s", run.Now.Format(dayFmt)), trf(l, "Generated at %s.", run.Now.Format(timeFmt)))
	fmt.Fprintf(&b, "%s\n\n", trf(l, "Window: the last %d day(s), since %s. Folders read: %s.", run.Days, run.Since.Format(dayFmt), orDash(strings.Join(run.Folders, ", "))))
	fmt.Fprintf(&b, "%s\n\n", trf(l, "Read only: no e-mail was answered and no link was opened. Unread messages opened to be read were marked unread again: %d (left read: %d).", run.Restored, run.LeftRead))
	fmt.Fprintf(&b, "## %s\n\n- %s\n\n", tr(l, "Count by kind"), trf(l, "next steps %d, rejections %d, confirmations %d, other %d",
		len(by[store.MailNextStep]), len(by[store.MailRejection]), len(by[store.MailConfirmation]), len(by[store.MailOther])))

	who := func(m store.InboxMessage) string {
		company := m.Company
		if company == "" {
			company = m.Sender
		}
		s := "**" + cell(company) + "**"
		if m.JobID > 0 {
			s += fmt.Sprintf(": %s (#%d)", cell(m.Title), m.JobID)
		} else {
			s += " (" + tr(l, "no application linked") + ")"
		}
		return s
	}
	fmt.Fprintf(&b, "## %s\n\n", trf(l, "Next steps (%d)", len(by[store.MailNextStep])))
	if len(by[store.MailNextStep]) == 0 {
		fmt.Fprintf(&b, "%s\n\n", tr(l, "None."))
	}
	for _, m := range by[store.MailNextStep] {
		fmt.Fprintf(&b, "- %s, %s\n", who(m), tr(l, orDash(m.Step)))
		fmt.Fprintf(&b, "  - %s\n", trf(l, "asks: %s", cell(orDash(m.Ask))))
		if m.Link != "" {
			fmt.Fprintf(&b, "  - %s: %s\n", tr(l, "Link"), m.Link)
		}
		if m.Deadline != "" {
			fmt.Fprintf(&b, "  - %s\n", trf(l, "deadline: %s", cell(m.Deadline)))
		}
		fmt.Fprintf(&b, "  - %s: %s\n", trf(l, "received %s", m.ReceivedAt.Local().Format(timeFmt)), cell(m.Subject))
	}
	if len(by[store.MailNextStep]) > 0 {
		b.WriteString("\n")
	}
	for _, sec := range []struct{ kind, title string }{
		{store.MailRejection, "Rejections (%d)"}, {store.MailConfirmation, "Confirmations (%d)"}, {store.MailOther, "Other replies (%d)"},
	} {
		list := by[sec.kind]
		fmt.Fprintf(&b, "## %s\n\n", trf(l, sec.title, len(list)))
		if len(list) == 0 {
			fmt.Fprintf(&b, "%s\n\n", tr(l, "None."))
			continue
		}
		for _, m := range list {
			fmt.Fprintf(&b, "- %s, %s: %s\n", who(m), m.ReceivedAt.Local().Format(timeFmt), cell(m.Subject))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// inboxSection is the e-mail part of the daily report: what the day's
// inbox runs stored, with the next steps spelled out.
func inboxSection(ctx context.Context, st *store.Store, from, to time.Time, l string) (string, error) {
	msgs, err := st.InboxSeenBetween(ctx, from, to)
	if err != nil || len(msgs) == 0 {
		return "", err
	}
	count := map[string]int{}
	var steps []store.InboxMessage
	for _, m := range msgs {
		count[m.Kind]++
		if m.Kind == store.MailNextStep {
			steps = append(steps, m)
		}
	}
	var b strings.Builder
	counts := trf(l, "next steps %d, rejections %d, confirmations %d, other %d",
		count[store.MailNextStep], count[store.MailRejection], count[store.MailConfirmation], count[store.MailOther])
	fmt.Fprintf(&b, "## %s\n\n", tr(l, "Company e-mails"))
	if len(steps) == 0 {
		fmt.Fprintf(&b, "%s\n", trf(l, "Read in this day's runs: %s.", counts))
	} else {
		fmt.Fprintf(&b, "%s\n\n", trf(l, "Read in this day's runs: %s. Next steps:", counts))
		for _, m := range steps {
			company := m.Company
			if company == "" {
				company = m.Sender
			}
			line := fmt.Sprintf("- **%s**", cell(company))
			if m.JobID > 0 {
				line += fmt.Sprintf(" #%d %s", m.JobID, cell(m.Title))
			}
			line += fmt.Sprintf(" (%s): %s", tr(l, orDash(m.Step)), cell(orDash(m.Ask)))
			if m.Link != "" {
				line += " " + m.Link
			}
			if m.Deadline != "" {
				line += " (" + trf(l, "deadline: %s", cell(m.Deadline)) + ")"
			}
			b.WriteString(cut(line, 700) + "\n")
		}
	}
	fmt.Fprintf(&b, "\n%s\n\n", trf(l, "Full list: `out/inbox-%s.md`.", from.Format("2006-01-02")))
	return b.String(), nil
}
