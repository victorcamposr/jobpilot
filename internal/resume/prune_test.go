package resume

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// skillsBacked fails when a listed skill has no printed bullet behind it.
// The studying skills at the end of a group (SkillGroup.Learning) are the
// exception: no bullet ever backs them.
func skillsBacked(t *testing.T, d *Doc, when string) {
	t.Helper()
	printed := map[string]bool{}
	for _, e := range append(append([]Entry(nil), d.Experience...), d.Projects...) {
		for _, b := range e.Bullets {
			for _, id := range b.FactIDs {
				printed[id] = true
			}
		}
	}
	for _, g := range d.Skills {
		if len(g.backing) < len(g.Skills) {
			t.Fatalf("%s: group %q lost its backing", when, g.Label)
		}
		for i, s := range g.Skills {
			if i >= len(g.Skills)-g.Learning || slices.Contains(g.filled, s) {
				continue // studying, or topping up a lone skill
			}
			if !slices.ContainsFunc(g.backing[i], func(id string) bool { return printed[id] }) {
				t.Errorf("%s: %s is listed but no printed bullet backs it", when, s)
			}
		}
		if g.Matched > len(g.Skills) {
			t.Errorf("%s: group %q matched %d of %d", when, g.Label, g.Matched, len(g.Skills))
		}
	}
}

func allSkills(d *Doc) string {
	var b strings.Builder
	for _, g := range d.Skills {
		b.WriteString(strings.Join(g.Skills, ", ") + "\n")
	}
	return b.String()
}

// The skills section lists only what the printed bullets back, also after
// the page fit cuts bullets and projects.
func TestSkillsBackedByPrintedBullets(t *testing.T) {
	d, err := Tailor(context.Background(), exampleJob, exampleProfile(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	skillsBacked(t, d, "tailored")
	if !strings.Contains(allSkills(d), "Grafana") {
		t.Fatalf("the project's skills are missing before any cut: %q", allSkills(d))
	}
	for level := 2; level <= 3; level++ {
		d.Shrink(level)
		skillsBacked(t, d, "after shrink")
	}

	// Without the project, its skills go (Grafana and Prometheus only
	// back the project), but for one that keeps a line from listing a
	// lone skill (minGroupSkills).
	d.Projects = nil
	dropped := d.pruneSkills()
	if s := allSkills(d); strings.Contains(s, "Grafana") || !slices.Contains(dropped, "Grafana") {
		t.Errorf("project skills kept after the project was cut: %q (dropped %v)", s, dropped)
	}
	for _, g := range d.Skills {
		if len(g.Skills) < minGroupSkills {
			t.Errorf("group %q lists one skill: %v", g.Label, g.Skills)
		}
		for _, s := range g.filled {
			if slices.Contains(dropped, s) {
				t.Errorf("%s reported dropped and listed", s)
			}
		}
	}
	if !strings.Contains(allSkills(d), "PostgreSQL") {
		t.Errorf("a work skill went with the project: %q", allSkills(d))
	}
	skillsBacked(t, d, "without projects")
}

// A line never lists a lone skill: the group takes the category's other
// skills from the profile, or joins the group before it when the category
// has no other.
func TestLoneSkillGroup(t *testing.T) {
	d := &Doc{Skills: []SkillGroup{
		{Label: "Languages", Skills: []string{"Go", "Python"}, Matched: 1, backing: [][]string{{"a"}, {"a"}}},
		{Label: "Databases", Skills: []string{"MariaDB", "MongoDB", "Redis"}, Matched: 0, backing: [][]string{{"a"}, {"x"}, {"y"}}},
		{Label: "Quality", Skills: []string{"Code review", "Kafka"}, Matched: 1, Learning: 1, backing: [][]string{{"z"}, nil}},
		{Label: "Front-end", Skills: []string{"React"}, Matched: 1, backing: [][]string{{"a"}}},
	}}
	d.Experience = []Entry{{ID: "e", Bullets: []Bullet{{Text: "x", FactIDs: []string{"a"}}}}}
	dropped := d.pruneSkills()
	got := map[string][]string{}
	for _, g := range d.Skills {
		got[g.Label] = g.Skills
	}
	if s := got["Databases"]; len(s) != 2 || s[0] != "MariaDB" || s[1] != "MongoDB" {
		t.Errorf("Databases %v, want MariaDB topped up with MongoDB", s)
	}
	if !slices.Contains(dropped, "Redis") || slices.Contains(dropped, "MongoDB") {
		t.Errorf("dropped %v", dropped)
	}
	// Quality keeps Kafka (studying) and takes Code review back as filler.
	if s := got["Quality"]; !slices.Contains(s, "Code review") || s[len(s)-1] != "Kafka" {
		t.Errorf("Quality %v", s)
	}
	// React has no other skill in its category: it joins the group before.
	if _, ok := got["Front-end"]; ok {
		t.Errorf("lone Front-end group kept: %v", got)
	}
	if s := got["Quality"]; len(d.Skills) != 3 || !slices.Contains(s, "React") || s[len(s)-1] != "Kafka" {
		t.Errorf("React not merged before the studying skill: %v", d.Skills)
	}

	// Two lone groups fuse into one last group.
	d.Skills = []SkillGroup{
		{Label: "Languages", Skills: []string{"Go", "Python"}, Matched: 1, backing: [][]string{{"a"}, {"a"}}},
		{Label: "Architecture", Skills: []string{"Microservices"}, Matched: 1, backing: [][]string{{"a"}}},
		{Label: "Messaging", Skills: []string{"Kafka"}, Learning: 1, backing: [][]string{nil}},
	}
	d.Lang = PT
	d.pruneSkills()
	last := d.Skills[len(d.Skills)-1]
	if len(d.Skills) != 2 || last.Label != "Outros" || !slices.Equal(last.Skills, []string{"Microservices", "Kafka"}) || last.Learning != 1 || last.Matched != 1 {
		t.Errorf("lone groups not fused: %+v", d.Skills)
	}
}
