package inbox

import (
	"strings"
	"testing"
	"time"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name    string
		m       Message
		kind    string
		step    string
		decided bool
		link    string // substring of the chosen link
		ask     string // substring of what is asked
		dl      string // substring of the deadline
	}{
		{
			name: "pt confirmation",
			m: Message{Subject: "Recebemos sua candidatura - Pessoa Desenvolvedora Go",
				Text: "Olá Ana, recebemos sua candidatura para a vaga de Pessoa Desenvolvedora Go na Globex. Caso seu perfil seja selecionado, entraremos em contato para agendar uma entrevista."},
			kind: KindConfirmation, decided: true, // the interview is only promised
		},
		{
			name: "pt rejection that wishes luck in the next steps",
			m: Message{Subject: "Devolutiva - Analista Desenvolvedor",
				Text: "Agradecemos o seu interesse na vaga. Neste momento, seguimos com pessoas que estão mais alinhadas com os desafios da posição. Sucesso nos seus próximos passos!"},
			kind: KindRejection, decided: true,
		},
		{
			name: "pt process closed, with luck in the next steps",
			m: Message{Subject: "Uma mudança no caminho",
				Text: "O processo seletivo foi encerrado e não estamos dando continuidade à seleção para essa posição. Desejamos muito sucesso nos seus próximos passos! 💜"},
			kind: KindRejection, decided: true,
		},
		{
			name: "en confirmation",
			m: Message{Subject: "Thank you for applying to Acme Robotics",
				Text: "Hi Ana, thanks for applying to the Backend Engineer (Go) role. We have received your application and our team will review it."},
			kind: KindConfirmation, decided: true,
		},
		{
			name: "confirmation with an invitation to follow the company",
			m: Message{Subject: "",
				Text: "Hello Ana! Thank you for expressing your interest in joining Globex as a Backend Engineer! We are thrilled to receive your application. " +
					"Over the next few days, our hiring team will carefully review your application. In the meantime, we invite you to explore our journey: stay connected with us online."},
			kind: KindConfirmation, decided: true,
		},
		{
			name: "next steps in the subject that only promise contact",
			m: Message{Subject: "Recebemos sua candidatura - Próximos passos",
				Text: "Olá Ana! Encaminhamos suas informações para nossos clientes, que entrarão em contato diretamente com você para orientar sobre os próximos passos do processo."},
			kind: KindConfirmation, decided: false, // the LLM may confirm
		},
		{
			name: "linkedin sent",
			m:    Message{Address: "jobs-noreply@linkedin.com", Subject: "Ana, sua candidatura foi enviada à Initech", Text: "Sua candidatura foi enviada à Initech"},
			kind: KindConfirmation, decided: true,
		},
		{
			name: "pt rejection",
			m: Message{Subject: "Atualização sobre o processo seletivo",
				Text: "Olá Ana! Agradecemos seu interesse na Hooli. Após análise, optamos por seguir com outros candidatos cujo perfil está mais alinhado à vaga. Desejamos sucesso!"},
			kind: KindRejection, decided: true,
		},
		{
			name: "pt rejection, closer profiles",
			m: Message{Subject: "Temos atualizações sobre o processo seletivo",
				Text: "Olá, Ana. Agradecemos o seu interesse. No momento, optamos por seguir com perfis que possuem uma conexão mais próxima com os desafios desta posição."},
			kind: KindRejection, decided: true,
		},
		{
			name: "en rejection",
			m: Message{Subject: "Your application to Umbrella Pay",
				Text: "Thank you for your interest in Umbrella Pay. Unfortunately, we have decided to move forward with other candidates whose experience more closely matches the role."},
			kind: KindRejection, decided: true,
		},
		{
			name: "soft rejection",
			m: Message{Subject: "Vaga Backend Go",
				Text: "Oi Ana, infelizmente sua candidatura não avançou nesta vaga. Guardaremos seu currículo."},
			kind: KindRejection, decided: true,
		},
		{
			name: "test by link",
			m: Message{Subject: "Globex | Próxima etapa",
				Text:  "Parabéns! Você avançou para a próxima etapa: um teste técnico online. Faça o teste até 15/12. Boa sorte!",
				Links: []Link{{Text: "Descadastrar", URL: "https://mail.example.com/unsubscribe"}, {Text: "Começar o teste", URL: "https://www.hackerrank.com/test/abc123"}}},
			kind: KindNextStep, step: StepTest, decided: true, link: "hackerrank.com/test/abc123", ask: "teste técnico", dl: "15/12",
		},
		{
			name: "schedule",
			m: Message{Subject: "Interview with Acme Robotics",
				Text:  "Hi Ana, we'd like to invite you to a 30 minute interview with our engineering manager. Please pick a time that works for you within 5 days.",
				Links: []Link{{Text: "Pick a time", URL: "https://calendly.com/acme-eng/30min"}}},
			kind: KindNextStep, step: StepSchedule, decided: true, link: "calendly.com", dl: "within 5 days",
		},
		{
			name: "form",
			m: Message{Subject: "Initech: complete seu cadastro",
				Text:  "Olá Ana, para seguir no processo seletivo preencha o formulário abaixo com suas informações.",
				Links: []Link{{Text: "Preencher formulário", URL: "https://forms.gle/xyz"}}},
			kind: KindNextStep, step: StepForm, decided: true, link: "forms.gle",
		},
		{
			name: "document",
			m: Message{Subject: "Próximos passos - Hooli",
				Text: "Ana, você foi selecionada! Para a admissão, envie seus documentos: envie seu RG e comprovante de residência respondendo a este e-mail até sexta."},
			kind: KindNextStep, step: StepDocument, decided: true, dl: "sexta",
		},
		{
			name: "unknown",
			m:    Message{Subject: "Globex", Text: "Olá Ana, tudo bem? Podemos conversar?"},
			kind: KindOther, decided: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := Classify(c.m)
			if v.Kind != c.kind || v.Step != c.step || v.Decided != c.decided {
				t.Fatalf("got %s/%s decided=%v, want %s/%s decided=%v", v.Kind, v.Step, v.Decided, c.kind, c.step, c.decided)
			}
			if c.link != "" && !strings.Contains(v.Link, c.link) {
				t.Errorf("link %q, want %q", v.Link, c.link)
			}
			if c.ask != "" && !strings.Contains(v.Ask, c.ask) {
				t.Errorf("ask %q, want %q", v.Ask, c.ask)
			}
			if c.dl != "" && !strings.Contains(v.Deadline, c.dl) {
				t.Errorf("deadline %q, want %q", v.Deadline, c.dl)
			}
		})
	}
}

