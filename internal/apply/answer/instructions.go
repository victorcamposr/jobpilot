package answer

import (
	"regexp"
	"strings"
)

// Instruction is a request hidden in a job description for applicants who
// read it to the end: "mention the word X", "add the tag Y to your
// application". The token goes into the cover letter or free-text field.
type Instruction struct {
	Token    string `json:"token"`
	Sentence string `json:"sentence"`
}

const quoted = `["“'‘«]([^"”'’»\n]{1,60})["”'’»]`

var instructionRes = []*regexp.Regexp{
	// mention/include/use/write the word "X"
	regexp.MustCompile(`(?i)\b(?:mention|include|use|write|add|type|put|say|insert|start (?:your|the) (?:application|cover letter|message|answer|subject)(?: line)? with)\b[^.\n]{0,60}?\b(?:the )?(?:keyword|key word|code ?word|codeword|secret word|word|phrase|term|tag|hashtag|emoji|password)s?\b\s*(?:of\s+)?[:\-]?\s*` + quoted),
	regexp.MustCompile(`(?i)\b(?:mention|include|use|write|add|type|put|say|insert)\b[^.\n]{0,40}?\b(?:the )?(?:keyword|code ?word|codeword|secret word|word|term|tag|hashtag|password)\s*[:\-]?\s*([#]?[\p{L}\p{N}_\-]{2,40})`),
	regexp.MustCompile(`(?i)\b(?:start|begin) (?:your|the) (?:application|cover letter|message|answer|email|subject(?: line)?)\b[^.\n]{0,20}?\bwith\s*[:\-]?\s*` + quoted),
	// Portuguese: mencione / inclua / escreva / coloque / use a palavra "X"
	regexp.MustCompile(`(?i)\b(?:mencione|inclua|escreva|coloque|use|utilize|adicione|cite|digite|insira|informe)\b[^.\n]{0,60}?\b(?:a |o )?(?:palavra-chave|palavra chave|palavra|frase|c[oó]digo|termo|tag|hashtag|emoji|senha)s?\b\s*(?:secreta\s*)?[:\-]?\s*` + quoted),
	regexp.MustCompile(`(?i)\b(?:mencione|inclua|escreva|coloque|use|utilize|adicione|cite|digite|insira)\b[^.\n]{0,40}?\b(?:a |o )?(?:palavra-chave|palavra chave|palavra|c[oó]digo|termo|tag|hashtag|senha)\s*(?:secreta\s*)?[:\-]?\s*([#]?[\p{L}\p{N}_\-]{2,40})`),
	regexp.MustCompile(`(?i)\b(?:comece|inicie)\b[^.\n]{0,40}?\bcom\s*(?:a palavra\s*)?[:\-]?\s*` + quoted),
}

// stop words a bare-word pattern may catch by mistake ("use the word below").
var instructionStop = regexp.MustCompile(`(?i)^(below|above|abaixo|acima|in|on|at|to|the|a|o|na|no|em|que|of|de|from|for|para|your|sua|seu|and|e)$`)

var sentenceSplit = regexp.MustCompile(`[.!?\n]`)

// FindInstructions returns the hidden applicant instructions of a job
// description, without duplicates.
func FindInstructions(description string) []Instruction {
	var out []Instruction
	seen := map[string]bool{}
	for _, re := range instructionRes {
		for _, loc := range re.FindAllStringSubmatchIndex(description, -1) {
			tok := strings.TrimSpace(description[loc[2]:loc[3]])
			tok = strings.Trim(tok, ".,;:!?")
			if tok == "" || instructionStop.MatchString(tok) || seen[strings.ToLower(tok)] {
				continue
			}
			seen[strings.ToLower(tok)] = true
			out = append(out, Instruction{Token: tok, Sentence: sentenceAround(description, loc[0], loc[1])})
		}
	}
	return out
}

func sentenceAround(s string, start, end int) string {
	from := 0
	if idx := sentenceSplit.FindAllStringIndex(s[:start], -1); len(idx) > 0 {
		from = idx[len(idx)-1][1]
	}
	to := len(s)
	if loc := sentenceSplit.FindStringIndex(s[end:]); loc != nil {
		to = end + loc[1]
	}
	return strings.TrimSpace(s[from:to])
}
