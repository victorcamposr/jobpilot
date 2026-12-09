package inbox

import (
	"testing"

	"github.com/victorcamposr/jobpilot/internal/store"
)

func TestDecide(t *testing.T) {
	globex := &store.AppliedJob{JobID: 1, Company: "Globex", Title: "Backend Engineer (Go)", Status: store.StatusApplied}
	cases := []struct {
		name   string
		m      Message
		job    *store.AppliedJob
		kind   string // Verdict kind expected from Classify
		action string
		reason string
		link   string // confirm: the link to open
	}{
		{
			name: "AI interview to schedule",
			m: Message{Address: "no-reply@globex.example", Subject: "Globex | Agende sua entrevista com a nossa IA",
				Text: "Olá Ana! Você avançou para a próxima etapa da vaga Backend Engineer (Go). A entrevista é feita com a nossa IA e leva 20 minutos. " +
					"Escolha o melhor horário e acesse a entrevista pelo link abaixo.",
				Links: []Link{{Text: "Iniciar entrevista", URL: "https://app.apriora.ai/interview/abc123"}}},
			job: globex, kind: KindNextStep, action: ActOwner, reason: ReasonAIInterview,
		},
		{
			name: "AI interview in English, unknown host",
			m: Message{Address: "talent@hooli.example", Subject: "Next steps: your AI-powered interview with Hooli",
				Text:  "Hi Ana, you have been selected for the next step: an AI interview. You can take it any time this week.",
				Links: []Link{{Text: "Start interview", URL: "https://hooli.example/interview/start?t=1"}}},
			kind: KindNextStep, action: ActOwner, reason: ReasonAIInterview,
		},
		{
			name: "generic push from a large recruiter",
			m: Message{Address: "vagas@outsourcing.example", Subject: "Ana, complete o 1º passo da sua candidatura",
				Text:  "Complete o 1º passo da sua candidatura e aumente suas chances de ser chamado para as próximas etapas. Preencha seu cadastro no nosso portal.",
				Links: []Link{{Text: "Completar cadastro", URL: "https://portal.outsourcing.example/cadastro"}}},
			kind: KindNextStep, action: ActIgnore, reason: ReasonPush,
		},
		{
			name: "the same push with a deadline",
			m: Message{Address: "vagas@outsourcing.example", Subject: "Ana, complete o 1º passo da sua candidatura",
				Text:  "Complete o 1º passo da sua candidatura para seguir no processo. Preencha o formulário até 12/12, depois disso a vaga fecha para você.",
				Links: []Link{{Text: "Preencher formulário", URL: "https://portal.outsourcing.example/form"}}},
			kind: KindNextStep, action: ActOwner, reason: ReasonForm,
		},
		{
			name: "the same push naming the job applied to",
			m: Message{Address: "vagas@globex.example", Subject: "Complete o 1º passo da sua candidatura: Backend Engineer (Go)",
				Text:  "Preencha o questionário da vaga Backend Engineer (Go) para seguir no processo.",
				Links: []Link{{Text: "Responder", URL: "https://globex.example/q"}}},
			job: globex, kind: KindNextStep, action: ActOwner, reason: ReasonForm,
		},
		{
			name: "culture fit test",
			m: Message{Address: "rh@initech.example", Subject: "Convite: teste de fit cultural - Initech",
				Text:  "Olá Ana! Você foi convidada para realizar o nosso teste de fit cultural, a próxima etapa do processo. Leva cerca de 15 minutos.",
				Links: []Link{{Text: "Fazer o teste", URL: "https://initech.example/assessment/fit"}}},
			kind: KindNextStep, action: ActOwner, reason: ReasonCultureTest,
		},
		{
			name: "technical test by a known tool",
			m: Message{Address: "no-reply@us.greenhouse-mail.io", Subject: "Globex: coding challenge",
				Text:  "Next step: please complete the coding challenge within 3 days.",
				Links: []Link{{Text: "Start", URL: "https://app.codesignal.com/test/xyz"}}},
			job: globex, kind: KindNextStep, action: ActOwner, reason: ReasonTechnicalTest,
		},
		{
			name: "Google Form for an hourly gig",
			m: Message{Address: "recruiting@talentfarm.example", Subject: "Remote Python developers, $25/hr, flexible hours",
				Text:  "We are hiring developers to review AI code. Pay is $25/hr. Fill out this Google Form to apply for the next step.",
				Links: []Link{{Text: "Apply", URL: "https://forms.gle/abc123"}}},
			kind: KindNextStep, action: ActIgnore, reason: ReasonGig,
		},
		{
			name: "confirm the e-mail on a hiring platform",
			m: Message{Address: "no-reply@gupy.io", Subject: "Confirme seu e-mail para continuar sua candidatura",
				Text:  "Olá Ana! Para continuar sua candidatura na Globex, confirme seu e-mail clicando no botão abaixo.",
				Links: []Link{{Text: "Ajuda", URL: "https://help.gupy.io/ajuda"}, {Text: "Confirmar e-mail", URL: "https://login.gupy.io/candidates/confirm-email?token=abc"}}},
			kind: KindNextStep, action: ActConfirm, reason: ReasonConfirm, link: "https://login.gupy.io/candidates/confirm-email?token=abc",
		},
		{
			name: "verify the e-mail on the company's own domain",
			m: Message{Address: "careers@mail.globex.example", Subject: "Verify your email address",
				Text:  "Thanks for applying to Backend Engineer (Go). Please verify your email address to finish your application.",
				Links: []Link{{Text: "Verify email", URL: "https://jobs.globex.example/verify?t=9"}}},
			job: globex, kind: KindNextStep, action: ActConfirm, reason: ReasonConfirm, link: "https://jobs.globex.example/verify?t=9",
		},
		{
			name: "confirmation link through a tracker",
			m: Message{Address: "no-reply@globex.example", Subject: "Confirma tu correo electrónico",
				Text:  "Hola Ana, confirma tu correo para continuar con tu postulación.",
				Links: []Link{{Text: "Confirmar", URL: "https://u123.ct.sendgrid.net/ls/click?upn=xyz"}}},
			job: globex, kind: KindNextStep, action: ActOwner, reason: ReasonUnknownLink,
		},
		{
			name: "same domain but not linked to an application",
			m: Message{Address: "no-reply@globex.example", Subject: "Ative sua conta",
				Text:  "Ative sua conta para acompanhar sua candidatura.",
				Links: []Link{{Text: "Ativar conta", URL: "https://globex.example/activate?t=1"}}},
			kind: KindNextStep, action: ActOwner, reason: ReasonUnknownLink,
		},
		{
			name: "password reset is no confirmation",
			m: Message{Address: "no-reply@gupy.io", Subject: "Redefinir sua senha",
				Text:  "Recebemos um pedido para redefinir sua senha. Confirme seu e-mail no link para redefinir a senha.",
				Links: []Link{{Text: "Confirmar", URL: "https://login.gupy.io/reset?t=1"}}},
			kind: KindOther, action: "",
		},
		{
			name: "salary question",
			m: Message{Address: "maria@initech.example", Subject: "Vaga Desenvolvedor Go",
				Text: "Oi Ana, tudo bem? Antes de seguirmos, qual a sua pretensão salarial para a vaga?"},
			kind: KindNextStep, action: ActOwner, reason: ReasonSalary,
		},
		{
			name: "receipt needs nothing",
			m: Message{Address: "no-reply@us.greenhouse-mail.io", Subject: "Thank you for applying to Globex",
				Text: "We have received your application for Backend Engineer (Go)."},
			job: globex, kind: KindConfirmation, action: "",
		},
		{
			name: "job board newsletter",
			m: Message{Address: "news@jobboard.example", Subject: "Newsletter: 10 dicas para sua entrevista",
				Text: "Confira as dicas da semana e agende uma conversa com nossos mentores."},
			kind: KindNextStep, action: ActIgnore, reason: ReasonMarketing,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := Classify(c.m)
			if v.Kind != c.kind {
				t.Fatalf("kind %q (step %q), want %q", v.Kind, v.Step, c.kind)
			}
			a := Decide(c.m, v, Match{Job: c.job})
			if a.Kind != c.action || a.Reason != c.reason {
				t.Fatalf("action %q (%s), want %q (%s); verdict %+v", a.Kind, a.Reason, c.action, c.reason, v)
			}
			if a.Link != c.link {
				t.Fatalf("link %q, want %q", a.Link, c.link)
			}
		})
	}
}

