package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// pendingQuestion is a required question no rule could answer, ready to be
// copied into answers.yaml custom.
type pendingQuestion struct {
	Match    string   `yaml:"match"`
	Answer   string   `yaml:"answer"`
	Question string   `yaml:"question"`
	Options  []string `yaml:"options,omitempty"`
	Jobs     []string `yaml:"jobs"`
}

const questionsHeader = `# Required questions jobpilot could not answer. To answer one, copy its
# match and answer into answers.yaml under custom:, write the answer, and
# delete the entry here. The next apply of the listed jobs uses it.
`

func questionsPath(dir string) string { return filepath.Join(dir, "questions.yaml") }

// questionMatch is the custom regex that matches the question text.
func questionMatch(label string) string {
	l := strings.Join(strings.Fields(label), " ")
	if r := []rune(l); len(r) > 90 {
		l = string(r[:90])
	}
	return "(?i)" + regexp.QuoteMeta(l)
}

// saveQuestions adds the required unanswered questions of a result to
// questions.yaml and returns how many it added or updated.
func saveQuestions(dir string, job store.JobRecord, res apply.Result) (int, error) {
	path := questionsPath(dir)
	var list []pendingQuestion
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return 0, err
	default:
		if err := yaml.Unmarshal(data, &list); err != nil {
			return 0, err
		}
	}
	ref := job.Company + ": " + job.Title + " (#" + itoa(job.ID) + ")"
	n := 0
	for _, q := range res.Unanswered {
		// A file field (resume) is not something answers.yaml can answer.
		if !q.Required || q.Kind == answer.KindFile || strings.TrimSpace(q.Label) == "" {
			continue
		}
		m := questionMatch(q.Label)
		i := -1
		for k := range list {
			if list[k].Match == m {
				i = k
				break
			}
		}
		if i < 0 {
			list = append(list, pendingQuestion{Match: m, Question: q.Label, Options: q.Options})
			i = len(list) - 1
		}
		seen := false
		for _, j := range list[i].Jobs {
			seen = seen || j == ref
		}
		if !seen {
			list[i].Jobs = append(list[i].Jobs, ref)
		}
		n++
	}
	if n == 0 {
		return 0, nil
	}
	out, err := yaml.Marshal(list)
	if err != nil {
		return 0, err
	}
	return n, os.WriteFile(path, append([]byte(questionsHeader), out...), 0o600)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
