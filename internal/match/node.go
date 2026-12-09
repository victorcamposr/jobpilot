package match

import (
	"regexp"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/source"
)

// Telling Node.js the runtime from "node" the word. Rules, in order:
//
//   - "Node.js", "NodeJS", "Node JS", "node-js" and "NestJS" (any case)
//     always count.
//   - A bare "Node" counts only capitalized ("NODE" only in an all-caps
//     line), never as "node" or "nodes".
//   - It does not count when an infrastructure word ("cluster", "Kubernetes",
//     "pool", "graph") is within four words in the same sentence: "a
//     Kubernetes Node", "Node pools".
//   - Otherwise it counts when it stands alone on a list line ("- Node",
//     "Node, Python"), follows "with", "em", "com" and friends, or has a
//     JavaScript or back-end word within four words in the same sentence.

var nodeRe = regexp.MustCompile(`(?i)\bnode[\s.\-]?js\b|\bnest[.\-]?js\b`)

// Words that, near a capitalized "Node", make it the runtime.
var nodeContext = set(
	"javascript", "typescript", "js", "ts", "express", "nestjs", "nest", "fastify", "koa", "npm", "yarn",
	"react", "next", "vue", "angular", "deno", "bun", "python", "java", "go", "golang", "php", "ruby",
	"developer", "developers", "engineer", "engineers", "backend", "back", "dev", "devs", "fullstack", "full",
	"desenvolvedor", "desenvolvedora", "desenvolvedores", "desarrollador", "desarrolladora", "programador",
	"programadora", "engenheiro", "engenheira", "software", "api", "apis", "rest", "graphql",
	"microservices", "microsserviços", "microserviços", "stack", "experience", "experiência", "experiencia",
	"conhecimento", "conhecimentos", "knowledge", "proficiency", "skills", "anos", "years",
	"language", "languages", "linguagem", "linguagens", "runtime",
)

// Words that make a nearby "Node" a machine or a graph vertex.
var nodeInfra = set(
	"cluster", "clusters", "kubernetes", "k8s", "eks", "gke", "aks", "pool", "pools", "graph", "graphs",
	"tree", "trees", "network", "networks", "rede", "blockchain", "validator", "validators", "worker",
	"workers", "master", "replica", "replicas", "shard", "shards", "nó", "nós", "vertex", "edge", "edges",
	"hadoop", "spark", "elasticsearch", "cassandra",
)

// HasNode reports whether the job asks for Node.js, and the line that shows
// it.
func HasNode(j source.Job) (bool, string) {
	if ok, ev := nodeIn(j.Title); ok {
		return true, "title: " + ev
	}
	for _, t := range j.Tags {
		if strings.EqualFold(strings.TrimSpace(t), "node") {
			return true, "tag: " + t
		}
		if ok, _ := nodeIn(t); ok {
			return true, "tag: " + t
		}
	}
	if ok, ev := nodeIn(j.Description); ok {
		return true, ev
	}
	return false, ""
}

// nodeIn looks for Node.js in text and returns the line where it was found,
// shortened.
func nodeIn(text string) (bool, string) {
	for _, line := range strings.Split(text, "\n") {
		if loc := nodeRe.FindStringIndex(line); loc != nil {
			return true, snippet(line, loc[0])
		}
		if !strings.Contains(line, "Node") && !strings.Contains(line, "NODE") {
			continue
		}
		if ok, at := nodeInLine(line); ok {
			return true, snippet(line, at)
		}
	}
	return false, ""
}

// nodeInLine reports whether the line names a bare "Node" as the runtime and
// the byte offset of it.
func nodeInLine(line string) (bool, int) {
	idx := tokenRe.FindAllStringIndex(line, -1)
	toks := make([]string, len(idx))
	for i, loc := range idx {
		toks[i] = line[loc[0]:loc[1]]
	}
	shouting := isShouting(line)
	for i, tok := range toks {
		if tok != "Node" && !(tok == "NODE" && shouting) {
			continue
		}
		if near(toks, i, 4, nodeInfra) {
			continue
		}
		next, prev := "", ""
		if i+1 < len(toks) {
			next = toks[i+1]
		}
		if i > 0 {
			prev = toks[i-1]
		}
		listSep := next == "" || next == "," || next == "/" || next == "(" || next == ")"
		if listSep && (i == 0 || prev == "-" || prev == "*" || prev == "•" || prev == "," || prev == "/" || prev == "(" || prev == ":") {
			return true, idx[i][0]
		}
		if goPrepositions[strings.ToLower(prev)] || near(toks, i, 4, nodeContext) {
			return true, idx[i][0]
		}
	}
	return false, 0
}

// near looks for a word of words within n words of toks[i], without crossing
// a sentence end.
func near(toks []string, i, n int, words map[string]bool) bool {
	for _, step := range []int{-1, 1} {
		for k, seen := i+step, 0; k >= 0 && k < len(toks) && seen < n; k += step {
			if sentenceEnd[toks[k]] {
				break
			}
			if isWord(toks[k]) {
				seen++
				if words[strings.ToLower(toks[k])] {
					return true
				}
			}
		}
	}
	return false
}
