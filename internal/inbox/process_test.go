package inbox

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/source"
	"github.com/victorcamposr/jobpilot/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "jobpilot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// addJob stores a job with an application in the given status.
func addJob(t *testing.T, s *store.Store, company, title, url, platform string, st store.Status) int64 {
	t.Helper()
	ctx := context.Background()
	id, _, err := s.UpsertJob(ctx, source.Job{Source: "test", ExternalID: company + title, Company: company, Title: title, ApplyURL: url})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus(ctx, id, st, platform+": submitted"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordApplyRun(ctx, store.ApplyRun{JobID: id, Platform: platform, Live: true, Status: "submitted", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestLink(t *testing.T) {
	jobs := []store.AppliedJob{
		{JobID: 1, Company: "Globex Tecnologia Ltda", Title: "Backend Engineer (Go)", Platform: "greenhouse", Status: store.StatusApplied},
		{JobID: 2, Company: "Initech", Title: "Desenvolvedor Go Pleno", Platform: "linkedin", Status: store.StatusApplied},
		{JobID: 3, Company: "Initech", Title: "SRE Sênior", Platform: "inhire", Status: store.StatusApplied},
		{JobID: 4, Company: "Hooli", Title: "Platform Engineer", Platform: "ashby", Status: store.StatusApplied},
		{JobID: 5, Company: "Vandelay", Title: "Profissional Backend (Golang) Pleno", Platform: "inhire", Status: store.StatusNeedsInput},
		{JobID: 6, Company: "Pied Piper", Title: "Go Developer", ApplyURL: "https://piedpiper.inhire.app/vagas/1", Status: store.StatusNew},
		{JobID: 7, Company: "Pied Piper", Title: "Data Engineer", ApplyURL: "https://piedpiper.inhire.app/vagas/2", Status: store.StatusSkipped},
		{JobID: 8, Company: "Wayne | building tomorrow", Title: "Desenvolvedor Pleno", Platform: "gupy", Status: store.StatusApplied},
		{JobID: 9, Company: "Soylent", Title: "SOFTWARE ENGINEER GO PL", Platform: "greenhouse", Status: store.StatusApplied},
		{JobID: 10, Company: "Soylent", Title: "SOFTWARE ENGINEER GO PLENO", Platform: "greenhouse", Status: store.StatusApplied},
		{JobID: 11, Company: "Cyberdyne Group", Title: "Analista Node", ApplyURL: "https://skynet-corp.inhire.app/cyberdyne/vagas/1", Status: store.StatusNeedsInput},
	}
	l := &Linker{Jobs: jobs}
	cases := []struct {
		name string
		m    Message
		job  int64
		plat string
	}{
		{"company domain", Message{Sender: "Talent", Address: "talent@globex.example", Subject: "Sua candidatura"}, 1, ""},
		{"platform and sender name", Message{Sender: "Hooli Hiring Team", Address: "no-reply@ashbyhq.com", Subject: "Thanks for applying"}, 4, "ashby"},
		{"title breaks a tie", Message{Sender: "Initech via InHire", Address: "no-reply@inhire.app", Subject: "Processo seletivo SRE Sênior"}, 3, "inhire"},
		{"linkedin subject", Message{Sender: "LinkedIn", Address: "jobs-noreply@linkedin.com", Subject: "Ana, sua candidatura foi enviada à Initech",
			Text: "Desenvolvedor Go Pleno. Veja vagas semelhantes: Platform Engineer na Hooli"}, 2, "linkedin"},
		{"a recommended job in the body is not the subject", Message{Sender: "LinkedIn", Address: "jobs-noreply@linkedin.com",
			Subject: "Ana, sua candidatura foi enviada à Massive Dynamic",
			Text:    "Veja vagas semelhantes: Profissional Backend (Golang) Pleno, Vandelay, Brasil (Remoto)"}, 0, "linkedin"},
		{"queued job by the platform mailbox name", Message{Sender: "piedpiper@ses-mail.inhire.app", Address: "piedpiper@ses-mail.inhire.app",
			Subject: "Recebemos sua candidatura / Go Developer / Remoto"}, 6, "inhire"},
		{"queued job needs a strong sign", Message{Sender: "News", Address: "news@portal.example", Subject: "Pied Piper abre vagas"}, 0, ""},
		{"body mention alone is not enough", Message{Sender: "News", Address: "news@portal.example", Subject: "Mercado", Text: "A Hooli anunciou"}, 0, ""},
		{"slogan after the company", Message{Sender: "Wayne <no-reply@gupy.com.br>", Address: "no-reply@gupy.com.br", Subject: "Retorno"}, 8, "gupy"},
		{"an interview tool names the title and the company", Message{Sender: "Interviews", Address: "noreply@mailer.interviews.example",
			Subject: "Falta um passo na sua candidatura para SOFTWARE ENGINEER GO PL", Text: "A entrevista para SOFTWARE ENGINEER GO PL Soylent"}, 9, ""},
		{"the title without the company", Message{Sender: "Interviews", Address: "noreply@mailer.interviews.example",
			Subject: "Falta um passo na sua candidatura para SOFTWARE ENGINEER GO PL"}, 0, ""},
		{"mailbox named after the company's page", Message{Sender: "skynetcorp@ses-mail.inhire.app", Address: "skynetcorp@ses-mail.inhire.app",
			Subject: "Agradecemos pelo seu cadastro!"}, 11, "inhire"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := l.Link(c.m)
			var id int64
			if got.Job != nil {
				id = got.Job.JobID
			}
			if id != c.job || got.Platform != c.plat {
				t.Fatalf("Link = job %d platform %q (score %d), want %d %q", id, got.Platform, got.Score, c.job, c.plat)
			}
		})
	}
	if l.Relevant(Message{Address: "jobalerts-noreply@linkedin.com", Subject: "Novas vagas para você: Go developer"}) {
		t.Error("a job alert is relevant")
	}
	if !l.Relevant(Message{Address: "no-reply@us.greenhouse-mail.io", Subject: "Update from Globex"}) {
		t.Error("a platform e-mail is not relevant")
	}
	if got := l.Link(Message{Address: "jobs-noreply@linkedin.com", Subject: "Ana, sua candidatura foi enviada à Massive Dynamic"}); got.Company != "Massive Dynamic" {
		t.Errorf("LinkedIn company = %q", got.Company)
	}
	if l.Relevant(Message{Address: "ofertas@loja.example", Sender: "Loja", Subject: "Um presentão de ofertas!"}) {
		t.Error("a shop e-mail is relevant")
	}
}

func TestProcess(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	globex := addJob(t, s, "Globex", "Backend Engineer (Go)", "https://boards.greenhouse.io/globex/jobs/1", "greenhouse", store.StatusApplied)
	hooli := addJob(t, s, "Hooli", "Platform Engineer", "https://jobs.ashbyhq.com/hooli/1", "ashby", store.StatusApplied)
	umbrella := addJob(t, s, "Umbrella Pay", "Go Developer", "https://umbrella.inhire.app/vagas/1", "inhire", store.StatusNeedsOwner)
	piper := addJob(t, s, "Pied Piper", "Go Developer", "https://piedpiper.inhire.app/vagas/1", "inhire", store.StatusNew)
	jobs, err := s.AppliedJobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 8, 9, 0, 0, 0, time.Local)
	msgs := []Message{
		{Folder: "inbox", Sender: "Globex Hiring Team", Address: "no-reply@us.greenhouse-mail.io", At: day,
			Subject: "Thank you for applying to Globex", Text: "We have received your application for Backend Engineer (Go)."},
		{Folder: "inbox", Sender: "Globex Hiring Team", Address: "no-reply@us.greenhouse-mail.io", At: day.Add(2 * time.Hour),
			Subject: "Globex: coding challenge", Text: "Next step: please complete the coding challenge within 3 days.",
			Links: []Link{{Text: "Start", URL: "https://app.codesignal.com/test/xyz"}}},
		{Folder: "inbox", Sender: "Hooli", Address: "no-reply@ashbyhq.com", At: day.Add(time.Hour),
			Subject: "Your application to Hooli", Text: "Unfortunately, we will not be moving forward with your application."},
		{Folder: "junk", Sender: "Umbrella Pay", Address: "vagas@inhire.app", At: day.Add(3 * time.Hour),
			Subject: "Recebemos sua candidatura - Go Developer", Text: "Olá! Recebemos sua candidatura para a vaga Go Developer na Umbrella Pay."},
		{Folder: "inbox", Sender: "piedpiper@ses-mail.inhire.app", Address: "piedpiper@ses-mail.inhire.app", At: day,
			Subject: "processo seletivo Pied Piper: recebemos a sua candidatura", Text: "Recebemos a sua candidatura para Go Developer."},
		{Folder: "inbox", Sender: "Hooli", Address: "news@hooli.example", At: day, Subject: "Conheça o novo plano Hooli", Text: "Planos para a família."},
		{Folder: "inbox", Sender: "Globex", Address: "no-reply@us.greenhouse-mail.io", At: day, Subject: "Security code for your application to Globex",
			Text: "Copy and paste this code into the security code field on your application: Ab3dEf9h"},
		{Folder: "inbox", Sender: "Loja", Address: "ofertas@loja.example", At: day, Subject: "Um presentão de ofertas!"},
		{Folder: "inbox", Sender: "Vagas Já", Address: "avisos@vagasja.example", At: day, Subject: "Vagas já: novas oportunidades no seu perfil",
			Text: "Acesse oportunidades e marque entrevistas pelo aplicativo."},
		{Folder: "inbox", Sender: "Initrode RH", Address: "rh@initrode.example", At: day,
			Subject: "Sobre a vaga", Text: "Olá, podemos conversar sobre a vaga?"},
	}
	fake := &llm.Fake{Reply: `{"kind": "other", "step": "", "ask": "", "deadline": ""}`}
	p := &Processor{Store: s, LLM: fake}
	sum, err := p.Process(ctx, &Linker{Jobs: jobs}, msgs)
	if err != nil {
		t.Fatal(err)
	}
	if sum.New != 5 || sum.ByKind[KindNextStep] != 1 || sum.ByKind[KindRejection] != 1 || sum.ByKind[KindConfirmation] != 3 {
		t.Fatalf("summary %+v", sum)
	}
	// The unlinked "Sobre a vaga" e-mail has no platform: no LLM call, not stored.
	if len(fake.Calls()) != 0 {
		t.Fatalf("LLM calls: %d", len(fake.Calls()))
	}
	st, note, _ := s.Application(ctx, globex)
	if st != store.StatusNeedsOwner || !strings.Contains(note, "next step by email (test)") || !strings.Contains(note, "codesignal.com/test/xyz") {
		t.Fatalf("globex: %s %q", st, note)
	}
	st, note, _ = s.Application(ctx, hooli)
	if st != store.StatusApplied || !strings.HasPrefix(note, "rejected by email 2026-12-08") || !strings.Contains(note, "ashby: submitted") {
		t.Fatalf("hooli: %s %q", st, note)
	}
	st, note, _ = s.Application(ctx, umbrella)
	if st != store.StatusApplied || !strings.HasPrefix(note, "confirmed by email") {
		t.Fatalf("umbrella: %s %q", st, note)
	}
	if st, note, _ := s.Application(ctx, piper); st != store.StatusApplied || !strings.HasPrefix(note, "confirmed by email") {
		t.Fatalf("piper: %s %q", st, note)
	}
	// A second run stores nothing new and changes nothing.
	sum, err = p.Process(ctx, &Linker{Jobs: jobs}, msgs)
	if err != nil || sum.New != 0 || sum.Known != 5 || len(sum.Changes) != 0 {
		t.Fatalf("second run %+v %v", sum, err)
	}
	stored, _ := s.InboxReceivedSince(ctx, day.Add(-time.Hour))
	if len(stored) != 5 {
		t.Fatalf("stored %d", len(stored))
	}
	for _, m := range stored {
		if m.Kind == KindNextStep && (m.Step != StepTest || m.Link != "https://app.codesignal.com/test/xyz" || m.Deadline == "") {
			t.Fatalf("next step stored as %+v", m)
		}
	}
}

func TestAskLLM(t *testing.T) {
	fake := &llm.Fake{Reply: "```json\n{\"kind\": \"next_step\", \"step\": \"schedule\", \"ask\": \"Escolha um horário\", \"deadline\": \"\"}\n```"}
	m := Message{Subject: "Globex", Text: "Olá, escolha um horário para conversarmos.",
		Links: []Link{{Text: "Horários", URL: "https://calendly.com/globex/30"}}}
	v, err := AskLLM(context.Background(), fake, m)
	if err != nil || v.Kind != KindNextStep || v.Step != StepSchedule || v.Link != "https://calendly.com/globex/30" || v.By != "llm" {
		t.Fatalf("AskLLM = %+v, %v", v, err)
	}
	call := fake.Calls()[0]
	if !strings.Contains(call.Prompt, "Subject: Globex") || strings.Contains(call.Prompt, "calendly") {
		t.Fatalf("prompt sends more than subject and text: %q", call.Prompt)
	}
	fake.Reply = `{"kind": "maybe"}`
	if _, err := AskLLM(context.Background(), fake, m); err == nil {
		t.Fatal("an unknown kind was accepted")
	}
}

// An e-mail read and dropped is not opened nor sent to the LLM again, unless
// the LLM failed on it; one stored without an application gets linked later.
func TestProcessRemembersWhatItRead(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	day := time.Date(2026, 12, 8, 9, 0, 0, 0, time.Local)
	vague := Message{Folder: "inbox", Sender: "Someone", Address: "no-reply@inhire.app", At: day, Subject: "Novidades", Text: "Conheça a nossa cultura."}
	invite := Message{Folder: "inbox", Sender: "initech@ses-mail.inhire.app", Address: "initech@ses-mail.inhire.app", At: day.Add(time.Hour),
		Subject: "Processo seletivo - Go Developer", Text: "Próxima etapa: responda o teste técnico em até 3 dias."}
	fake := &llm.Fake{Reply: "not json"}
	p := &Processor{Store: s, LLM: fake}
	none := &Linker{}

	sum, err := p.Process(ctx, none, []Message{vague, invite})
	if err != nil || sum.LLMCalls != 1 || sum.New != 1 || sum.Dropped != 0 {
		t.Fatalf("first run %+v, %v", sum, err)
	}
	if len(sum.Alerts) != 1 || sum.Alerts[0].Step != StepTest || sum.Alerts[0].Deadline == "" {
		t.Fatalf("alerts %+v", sum.Alerts)
	}
	if want := p.Wanted(ctx, none); !want(vague) || want(invite) {
		t.Fatal("the e-mail the LLM failed on is opened again, the stored one is not")
	}

	fake.Reply = `{"kind": "other", "step": "", "ask": "", "deadline": ""}`
	if sum, err = p.Process(ctx, none, []Message{vague, invite}); err != nil || sum.LLMCalls != 1 || sum.Known != 1 || len(sum.Alerts) != 0 {
		t.Fatalf("second run %+v, %v", sum, err)
	}
	if p.Wanted(ctx, none)(vague) {
		t.Fatal("a dropped e-mail is opened again")
	}

	id := addJob(t, s, "Initech", "Go Developer", "https://initech.inhire.app/vagas/1", "inhire", store.StatusApplied)
	jobs, err := s.AppliedJobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i, linked := range []int{1, 0} {
		sum, err = p.Process(ctx, &Linker{Jobs: jobs}, []Message{vague, invite})
		if err != nil || sum.LLMCalls != 0 || sum.Dropped != 1 || sum.Known != 1 || sum.Linked != linked {
			t.Fatalf("run %d after the application %+v, %v", i, sum, err)
		}
	}
	stored, err := s.InboxReceivedSince(ctx, day)
	if err != nil || len(stored) != 1 || stored[0].JobID != id || stored[0].Company != "Initech" {
		t.Fatalf("stored %+v, %v", stored, err)
	}
}
