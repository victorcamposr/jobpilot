package apply

import (
	"fmt"
	"regexp"
	"strings"
)

// Run logs outlive the run and get pasted around, so the printed answers hide
// who the candidate is. The store keeps the values as they were sent.

// privateSourceRe names the answer rules that only produce personal data.
var privateSourceRe = regexp.MustCompile(`(?i)^(profile( |$)|linkedin account e-mail|answers\.yaml cpf|salary|mailbox)`)

// privateLabelRe finds questions whose answer is a document, a contact, an
// address, a birth date, pay or a protected trait, whatever rule answered.
var privateLabelRe = regexp.MustCompile(`(?i)\b(cpf|rg|cnpj|cep|ssn|passport|passaporte|documento?|identidade|` +
	`e-?mails?|phone|mobile|celular|telefone|tel[eé]fono|whatsapp|` +
	`(full|first|last) name|nome completo|sobrenome|(mailing|home|street) address|endere[cç]o|zip|postal|` +
	`birth|nascimento|sal[aá]rio|salarial|salar(y|ies)|compensation|remunera[cç][aã]o|pretens[aã]o|fonte de renda|` +
	`gender|g[eê]nero|race|ra[cç]a|ethnicity|etnia|orienta[cç][aã]o sexual|sexual orientation|defici[eê]ncia|disability)`)

// privateValueRes find personal data inside any other text. The CPF comes
// before the phone: eleven bare digits fit both.
var privateValueRes = []*regexp.Regexp{
	regexp.MustCompile(`\b\d{3}\.?\d{3}\.?\d{3}-?\d{2}\b`),
	regexp.MustCompile(`[\w.+-]+@[\w-]+(\.[\w-]+)+`),
	regexp.MustCompile(`(\+?55[ -]?)?\(?\b\d{2}\)?[ -]?9\d{4}[ -]?\d{4}\b`),
	regexp.MustCompile(`(?i)linkedin\.com/in/[^\s"'<>)]+`),
	regexp.MustCompile(`(?i)(R\$|US\$|\bBRL|\bUSD) ?\d[\d.,]*k?`),
}

// openValueRe are answers that identify nobody and tell whether the engine
// picked the right option.
var openValueRe = regexp.MustCompile(`(?i)^(yes|no|sim|n[aã]o|checked|unchecked|\(left empty\)|file .*|\**)$`)

// Masked is the value as a log may show it.
func (f Filled) Masked() string {
	v := strings.TrimSpace(f.Value)
	if !openValueRe.MatchString(v) && (privateSourceRe.MatchString(f.Source) || privateLabelRe.MatchString(f.Label)) {
		return fmt.Sprintf("[masked, %d chars]", len([]rune(v)))
	}
	return MaskText(v)
}

// MaskText hides documents, contacts and amounts of money inside a text.
func MaskText(s string) string {
	for _, re := range privateValueRes {
		s = re.ReplaceAllString(s, "[masked]")
	}
	return s
}
