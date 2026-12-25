package match

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/victorcamposr/jobpilot/internal/source"
)

// Telling Go the language from "go" the word. Rules, in order:
//
//   - "Golang" (any case) always counts.
//   - Only "Go" counts, never "go"; "GO" counts only in an all-caps line such
//     as a shouted job title.
//   - "Go-to-market", "Go-live" and other hyphenated words do not count,
//     except "Go-based", "Go-lang" and "Go-developer".
//   - A "Go" that opens a sentence followed by a lower-case word ("Go beyond",
//     "Go ahead") is the verb.
//   - Otherwise "Go" counts when it stands alone on a list line ("- Go",
//     "Go, Python"), follows "in", "with", "em", "com" and friends, or has a
//     tech word within four tokens in the same sentence.

var golangRe = regexp.MustCompile(`(?i)golang|\bgo[- ]lang\b`)

var tokenRe = regexp.MustCompile(`[\p{L}\p{N}_#+]+|[^\s\p{L}\p{N}_#+]`)

var goHyphenOK = set("based", "lang", "developer", "developers", "engineer", "engineers", "backend", "service", "services")

// Words that, near a capitalized "Go", make it the language.
var techContext = set(
	"python", "java", "rust", "node", "nodejs", "js", "kotlin", "ruby", "php", "c", "c#", "c++", "elixir",
	"scala", "typescript", "javascript", "erlang", "clojure", "haskell", "swift", "zig",
	"developer", "developers", "engineer", "engineers", "engineering", "backend", "back", "dev", "devs",
	"desenvolvedor", "desenvolvedora", "desenvolvedores", "desarrollador", "desarrolladora", "engenheiro",
	"engenheira", "engenheiros", "ingeniero", "programador", "programadora", "programming", "programação",
	"software", "sre", "platform", "plataforma",
	"language", "languages", "linguagem", "linguagens", "lenguaje", "lang",
	"experience", "experiência", "experiencia", "proficiency", "proficient", "proficiência", "fluency",
	"conhecimento", "conhecimentos", "knowledge", "skills", "stack", "code", "codebase", "coding", "written",
	"escrito", "escrita", "escritos", "idiomatic", "idiomático", "goroutines", "goroutine", "channels",
	"concurrency", "microservices", "microsserviços", "microserviços", "services", "serviços", "api", "apis",
	"grpc", "kubernetes", "docker", "kafka", "postgresql", "postgres", "sql", "redis", "aws", "gcp",
	"gin", "echo", "fiber", "years", "anos", "sólida", "sólido", "solid", "strong", "hands", "backend-heavy",
)

// After "Go" at the start of a sentence, these lower-case words still mean
// the language ("Go is our main language", "Go and Python").
var goSentenceOK = set("is", "and", "or", "e", "ou", "é", "com", "with", "developer", "developers", "engineer",
	"engineers", "backend", "services", "microservices", "lang", "programming", "code")

// Words right before "Go" that make it the language.
var goPrepositions = set("in", "with", "using", "em", "com", "usando", "utilizando", "en", "con", "of", "de", "like", "como")

var sentenceEnd = set(".", "!", "?", ";")

