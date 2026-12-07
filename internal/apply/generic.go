package apply

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/guard"
)

// Site is a careers page without an applicant tracking system of its own:
// the form engine fills it from a spec, step by step when the page shows
// one part at a time behind a "Next" button (and may not use <form>).
type Site struct {
	// Name is the platform in settings.yaml (live, daily_caps).
	Name  string
	Hosts []string
	Spec  FormSpec
	// Ready is the selector that shows the first step has rendered.
	Ready string
	// Next matches the text of the button that opens the next step;
	// Submit the text of the final button (when Spec.Submit is empty).
	Next   *regexp.Regexp
	Submit *regexp.Regexp
	// Target turns the posting URL into the application page.
	Target func(raw string) string
	// Prepare runs once the page is ready (dismiss a modal).
	Prepare func(page *rod.Page)
	// Blocked reports a page state that needs the owner after submit
	// (an account that already exists).
	Blocked func(text string) (string, bool)
}

// Sites are the careers pages the Generic adapter knows.
var Sites = []Site{
	{
		Name:  "cloudwalk",
		Hosts: []string{"lp.cloudwalk.io"},
		Spec: FormSpec{
			Root:   "#apply-form",
			Ignore: []string{"[aria-hidden='true']", "[data-jp-done]"},
			// The question is the fieldset's legend (the radiogroup inside
			// holds only the option labels).
			Box:      "#apply-form fieldset",
			BoxLabel: "legend, label",
		},
		Ready:  "#apply-form #full-name",
		Next:   regexp.MustCompile(`(?i)^\s*(next|pr[oó]ximo|continuar|continue)\b`),
		Submit: regexp.MustCompile(`(?i)^\s*(submit|send|apply|enviar|candidatar)`),
	},
	{
		Name:  "jobbol",
		Hosts: []string{"www.jobbol.com.br", "jobbol.com.br"},
		Spec: FormSpec{
			Root: "#formCandidatura",
			// jbcx is a honeypot; the "no resume" panel and the resume
			// source radio stay as the page sets them (attach a file).
			Ignore: []string{"[aria-hidden='true']", "#jbcx", "#painelRelampago", "input[name='origem_curriculo']", "#receberMailing", "[data-jp-done]"},
			Box:    "#formCandidatura > div",
			Submit: "#btnEnviar",
		},
		Ready:  "#formCandidatura #nome",
		Target: jobbolTarget,
		Prepare: func(page *rod.Page) {
			// The city modal on top of the form, and the job alerts
			// opt-in that comes checked (marketing stays unchecked).
			_, _ = page.Timeout(5 * time.Second).Eval(`() => {
				const b = document.getElementById('btnAgoraNao');
				if (b && b.offsetParent !== null) b.click();
				const m = document.getElementById('receberMailing');
				if (m && m.checked) m.click();
			}`)
		},
		Blocked: func(text string) (string, bool) {
			if jobbolHasAccount.MatchString(text) {
				return "jobbol: this e-mail already has an account; sign in to apply", true
			}
			return "", false
		},
	},
}

var jobbolHasAccount = regexp.MustCompile(`(?i)(este e-mail j[aá] tem conta|voc[eê] j[aá] tem conta)`)

// jobbolPosting is /vaga/<id>-<slug>?cidade=<city>.
var jobbolPosting = regexp.MustCompile(`^/vaga/(\d+)`)

// jobbolTarget turns a Jobbol posting into its application page,
// /candidatura/<id>/<city>.
func jobbolTarget(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	m := jobbolPosting.FindStringSubmatch(u.Path)
	city := u.Query().Get("cidade")
	if m == nil || city == "" {
		return raw
	}
	return "https://www.jobbol.com.br/candidatura/" + m[1] + "/" + url.PathEscape(city)
}

// Generic fills one Site.
type Generic struct{ Site Site }

func (g Generic) Name() string { return g.Site.Name }

func (g Generic) Match(raw string) bool {
	h := host(raw)
	for _, s := range g.Site.Hosts {
		if h == s {
			return true
		}
	}
	return false
}

const maxSteps = 6

// markButtonJS marks the visible, enabled button inside the root whose
// text matches the pattern with data-jp-<attr>.
const markButtonJS = `(root, pattern, attr) => {
  document.querySelectorAll('[data-jp-' + attr + ']').forEach(b => b.removeAttribute('data-jp-' + attr));
  const re = new RegExp(pattern, 'i');
  const r = document.querySelector(root) || document.body;
  const b = [...r.querySelectorAll('button, [role="button"], input[type="submit"]')].find(b => {
    const t = (b.innerText || b.value || '').replace(/\s+/g, ' ').trim();
    const rect = b.getBoundingClientRect();
    return re.test(t) && !b.disabled && rect.width > 0 && rect.height > 0;
  });
  if (!b) return false;
  b.setAttribute('data-jp-' + attr, '1');
  return true;
}`

