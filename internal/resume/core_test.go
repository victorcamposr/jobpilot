package resume

import (
	"context"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/source"
)

// The languages and the APIs lead the skills section, and the page fit
// never drops them, even for a job that names neither.
func TestCoreSkillGroupsLeadAndStay(t *testing.T) {
	job := source.Job{
		Title:   "Software Engineer",
		Company: "Example Corp",
		Description: `Requirements
- Docker and Kubernetes
- Redis
- Experience with Kafka`,
	}
	d, err := Tailor(context.Background(), job, exampleProfile(t), Options{Lang: PT})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Linguagens", "Integrações e APIs"}
	check := func(when string) {
		t.Helper()
		if len(d.Skills) < 2 {
			t.Fatalf("%s: %d skill groups", when, len(d.Skills))
		}
		for i, w := range want {
			if d.Skills[i].Label != w {
				t.Fatalf("%s: group %d is %q, want %q (%v)", when, i, d.Skills[i].Label, w, allSkills(d))
			}
		}
	}
	check("tailored")
	for d.Shrink(1) {
	}
	check("after the page fit")
}