func set(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// HasGo reports whether the job asks for Go, and the line that shows it.
func HasGo(j source.Job) (bool, string) {
	if ok, ev := goIn(j.Title); ok {
		return true, "title: " + ev
	}
	for _, t := range j.Tags {
		if strings.EqualFold(strings.TrimSpace(t), "go") {
			return true, "tag: " + t
		}
		if ok, _ := goIn(t); ok {
			return true, "tag: " + t
		}
	}
	if ok, ev := goIn(j.Description); ok {
		return true, ev
	}
	return false, ""
}

// goIn looks for Go the language in text and returns the line where it was
// found, shortened.
func goIn(text string) (bool, string) {
	for _, line := range strings.Split(text, "\n") {
		if loc := golangRe.FindStringIndex(line); loc != nil {
			return true, snippet(line, loc[0])
		}
		if !strings.Contains(line, "Go") && !strings.Contains(line, "GO") {
			continue
		}
		if ok, at := goInLine(line); ok {
			return true, snippet(line, at)
		}
	}
	return false, ""
}

// goInLine reports whether the line names Go and the byte offset of it.
func goInLine(line string) (bool, int) {
	idx := tokenRe.FindAllStringIndex(line, -1)
	toks := make([]string, len(idx))
	for i, loc := range idx {
		toks[i] = line[loc[0]:loc[1]]
	}
	shouting := isShouting(line)
	for i, tok := range toks {
		at := idx[i][0]
		if tok != "Go" && !(tok == "GO" && shouting) {
			continue
		}
		next := func(k int) string {
			if i+k < len(toks) {
				return toks[i+k]
			}
			return ""
		}
		prev := ""
		if i > 0 {
			prev = toks[i-1]
		}
		if strings.EqualFold(next(1), "to") && strings.EqualFold(next(2), "market") {
			continue
		}
		if next(1) == "-" {
			if goHyphenOK[strings.ToLower(next(2))] {
				return true, at
			}
			continue
		}
		// List item: "Go" alone, or followed by a separator, on a bullet line
		// or after a list separator.
		listSep := next(1) == "" || next(1) == "," || next(1) == "/" || next(1) == "(" || next(1) == ")"
		if listSep && (i == 0 || prev == "-" || prev == "*" || prev == "•" || prev == "," || prev == "/" || prev == "(" || prev == ":") {
			return true, at
		}
		if goPrepositions[strings.ToLower(prev)] {
			return true, at
		}
		start := i == 0 || sentenceEnd[prev] || prev == "-" || prev == "*" || prev == "•" || prev == ":"
		if start {
			n := next(1)
			if n != "" && isLowerWord(n) && !goSentenceOK[n] && !techContext[n] {
				continue
			}
		}
		if nearTech(toks, i, 4) {
			return true, at
		}
	}
	return false, 0
}

// nearTech looks for a tech word within n tokens of toks[i], without crossing
// a sentence end.
func nearTech(toks []string, i, n int) bool {
	for k, seen := i-1, 0; k >= 0 && seen < n; k-- {
		if sentenceEnd[toks[k]] {
			break
		}
		if isWord(toks[k]) {
			seen++
			if techContext[strings.ToLower(toks[k])] {
				return true
			}
		}
	}
	for k, seen := i+1, 0; k < len(toks) && seen < n; k++ {
		if sentenceEnd[toks[k]] {
			break
		}
		if isWord(toks[k]) {
			seen++
			if techContext[strings.ToLower(toks[k])] {
				return true
			}
		}
	}
	return false
}

func isWord(s string) bool {
	for _, r := range s {
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	}
	return false
}

func isLowerWord(s string) bool {
	for _, r := range s {
		return unicode.IsLower(r)
	}
	return false
}

// isShouting reports whether a line is written in capitals, like some job
// titles ("SOFTWARE ENGINEER GO PLENO").
func isShouting(line string) bool {
	var up, low int
	for _, r := range line {
		switch {
		case unicode.IsUpper(r):
			up++
		case unicode.IsLower(r):
			low++
		}
	}
	return up >= 4 && low*5 <= up
}

// snippet returns up to about 120 characters of line around byte offset at.
func snippet(line string, at int) string {
	const before, width = 50, 120
	start := max(0, at-before)
	for start > 0 && !utf8.RuneStart(line[start]) {
		start--
	}
	end := min(len(line), start+width)
	for end < len(line) && !utf8.RuneStart(line[end]) {
		end++
	}
	out := strings.TrimSpace(line[start:end])
	if start > 0 {
		out = "..." + out
	}
	if end < len(line) {
		out += "..."
	}
	return out
}
