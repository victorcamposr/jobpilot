package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