func TestActionLinkSkipsFooter(t *testing.T) {
	links := []Link{
		{Text: "", URL: "https://www.linkedin.com/company/globex"},
		{Text: "Unsubscribe", URL: "https://globex.example/unsubscribe?x=1"},
		{Text: "Ver detalhes da etapa", URL: "https://globex.example/etapa/9"},
	}
	if got := ActionLink(links, StepOther); got != "https://globex.example/etapa/9" {
		t.Fatalf("ActionLink = %q", got)
	}
}

func TestParseListDate(t *testing.T) {
	loc := time.UTC
	for in, want := range map[string]string{
		"Ter, 08/12/2026 17:27":  "2026-12-08 17:27",
		"Sáb, 05/12/2026 09:03":  "2026-12-05 09:03",
		"Tue 12/8/2026 5:27 PM":  "2026-12-08 17:27",
		"Mon 12/7/2026 12:05 AM": "2026-12-07 00:05",
	} {
		got, ok := ParseListDate(in, loc)
		if !ok || got.Format("2006-01-02 15:04") != want {
			t.Errorf("%q: %v %v, want %s", in, got, ok, want)
		}
	}
	if _, ok := ParseListDate("Marcar como lido", loc); ok {
		t.Error("a button title parsed as a date")
	}
}

func TestParseRow(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	rw := row{
		Key:    "conv-1",
		Label:  "Não lidos Globex Talent Recebemos sua candidatura 17:27 Olá Ana",
		Text:   "Globex Talent\nRecebemos sua candidatura\nOlá Ana, recebemos…\n17:27",
		Titles: []string{"Marcar como lido", "talent@globex.example", "Sinalizar esta mensagem", "Ter, 08/12/2026 17:27"},
	}
	m, ok := parseRow(rw, now)
	if !ok || !m.Unread || m.Address != "talent@globex.example" || m.Sender != "Globex Talent" ||
		m.Subject != "Recebemos sua candidatura" || m.At.Hour() != 17 || !strings.HasPrefix(m.Text, "Olá Ana") {
		t.Fatalf("parseRow = %+v %v", m, ok)
	}
	rw.Label, rw.Titles[0] = "Globex Talent Recebemos", "Marcar como não lido"
	if m, _ := parseRow(rw, now); m.Unread {
		t.Error("a read row parsed as unread")
	}
}