// goPattern turns a Go regexp into a JavaScript one (drops the (?i) flag;
// the script matches case-insensitively).
func goPattern(re *regexp.Regexp) string { return strings.TrimPrefix(re.String(), "(?i)") }

func markButton(page *rod.Page, root string, re *regexp.Regexp, attr string) bool {
	if re == nil {
		return false
	}
	r, err := page.Timeout(5*time.Second).Eval(markButtonJS, root, goPattern(re), attr)
	return err == nil && r.Value.Bool()
}

// doneJS marks the controls of a finished step, so the next step does not
// fill them again.
const doneJS = `(root) => {
  const r = document.querySelector(root) || document.body;
  r.querySelectorAll('[data-jp], [data-jp-opt]').forEach(el => {
    el.setAttribute('data-jp-done', '1');
    // The next Discover numbers its fields from 0 again.
    el.removeAttribute('data-jp');
    el.removeAttribute('data-jp-opt');
  });
}`

func (g Generic) Apply(ctx context.Context, page *rod.Page, in Input) (Result, error) {
	s := g.Site
	target := in.Job.ApplyURL
	if s.Target != nil {
		target = s.Target(target)
	}
	spec := s.Spec
	if spec.Submit == "" {
		spec.Submit = "[data-jp-submit]"
	}
	c := common{name: s.Name, spec: spec, ready: s.Ready, blocked: s.Blocked}
	res := Result{Adapter: s.Name, URL: target, Status: StatusFailed}
	if err := navigate(ctx, page, target); err != nil {
		return res, err
	}
	if _, err := page.Context(ctx).Timeout(25 * time.Second).Element(c.ready); err != nil {
		if ch, _ := checkChallenge(page, true); ch != nil {
			return c.challenged(page, in, res, ch)
		}
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		return res, fmt.Errorf("form did not render on %s (closed posting?): %w", target, err)
	}
	_ = page.Timeout(10*time.Second).WaitDOMStable(time.Second, 0)
	if ch, err := checkChallenge(page, false); err == nil && ch != nil {
		return c.challenged(page, in, res, ch)
	}
	if s.Prepare != nil {
		s.Prepare(page)
		_ = guard.Sleep(ctx, time.Second)
	}

	for step := 0; ; step++ {
		st := spec
		st.AllowEmpty = step > 0
		if err := FillForm(ctx, page, st, in, &res); err != nil {
			_ = saveScreenshot(page, in.Screenshot)
			res.Screenshot = in.Screenshot
			return res, fmt.Errorf("step %d: %w", step+1, err)
		}
		if len(requiredMissing(res)) > 0 || !markButton(page, spec.Root, s.Next, "next") {
			break
		}
		if step+1 >= maxSteps {
			return res, fmt.Errorf("more than %d steps", maxSteps)
		}
		_ = guard.Sleep(ctx, 2*time.Second) // uploads
		_, _ = page.Timeout(5*time.Second).Eval(doneJS, spec.Root)
		btn, err := page.Timeout(5 * time.Second).Element(`[data-jp-next]`)
		if err != nil {
			return res, err
		}
		_ = btn.ScrollIntoView()
		if err := btn.CancelTimeout().Timeout(5*time.Second).Click(proto.InputMouseButtonLeft, 1); err != nil {
			return res, fmt.Errorf("next step: %w", err)
		}
		_ = guard.Sleep(ctx, 2*time.Second)
		_ = page.Timeout(10*time.Second).WaitDOMStable(time.Second, 0)
		if ch, err := checkChallenge(page, false); err == nil && ch != nil {
			return c.challenged(page, in, res, ch)
		}
		// Still on the same step: the page refused it (a field it wants).
		if markButton(page, spec.Root, s.Next, "next") && !hasNewFields(page, spec) {
			_ = saveScreenshot(page, in.Screenshot)
			res.Screenshot = in.Screenshot
			res.Status = StatusNeedsInput
			res.Note = fmt.Sprintf("step %d did not open; the page shows what it wants in the screenshot", step+2)
			return res, nil
		}
	}

	if spec.Submit == "[data-jp-submit]" && !markButton(page, spec.Root, s.Submit, "submit") && len(requiredMissing(res)) == 0 {
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		return res, fmt.Errorf("no submit button on the last step")
	}
	_ = guard.Sleep(ctx, 2*time.Second)
	if err := saveScreenshot(page, in.Screenshot); err != nil {
		return res, err
	}
	res.Screenshot = in.Screenshot
	saveFormHTML(page, spec.Root, in.Screenshot)
	missing := requiredMissing(res)
	switch {
	case len(missing) > 0:
		res.Status = StatusNeedsInput
		res.Note = "required questions without an answer: " + strings.Join(missing, "; ")
		return res, nil
	case in.DryRun:
		res.Status = StatusDryRunOK
		return res, nil
	}
	return c.submit(ctx, page, in, res)
}

// hasNewFields reports whether the page shows controls not filled yet.
func hasNewFields(page *rod.Page, spec FormSpec) bool {
	fields, err := Discover(page, spec)
	return err == nil && len(fields) > 0
}
