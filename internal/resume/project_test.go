package resume

import (
	"context"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/profile"
)

// On a Node.js job the Node.js project wins over one listed first in the
// profile with more facts on other job terms; the page fit keeps it.
func TestProjectOrderFollowsTheJob(t *testing.T) {
	p := nodeProfile(t)
	kube := profile.Project{ID: "kube-tool", Name: "kube-tool", Stack: []string{"Go", "Kubernetes"}, Start: "2024-01", Facts: []profile.Fact{
		{ID: "kube-1", Text: "Wrote a Kubernetes operator in Go that caches its state in Redis.", Skills: []string{"Kubernetes", "Go", "Redis"}},
		{ID: "kube-2", Text: "Packaged the operator with Docker and stored its audit log in PostgreSQL.", Skills: []string{"Docker", "PostgreSQL"}},
		{ID: "kube-3", Text: "Ran the operator tests against PostgreSQL and Redis in Docker.", Skills: []string{"PostgreSQL", "Redis", "Docker"}},
	}}
	node := profile.Project{ID: "node-api", Name: "node-api", Stack: []string{"Node.js"}, Start: "2024-06", Facts: []profile.Fact{
		{ID: "node-1", Text: "Built a small REST API in Node.js for a reading list.", Skills: []string{"Node.js", "REST"}},
	}}
	p.Projects = []profile.Project{kube, node}

	d, err := Tailor(context.Background(), nodeJob, p, Options{Lang: PT})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Projects) == 0 || d.Projects[0].ID != "node-api" {
		var ids []string
		for _, e := range d.Projects {
			ids = append(ids, e.ID)
		}
		t.Fatalf("projects %v, want node-api first", ids)
	}
	for d.Shrink(3) {
	}
	if len(d.Projects) != 1 || d.Projects[0].ID != "node-api" {
		t.Errorf("after the page fit the projects are %+v, want node-api", d.Projects)
	}

	// On a Go job the Go project leads.
	d, _ = Tailor(context.Background(), exampleJob, p, Options{Lang: EN})
	if len(d.Projects) == 0 || d.Projects[0].ID != "kube-tool" {
		t.Errorf("Go job: first project %+v, want kube-tool", d.Projects)
	}
}