func TestTrustedLink(t *testing.T) {
	cases := []struct {
		link, from string
		linked     bool
		want       bool
	}{
		{"https://login.gupy.io/confirm?t=1", "no-reply@gupy.io", false, true},
		{"https://app.greenhouse.io/verify", "no-reply@us.greenhouse-mail.io", false, true},
		{"https://jobs.globex.com.br/verify", "rh@mail.globex.com.br", true, true},
		{"https://jobs.globex.com.br/verify", "rh@mail.globex.com.br", false, false},
		{"https://other.com.br/verify", "rh@globex.com.br", true, false},
		{"https://evil.example/verify", "someone@gmail.com", true, false},
		{"https://www.linkedin.com/comm/verify", "security@linkedin.com", true, false},
		{"https://gupy.io.evil.example/confirm", "no-reply@gupy.io", false, false},
		{"javascript:alert(1)", "no-reply@gupy.io", false, false},
		{"https://login.gupy.io/unsubscribe", "no-reply@gupy.io", false, false},
	}
	for _, c := range cases {
		if got := TrustedLink(c.link, c.from, c.linked); got != c.want {
			t.Errorf("TrustedLink(%q, %q, %v) = %v", c.link, c.from, c.linked, got)
		}
	}
	for host, want := range map[string]string{"a.b.globex.com.br": "globex.com.br", "mail.globex.io": "globex.io", "globex.io": "globex.io"} {
		if got := baseDomain(host); got != want {
			t.Errorf("baseDomain(%q) = %q", host, got)
		}
	}
}

