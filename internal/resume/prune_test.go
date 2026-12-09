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
			if i >= len(g.Skills)-g.Learning {
				continue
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
	// back the project).
	d.Projects = nil
	dropped := d.pruneSkills()
	if s := allSkills(d); strings.Contains(s, "Grafana") || strings.Contains(s, "Prometheus") || !slices.Contains(dropped, "Grafana") {
		t.Errorf("project skills kept after the project was cut: %q (dropped %v)", s, dropped)
	}
	if !strings.Contains(allSkills(d), "PostgreSQL") {
		t.Errorf("a work skill went with the project: %q", allSkills(d))
	}
	skillsBacked(t, d, "without projects")
}
