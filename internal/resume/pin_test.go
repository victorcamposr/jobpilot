package resume

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

// pinnedProfile is the example profile with more Go facts than the current
// role's budget and a pinned achievement that names no technology.
func pinnedProfile(t *testing.T) *profile.Profile {
	t.Helper()
	p := exampleProfile(t)
	acme := &p.Experience[0]
	acme.Facts = append([]profile.Fact{
		{ID: "acme-cron", Text: "Merged 40 cron jobs into 6 keeping the same throughput.", Pin: true},
	}, acme.Facts...)
	acme.Facts = append(acme.Facts,
		profile.Fact{ID: "acme-cache", Text: "Wrote the Redis cache layer of the merchant API in Go.", Skills: []string{"Go", "Redis"}},
		profile.Fact{ID: "acme-pg", Text: "Tuned the PostgreSQL queries of the payout reports.", Skills: []string{"PostgreSQL"}},
	)
	return p
}

func factIDs(bs []Bullet) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.FactIDs...)
	}
	return out
}

// A pinned fact that matches nothing still takes a bullet, inside the
// role's budget, and the page fit cuts it last.
func TestPinnedFactKept(t *testing.T) {
	p := pinnedProfile(t)
	d, err := Tailor(context.Background(), exampleJob, p, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ids := factIDs(d.Experience[0].Bullets)
	if len(ids) != maxBulletsCurrent || !slices.Contains(ids, "acme-cron") {
		t.Fatalf("current role bullets %v, want %d with acme-cron", ids, maxBulletsCurrent)
	}
	if ids[len(ids)-1] != "acme-cron" {
		t.Errorf("pinned fact moved ahead of the relevance order: %v", ids)
	}
	for !slices.Equal(factIDs(d.Experience[0].Bullets), []string{"acme-cron"}) {
		if !d.Shrink(3) {
			break
		}
	}
	if ids := factIDs(d.Experience[0].Bullets); len(ids) != 2 || !slices.Contains(ids, "acme-cron") {
		t.Errorf("after the page fit %v, want 2 bullets with acme-cron", ids)
	}

	// Without the pin the same fact is left out.
	p.Experience[0].Facts[0].Pin = false
	d, _ = Tailor(context.Background(), exampleJob, p, Options{})
	if slices.Contains(factIDs(d.Experience[0].Bullets), "acme-cron") {
		t.Errorf("unpinned fact kept: %v", factIDs(d.Experience[0].Bullets))
	}
}

func TestShrinkCutsPinnedLast(t *testing.T) {
	d := &Doc{Experience: []Entry{{Bullets: []Bullet{
		{Text: "a", FactIDs: []string{"a"}, pinned: true},
		{Text: "b", FactIDs: []string{"b"}},
		{Text: "c", FactIDs: []string{"c"}},
		{Text: "d", FactIDs: []string{"d"}, pinned: true},
	}}}}
	d.Shrink(3)
	if got := factIDs(d.Experience[0].Bullets); !slices.Equal(got, []string{"a", "d"}) {
		t.Errorf("level 3 kept %v, want the pinned a and d", got)
	}
}

// The first pinned fact with a number of the most recent role is the
// achievement; project facts never are.
func TestAchievementFact(t *testing.T) {
	p := exampleProfile(t)
	if _, ok := achievementFact(p); ok {
		t.Error("achievement without a pinned fact")
	}
	p.Experience[1].Facts[0].Pin = false
	p.Experience[1].Facts = append(p.Experience[1].Facts, profile.Fact{ID: "globex-50", Text: "Cut 50 manual reports.", Pin: true})
	p.Projects[0].Facts[1].Pin = true
	if f, _ := achievementFact(p); f.ID != "globex-50" {
		t.Errorf("achievement %q, want globex-50 (the current role has none)", f.ID)
	}
	p.Experience[0].Facts[0].Pin = true // no digit
	p.Experience[0].Facts[1].Pin = true // 800 ms to 120 ms
	if f, _ := achievementFact(p); f.ID != "acme-latency" {
		t.Errorf("achievement %q, want acme-latency", f.ID)
	}
}

// The deterministic summary names the achievement after its opening
// sentence and keeps it although its bullet says the same; another pinned
// fact with a number stays out of the summary.
func TestSummaryAchievement(t *testing.T) {
	p := pinnedProfile(t)
	p.Experience[0].Facts[2].Pin = true // acme-latency, also a summary fact
	d, err := Tailor(context.Background(), exampleJob, p, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Summary) < 2 || !d.Summary[0].skillsLine || !slices.Equal(d.Summary[1].FactIDs, []string{"acme-cron"}) {
		t.Fatalf("summary %+v, want the skills sentence then acme-cron", d.Summary)
	}
	for _, b := range d.Summary[2:] {
		if slices.Contains(b.FactIDs, "acme-latency") {
			t.Errorf("second pinned achievement in the summary: %q", b.Text)
		}
	}
	if !slices.Contains(factIDs(d.Experience[0].Bullets), "acme-cron") {
		t.Error("the achievement bullet was dropped")
	}
}

// The model's achievement sentence moves right after the opening one; a
// sentence repeating another pinned fact's number is refused; a summary
// without the achievement gets the fact text.
func TestSummaryAchievementLLM(t *testing.T) {
	p := pinnedProfile(t)
	p.Experience[0].Facts[2].Pin = true // acme-latency
	reply := `{"summary": [
		{"text": "Backend engineer building payment services in Go with PostgreSQL and Redis.", "fact_ids": ["acme-payments", "acme-cache"]},
		{"text": "Cut checkout API latency from 800 ms to 120 ms.", "fact_ids": ["acme-latency"]},
		{"text": "Merged 40 cron jobs into 6 with the same throughput.", "fact_ids": ["acme-cron"]}]}`
	var prompt string
	f := &llm.Fake{Func: func(system, p string) (string, error) {
		if prompt == "" {
			prompt = p
		}
		return reply, nil
	}}
	d, err := Tailor(context.Background(), exampleJob, p, Options{LLM: f})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, `"summary_achievement"`) || !strings.Contains(prompt, `"pinned": true`) {
		t.Error("the request does not mark the pinned facts and the achievement")
	}
	ach := -1
	for i, b := range d.Summary {
		if slices.Contains(b.FactIDs, "acme-latency") {
			t.Errorf("second pinned achievement kept: %q", b.Text)
		}
		if b.Text == "Merged 40 cron jobs into 6 with the same throughput." {
			ach = i
		}
	}
	if ach != 1 {
		t.Errorf("achievement at %d, want 1: %+v", ach, d.Summary)
	}
	refused := false
	for _, r := range d.Rejections {
		refused = refused || strings.Contains(r.Reason, "pinned fact \"acme-latency\"")
	}
	if !refused {
		t.Errorf("no rejection for the second achievement: %+v", d.Rejections)
	}

	reply = `{"summary": [
		{"text": "Backend engineer building payment services in Go with PostgreSQL and Redis.", "fact_ids": ["acme-payments", "acme-cache"]},
		{"text": "Moved the build of 12 services to GitHub Actions and Docker.", "fact_ids": ["acme-ci"]}]}`
	d, _ = Tailor(context.Background(), exampleJob, p, Options{LLM: &llm.Fake{Func: func(string, string) (string, error) { return reply, nil }}})
	if len(d.Summary) < 2 || !d.Summary[1].Original || !slices.Equal(d.Summary[1].FactIDs, []string{"acme-cron"}) {
		t.Errorf("missing achievement not added: %+v", d.Summary)
	}
}

// Dedupe drops a summary sentence that repeats a bullet, but not the
// achievement.
func TestDedupeKeepsAchievement(t *testing.T) {
	tl := &tailor{ach: profile.Fact{ID: "cron", Text: "Merged 40 cron jobs into 6 keeping the same throughput."}}
	d := &Doc{
		Summary: []Bullet{
			{Text: "Merged 40 cron jobs into 6 keeping the same throughput.", FactIDs: []string{"cron"}},
			{Text: "Cut the p99 latency of the checkout API from 800 ms to 120 ms.", FactIDs: []string{"lat"}},
		},
		Experience: []Entry{{Bullets: []Bullet{
			{Text: "Merged 40 cron jobs into 6 keeping the same throughput."},
			{Text: "Cut the p99 latency of the checkout API from 800 ms to 120 ms."},
		}}},
	}
	tl.dedupeSummary(d)
	if len(d.Summary) != 1 || d.Summary[0].FactIDs[0] != "cron" {
		t.Errorf("summary %+v", d.Summary)
	}
}