func TestConfirmPage(t *testing.T) {
	cases := []struct {
		name   string
		s      pageScan
		click  bool
		result string
	}{
		{"confirmed by the link", pageScan{Text: "Your e-mail is verified. You can close this page."}, false, store.ActResultDone},
		{"one confirm button", pageScan{Buttons: []string{"Confirmar e-mail"}, Text: "Clique para confirmar"}, true, store.ActResultOwner},
		{"button and a field", pageScan{Fields: 1, Buttons: []string{"Confirm"}}, false, store.ActResultOwner},
		{"two buttons", pageScan{Buttons: []string{"Confirm", "Cancel"}}, false, store.ActResultOwner},
		{"a page with a menu", pageScan{Buttons: []string{"Menu"}, Text: "Welcome to Globex careers"}, false, store.ActResultDone},
		{"sign in", pageScan{Fields: 2, Buttons: []string{"Entrar"}, Text: "Entre na sua conta"}, false, store.ActResultOwner},
		{"expired", pageScan{Text: "Este link expirou."}, false, store.ActResultOwner},
		{"long button", pageScan{Buttons: []string{"Confirm and answer the questionnaire about your experience"}}, false, store.ActResultOwner},
	}
	for _, c := range cases {
		if got := confirmClick(c.s); got != c.click {
			t.Errorf("%s: confirmClick = %v", c.name, got)
		}
		if got, _ := pageOutcome(c.s); got != c.result {
			t.Errorf("%s: pageOutcome = %q", c.name, got)
		}
	}
}
