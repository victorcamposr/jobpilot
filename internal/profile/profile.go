// Package profile loads and validates the candidate's facts (profile.yaml) and
// the standard answers used to fill application forms (answers.yaml).
//
// The profile is the single source of truth for everything jobpilot says about
// the candidate: every resume bullet in later phases must cite one of its fact
// ids, and every skill must be listed here.
package profile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Evidence says how a skill was used. Work weighs more than a project, and a
// skill still being studied never counts as experience.
type Evidence string

const (
	EvidenceWork     Evidence = "work"
	EvidenceProject  Evidence = "project"
	EvidenceStudying Evidence = "studying"
)

// Valid reports whether e is one of the known evidence levels.
func (e Evidence) Valid() bool {
	switch e {
	case EvidenceWork, EvidenceProject, EvidenceStudying:
		return true
	}
	return false
}

type Profile struct {
	Name       string       `yaml:"name"`
	Headline   string       `yaml:"headline"`
	Location   string       `yaml:"location"`
	Email      string       `yaml:"email"`
	Phone      string       `yaml:"phone"`
	LinkedIn   string       `yaml:"linkedin"`
	GitHub     string       `yaml:"github"`
	Summary    []string     `yaml:"summary"`
	Skills     []Skill      `yaml:"skills"`
	Experience []Experience `yaml:"experience"`
	Projects   []Project    `yaml:"projects"`
	Education  []Education  `yaml:"education"`
	Languages  []Language   `yaml:"languages"`
}

type Skill struct {
	Name     string   `yaml:"name"`
	Aliases  []string `yaml:"aliases"`
	Evidence Evidence `yaml:"evidence"`
	Category string   `yaml:"category"`
}

// Terms returns the skill name followed by its aliases.
func (s Skill) Terms() []string {
	return append([]string{s.Name}, s.Aliases...)
}

type Fact struct {
	ID     string   `yaml:"id"`
	Text   string   `yaml:"text"`
	Skills []string `yaml:"skills"`
}

type Experience struct {
	ID          string `yaml:"id"`
	Company     string `yaml:"company"`
	Title       string `yaml:"title"`
	Start       string `yaml:"start"`
	End         string `yaml:"end"`
	SummaryLine string `yaml:"summary_line"`
	Facts       []Fact `yaml:"facts"`
}

type Project struct {
	ID    string   `yaml:"id"`
	Name  string   `yaml:"name"`
	URL   string   `yaml:"url"`
	Stack []string `yaml:"stack"`
	Start string   `yaml:"start"`
	End   string   `yaml:"end"`
	Facts []Fact   `yaml:"facts"`
}

type Education struct {
	Institution string `yaml:"institution"`
	Course      string `yaml:"course"`
	Start       string `yaml:"start"`
	End         string `yaml:"end"`
	Status      string `yaml:"status"`
}

type Language struct {
	Name  string `yaml:"name"`
	Level string `yaml:"level"`
}

// Skill looks a skill up by name or alias, case-insensitively.
func (p *Profile) Skill(term string) (Skill, bool) {
	key := strings.ToLower(strings.TrimSpace(term))
	for _, s := range p.Skills {
		for _, t := range s.Terms() {
			if strings.ToLower(strings.TrimSpace(t)) == key {
				return s, true
			}
		}
	}
	return Skill{}, false
}

// Facts returns every fact of the profile, experience first, in file order.
func (p *Profile) Facts() []Fact {
	var out []Fact
	for _, e := range p.Experience {
		out = append(out, e.Facts...)
	}
	for _, pr := range p.Projects {
		out = append(out, pr.Facts...)
	}
	return out
}

var monthRe = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// Validate checks the rules the rest of jobpilot relies on and returns every
// problem found, joined.
func (p *Profile) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if strings.TrimSpace(p.Name) == "" {
		bad("name is required")
	}

	terms := map[string]string{}
	for i, s := range p.Skills {
		if strings.TrimSpace(s.Name) == "" {
			bad("skills[%d]: name is required", i)
			continue
		}
		if !s.Evidence.Valid() {
			bad("skill %q: evidence %q is not one of work, project, studying", s.Name, s.Evidence)
		}
		for _, t := range s.Terms() {
			key := strings.ToLower(strings.TrimSpace(t))
			if key == "" {
				bad("skill %q: empty alias", s.Name)
				continue
			}
			if owner, dup := terms[key]; dup && owner != s.Name {
				bad("skill %q: term %q already belongs to skill %q", s.Name, t, owner)
			}
			terms[key] = s.Name
		}
	}

	ids := map[string]string{}
	checkFacts := func(where string, facts []Fact) {
		for i, f := range facts {
			if f.ID == "" {
				bad("%s: facts[%d]: id is required", where, i)
				continue
			}
			if prev, dup := ids[f.ID]; dup {
				bad("%s: fact id %q already used in %s", where, f.ID, prev)
			}
			ids[f.ID] = where
			if strings.TrimSpace(f.Text) == "" {
				bad("%s: fact %q: text is required", where, f.ID)
			}
			for _, sk := range f.Skills {
				if _, ok := terms[strings.ToLower(strings.TrimSpace(sk))]; !ok {
					bad("%s: fact %q: skill %q is not in skills", where, f.ID, sk)
				}
			}
		}
	}
	checkDates := func(where, start, end string, endRequired bool) {
		if !monthRe.MatchString(start) {
			bad("%s: start %q is not YYYY-MM", where, start)
		}
		if end == "" {
			if endRequired {
				bad("%s: end is required", where)
			}
			return
		}
		if !monthRe.MatchString(end) {
			bad("%s: end %q is not YYYY-MM", where, end)
		} else if monthRe.MatchString(start) && end < start {
			bad("%s: end %s is before start %s", where, end, start)
		}
	}

	for i, e := range p.Experience {
		where := fmt.Sprintf("experience[%d]", i)
		if e.ID != "" {
			where = "experience " + e.ID
		}
		if e.Company == "" || e.Title == "" {
			bad("%s: company and title are required", where)
		}
		checkDates(where, e.Start, e.End, false)
		checkFacts(where, e.Facts)
	}
	for i, pr := range p.Projects {
		where := fmt.Sprintf("projects[%d]", i)
		if pr.ID != "" {
			where = "project " + pr.ID
		}
		if pr.Name == "" {
			bad("%s: name is required", where)
		}
		checkDates(where, pr.Start, pr.End, false)
		checkFacts(where, pr.Facts)
	}
	for _, id := range p.Summary {
		if _, ok := ids[id]; !ok {
			bad("summary: fact %q does not exist", id)
		}
	}
	return errors.Join(errs...)
}

// decodeStrict decodes YAML rejecting unknown fields, so a typo in a field
// name is an error instead of a silently empty value.
func decodeStrict(data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return err
	}
	return nil
}

// LoadProfile reads and validates a profile file.
func LoadProfile(path string) (*Profile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p Profile
	if err := decodeStrict(data, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return &p, nil
}
