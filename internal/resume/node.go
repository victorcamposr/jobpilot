package resume

import (
	"regexp"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

// TODO: switch to match.HasNode once the match package exports it, so the
// filter and the resume agree on what a Node.js job is.

// nodeRe finds the spellings that always mean Node.js: "Node.js", "NodeJS",
// "Node JS", "NestJS", "Nest.js".
var nodeRe = regexp.MustCompile(`(?i)\bnode\.?\s?js\b|\bnest\.?js\b`)

// nodeWordRe is a bare capitalized "Node", which counts only next to a
// Node.js framework or ecosystem word (Express, npm, TypeScript).
var nodeWordRe = regexp.MustCompile(`\bNode\b`)

var nodeContextRe = regexp.MustCompile(`(?i)\bexpress(\.js|js)?\b|\bnpm\b|\btypescript\b|\bjavascript\b`)

// hasNode reports whether the job asks for Node.js.
func hasNode(j source.Job) bool {
	text := j.Title + "\n" + strings.Join(j.Tags, "\n") + "\n" + j.Description
	if nodeRe.MatchString(text) {
		return true
	}
	for _, t := range j.Tags {
		if strings.EqualFold(strings.TrimSpace(t), "node") {
			return true
		}
	}
	return nodeWordRe.MatchString(text) && nodeContextRe.MatchString(text)
}

// leadLanguages are the profile's back-end languages the headline leads
// with, in this order: the ones the job asks for (Go, then Node.js), or, when
// the job asks for none the profile has, the first the profile has. A skill
// still being studied never leads.
func leadLanguages(p *profile.Profile, j source.Job) []profile.Skill {
	type lang struct {
		names []string // how a profile may name the skill
		asked func(source.Job) bool
	}
	langs := []lang{
		{[]string{"Go", "Golang"}, func(j source.Job) bool { ok, _ := match.HasGo(j); return ok }},
		{[]string{"Node.js", "NodeJS", "Node"}, hasNode},
	}
	var have, asked []profile.Skill
	for _, l := range langs {
		var s profile.Skill
		ok := false
		for _, n := range l.names {
			if s, ok = p.Skill(n); ok {
				break
			}
		}
		if !ok || s.Evidence == profile.EvidenceStudying {
			continue
		}
		have = append(have, s)
		if l.asked(j) {
			asked = append(asked, s)
		}
	}
	if len(asked) > 0 {
		return asked
	}
	if len(have) > 0 {
		return have[:1]
	}
	return nil
}
