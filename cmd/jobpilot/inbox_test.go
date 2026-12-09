package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/inbox"
	"github.com/victorcamposr/jobpilot/internal/source"
	"github.com/victorcamposr/jobpilot/internal/store"
)

func TestInboxReports(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "jobpilot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, _, err := st.UpsertJob(ctx, source.Job{Source: "test", ExternalID: "1", Company: "Globex", Title: "Backend Engineer (Go)", ApplyURL: "https://globex.example/jobs/1"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, m := range []store.InboxMessage{
		{JobID: id, Address: "a@globex.example", Subject: "Coding challenge", ReceivedAt: now.Add(-time.Hour), Company: "Globex",
			Kind: store.MailNextStep, Step: "test", Ask: "Complete the coding challenge", Link: "https://app.codesignal.com/t/1", Deadline: "within 3 days"},
		{Address: "b@initech.example", Sender: "Initech", Subject: "Atualização", ReceivedAt: now.Add(-2 * time.Hour), Kind: store.MailRejection},
		{JobID: id, Address: "a@globex.example", Subject: "Thanks for applying", ReceivedAt: now.Add(-3 * time.Hour), Company: "Globex", Kind: store.MailConfirmation},
	} {
		if _, _, err := st.SaveInboxMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	msgs, err := st.InboxReceivedSince(ctx, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	md := buildInboxReport(msgs, inboxRun{Days: 3, Since: now.Add(-48 * time.Hour), Now: now, Folders: []string{"inbox", "junk"}, Restored: 2}, "pt")
	for _, want := range []string{"# Respostas por e-mail", "próximas etapas 1, recusas 1, confirmações 1, outras 0",
		"## Próximas etapas (1)", "**Globex**: Backend Engineer (Go) (#1), teste", "pedem: Complete the coding challenge",
		"Link: https://app.codesignal.com/t/1", "prazo: within 3 days", "**Initech** (sem candidatura ligada)", "voltaram para não lidas: 2"} {
		if !strings.Contains(md, want) {
			t.Errorf("inbox report lacks %q:\n%s", want, md)
		}
	}
	if strings.Index(md, "Próximas etapas") > strings.Index(md, "Recusas") {
		t.Error("next steps are not first")
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	sec, err := inboxSection(ctx, st, day, day.AddDate(0, 0, 1), "pt")
	if err != nil || !strings.Contains(sec, "## Respostas das empresas por e-mail") || !strings.Contains(sec, "**Globex** #1 Backend Engineer (Go) (teste)") {
		t.Fatalf("section %v:\n%s", err, sec)
	}
	if sec, _ := inboxSection(ctx, st, day.AddDate(0, 0, -5), day.AddDate(0, 0, -4), "pt"); sec != "" {
		t.Fatalf("a day without e-mails has a section: %q", sec)
	}
}

func TestActionSections(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "jobpilot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, _, err := st.UpsertJob(ctx, source.Job{Source: "test", ExternalID: "1", Company: "Globex", Title: "Backend Engineer (Go)", ApplyURL: "https://globex.gupy.io/jobs/1"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	save := func(m store.InboxMessage) int64 {
		t.Helper()
		mid, _, err := st.SaveInboxMessage(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		return mid
	}
	save(store.InboxMessage{JobID: id, Address: "no-reply@globex.example", Subject: "Agende sua entrevista com a nossa IA", ReceivedAt: now.Add(-time.Hour),
		Company: "Globex", Kind: store.MailNextStep, Step: "schedule", Ask: "Escolha o melhor horário", Link: "https://app.apriora.ai/interview/abc",
		Deadline: "até sexta", Action: store.ActionOwner, ActionReason: inbox.ReasonAIInterview})
	confirmed := save(store.InboxMessage{JobID: id, Address: "no-reply@gupy.io", Subject: "Confirme seu e-mail", ReceivedAt: now.Add(-2 * time.Hour),
		Company: "Globex", Kind: store.MailNextStep, Step: "verify", Link: "https://login.gupy.io/confirm?t=1",
		Action: store.ActionConfirm, ActionReason: inbox.ReasonConfirm})
	if err := st.SetInboxActed(ctx, confirmed, store.ActResultDone, "opened login.gupy.io; the page says it is confirmed", filepath.Join("out", "inbox-actions", "x-2.png")); err != nil {
		t.Fatal(err)
	}
	save(store.InboxMessage{Address: "no-reply@hooli.example", Sender: "Hooli", Subject: "Ative sua conta", ReceivedAt: now.Add(-3 * time.Hour),
		Kind: store.MailNextStep, Step: "verify", Link: "https://hooli.example/activate", Action: store.ActionConfirm, ActionReason: inbox.ReasonConfirm})
	save(store.InboxMessage{Address: "vagas@outsourcing.example", Sender: "Outsourcing", Subject: "Complete o 1º passo", ReceivedAt: now.Add(-4 * time.Hour),
		Kind: store.MailNextStep, Step: "form", Action: store.ActionIgnore, ActionReason: inbox.ReasonPush})

	sec, err := actionSections(ctx, st, day, day.AddDate(0, 0, 1), "pt")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## Precisa de você",
		"**Globex**, Backend Engineer (Go) (#1): entrevista com IA ou em vídeo: abrir o link pode iniciá-la. pedem: Escolha o melhor horário. prazo: até sexta. https://app.apriora.ai/interview/abc",
		"**Hooli**: confirmar o link você mesmo (o inbox rodou sem --act)",
		"## Feito sozinho",
		"**Globex**, Backend Engineer (Go) (#1): confirmação de e-mail, opened login.gupy.io; the page says it is confirmed [captura de tela](inbox-actions/x-2.png)",
		"Ignorados (1): Outsourcing (lembrete genérico para completar o perfil).",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("sections lack %q:\n%s", want, sec)
		}
	}
	if strings.Index(sec, "Precisa de você") > strings.Index(sec, "Feito sozinho") {
		t.Error("needs you is not first")
	}
	en, _ := actionSections(ctx, st, day, day.AddDate(0, 0, 1), "en")
	if !strings.HasPrefix(en, "## Needs you\n") || !strings.Contains(en, "## Done by itself") || !strings.Contains(en, "Ignored (1): Outsourcing (generic push to complete the profile).") {
		t.Fatalf("en sections:\n%s", en)
	}
	empty, _ := actionSections(ctx, st, day.AddDate(0, 0, -5), day.AddDate(0, 0, -4), "en")
	if empty != "## Needs you\n\nNothing.\n\n" {
		t.Fatalf("empty day: %q", empty)
	}
	// The daily report opens with them.
	md, err := buildReport(ctx, st, day, now, reportSettings{Lang: "pt", Gaps: 10})
	if err != nil {
		t.Fatal(err)
	}
	if i, j := strings.Index(md, "## Precisa de você"), strings.Index(md, "## Candidaturas enviadas"); i < 0 || j < 0 || i > j {
		t.Fatalf("report order:\n%s", md)
	}
	// The inbox report gives the action of each next step.
	msgs, _ := st.InboxReceivedSince(ctx, now.Add(-24*time.Hour))
	inb := buildInboxReport(msgs, inboxRun{Days: 1, Since: day, Now: now, Acted: true, Opened: 1}, "en")
	for _, want := range []string{"Confirmation links opened: 1", "action: confirmed by jobpilot (e-mail confirmation): opened login.gupy.io",
		"action: for you (AI or video interview", "action: ignored (generic push", "action: to confirm (waits for --act)"} {
		if !strings.Contains(inb, want) {
			t.Errorf("inbox report lacks %q:\n%s", want, inb)
		}
	}
}