func TestUnwrap(t *testing.T) {
	in := "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fwww.hackerrank.com%2Ftest%2Fabc&data=x"
	if got := Unwrap(in); got != "https://www.hackerrank.com/test/abc" {
		t.Fatalf("Unwrap = %q", got)
	}
	if got := Unwrap("https://globex.example/a"); got != "https://globex.example/a" {
		t.Fatalf("Unwrap plain = %q", got)
	}
}

func TestFillFromHead(t *testing.T) {
	m := Message{Address: "globex@mail.platform.example", Sender: "globex@mail.platform.example"}
	fillFromHead(&m, "\n\nThanks for applying to Globex\nG\nGlobex Talent<globex@mail.platform.example>\n\nPara:Você\n")
	if m.Subject != "Thanks for applying to Globex" || m.Sender != "Globex Talent" {
		t.Fatalf("fillFromHead = %+v", m)
	}
	m = Message{Subject: "Kept", Sender: "Kept"}
	fillFromHead(&m, "Other\nSomeone<someone@example.com>")
	if m.Subject != "Kept" || m.Sender != "Kept" || m.Address != "someone@example.com" {
		t.Fatalf("fillFromHead overwrote: %+v", m)
	}
}

// A rule's next step needs a hiring context: the marketing of a company
// applied to that offers a call is "other".
func TestNextStepNeedsHiringContext(t *testing.T) {
	promo := Message{
		Address: "no-reply@mail.examplefit.com", Sender: "Example Fit",
		Subject: "Ana, alcance suas metas com um coach de bem-estar!",
		Text:    "Uma ligação introdutória com seu treinador ajuda a montar seu plano. Agende agora e ganhe a primeira semana grátis.",
		Links:   []Link{{Text: "Quero meu coach", URL: "https://www.examplefit.com/coach"}, {Text: "Descadastrar", URL: "https://mail.examplefit.com/unsubscribe"}},
	}
	if v := Classify(promo); v.Kind != KindOther || !v.Decided {
		t.Errorf("marketing call: %s/%s decided=%v, want other", v.Kind, v.Step, v.Decided)
	}
	// "vaga" alone in a newsletter is not enough either.
	jobs := promo
	jobs.Text = "Confira as vagas da semana e agende uma ligação com nosso time."
	if v := Classify(jobs); v.Kind != KindOther {
		t.Errorf("newsletter naming jobs: %s/%s, want other", v.Kind, v.Step)
	}
	// The same sender writing about the application is a step.
	app := promo
	app.Subject = "Sua candidatura na Example Fit"
	app.Text = "Olá Ana, gostaríamos de agendar uma ligação para falar da sua candidatura."
	if v := Classify(app); v.Kind != KindNextStep || v.Step != StepSchedule {
		t.Errorf("call about the application: %s/%s, want next_step/schedule", v.Kind, v.Step)
	}
	// A person's mail naming the job title applied to is a step.
	direct := Message{Address: "maria@examplefit.com", Subject: "Conversa", Text: "Oi Ana, podemos marcar uma ligação sobre Analista de Dados Pleno amanhã?"}
	if v := Classify(direct); v.Kind != KindOther {
		t.Errorf("without the title: %s/%s, want other", v.Kind, v.Step)
	}
	if v := ClassifyFor(direct, "Analista de Dados Pleno"); v.Kind != KindNextStep || v.Step != StepSchedule {
		t.Errorf("with the title: %s/%s, want next_step/schedule", v.Kind, v.Step)
	}
}
