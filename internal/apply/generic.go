package apply

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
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
	// Closed matches the text of a page that says the posting is gone
	// (checked when the form does not render).
	Closed *regexp.Regexp
	// Dropdowns are list pickers that are not a <select>, filled in this
	// order before the first step (a later one may appear only once the
	// one before it is picked).
	Dropdowns []Dropdown
	// Questionnaire runs once the form holds every required answer, before
	// the dry run stops and before the submit: a site whose submit opens a
	// second step (inhire.app's questions) walks it and reports handled.
	Questionnaire func(ctx context.Context, page *rod.Page, c common, in Input, res Result) (Result, bool, error)
	// BeforeStep answers, before the fields of each step, the controls the
	// form engine does not see as questions (inhire.app's checkbox groups
	// and the list pickers of a later tab).
	BeforeStep func(ctx context.Context, fl *filler, s Site) error
}

// Dropdown is a list picker built from divs (react-dropdown-select): a box
// that opens a list with a search input and option buttons.
type Dropdown struct {
	// Box is the control's container; its label is label[for=<Box id>].
	Box string
	// Ask is the question given to the resolver, when the page's label
	// says less than the field means ("País de origem" next to the city is
	// the country of residence).
	Ask string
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
		Name:  "inhire",
		Hosts: []string{".inhire.app"},
		Spec: FormSpec{
			Root: "form:has(#email)",
			// The list pickers hold hidden inputs of their own; Dropdowns
			// fill them. BeforeStep answers the checkbox groups.
			Ignore:   []string{"[aria-hidden='true']", "[data-jp-done]", "[aria-label='Dropdown select']", "[data-component-name='FieldCheckboxGroup']"},
			Box:      "form div[display='flex'], form > div",
			BoxLabel: "label, span",
			Submit:   "form:has(#email) button[type='submit']",
		},
		Ready: "form #email",
		// Some companies add a "2. Diversidade" tab, opened by "Avançar";
		// the submit button ("Continuar inscrição") sits on it.
		Next: regexp.MustCompile(`(?i)^\s*avan[cç]ar\s*$`),
		Dropdowns: []Dropdown{
			{Box: "#country", Ask: "País"},
			// Brazil turns the city text box into a list of its cities.
			{Box: "#districtBr", Ask: "Cidade"},
		},
		Questionnaire: inhireQuestionnaire,
		BeforeStep:    inhireStep,
		// A posting taken off the careers page opens the 404 page even
		// when the public API still lists it as published.
		Closed: regexp.MustCompile(`(?i)link que voc[eê] acessou n[aã]o [eé] v[aá]lido|vaga (foi )?(encerrada|expirada|finalizada)`),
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
		// ".inhire.app" matches every company's subdomain.
		if h == s || (strings.HasPrefix(s, ".") && strings.HasSuffix(h, s)) {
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
	c := common{name: s.Name, spec: spec, ready: s.Ready, blocked: s.Blocked, closed: s.Closed}
	res := Result{Adapter: s.Name, URL: target, Status: StatusFailed}
	if err := navigate(ctx, page, target); err != nil {
		return res, err
	}
	rendering := time.Now()
	if _, err := page.Context(ctx).Timeout(in.renderTimeout()).Element(c.ready); err != nil {
		if ch, _ := checkChallenge(page, true); ch != nil {
			return c.challenged(page, in, res, ch)
		}
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		return res, formMissing(ctx, page, target, c.closed, err)
	}
	res.RenderS = time.Since(rendering).Round(100 * time.Millisecond).Seconds()
	_ = page.Timeout(10*time.Second).WaitDOMStable(time.Second, 0)
	if ch, err := checkChallenge(page, false); err == nil && ch != nil {
		return c.challenged(page, in, res, ch)
	}
	if s.Prepare != nil {
		s.Prepare(page)
		_ = guard.Sleep(ctx, time.Second)
	}

	if len(s.Dropdowns) > 0 {
		fl := newFiller(page, in, &res)
		for _, d := range s.Dropdowns {
			if err := fl.dropdown(ctx, d); err != nil {
				return res, err
			}
		}
	}

	for step := 0; ; step++ {
		if s.BeforeStep != nil {
			if err := s.BeforeStep(ctx, newFiller(page, in, &res), s); err != nil {
				return res, fmt.Errorf("step %d: %w", step+1, err)
			}
		}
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
	if len(missing) == 0 && !submitEnabled(page, spec.Submit) {
		res.Status = StatusNeedsInput
		res.Note = "the submit button stays disabled; the page shows what it wants in the screenshot"
		return res, nil
	}
	if len(missing) > 0 {
		res.Status = StatusNeedsInput
		res.Note = "required questions without an answer: " + strings.Join(missing, "; ")
		return res, nil
	}
	if s.Questionnaire != nil {
		r, handled, err := s.Questionnaire(ctx, page, c, in, res)
		if handled || err != nil {
			return r, err
		}
	}
	if in.DryRun {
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

// submitEnabled reports whether the submit button can be clicked; forms
// that validate as you type keep it disabled until every field holds.
func submitEnabled(page *rod.Page, sel string) bool {
	for try := 0; try < 5; try++ {
		r, err := page.Timeout(3*time.Second).Eval(`(sel) => {
			const b = document.querySelector(sel);
			return !b || !(b.disabled || b.getAttribute('aria-disabled') === 'true');
		}`, sel)
		if err != nil || r.Value.Bool() {
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}

// dropdownOptionsJS lists the options of an open list picker.
const dropdownOptionsJS = `(box) => Array.from(document.querySelectorAll(box + ' [role="option"]'))
	.map(o => (o.getAttribute('aria-label') || o.innerText || '').replace(/\s+/g, ' ').trim())`

// dropdown answers a list picker: it opens the list, types the first part
// of the answer into its search box and picks the matching option. A picker
// that does not show up, an unanswered question or no matching option is
// an unanswered required question.
func (fl *filler) dropdown(ctx context.Context, d Dropdown) error {
	box, err := fl.page.Context(ctx).Timeout(10 * time.Second).Element(d.Box)
	if err != nil {
		// Not every form of the site has it (inhire.app asks some
		// companies' candidates for a CEP instead of country and city);
		// a field the form really wants keeps its submit disabled.
		fl.out.Skipped = append(fl.out.Skipped, Filled{Label: d.Ask, Source: "list picker " + d.Box + " not on this form"})
		return nil
	}
	label := d.Ask
	if r, err := fl.page.Timeout(3*time.Second).Eval(`(id) => {
		const l = document.querySelector('label[for="' + CSS.escape(id) + '"]');
		return l ? l.innerText.replace(/\s+/g, ' ').trim() : '';
	}`, boxID(d.Box)); err == nil && r.Value.Str() != "" {
		label = strings.TrimSpace(strings.TrimSuffix(r.Value.Str(), "*"))
	}
	ask := d.Ask
	if ask == "" {
		ask = label
	}
	a, ok, err := fl.res.Resolve(ctx, answer.Field{Label: ask, Kind: answer.KindText, Required: true})
	if err != nil {
		return err
	}
	// No answer from the question alone: the options may hold one (the
	// "prefer not to say" of a demographic question).
	byOptions := !ok || a.Value == ""
	var opts []string
	unanswered := func(note string) error {
		fl.out.Unanswered = append(fl.out.Unanswered, Question{Label: label, Kind: answer.KindSelect, Required: true, Options: opts, Note: note})
		fl.closeMenus()
		return nil
	}
	if err := fl.pacer.Field(ctx); err != nil {
		return err
	}
	_ = box.ScrollIntoView()
	opener, err := box.Timeout(3 * time.Second).Element(`[aria-label="Dropdown select"]`)
	if err != nil {
		opener = box
	}
	if err := opener.CancelTimeout().Timeout(5*time.Second).Click(proto.InputMouseButtonLeft, 1); err != nil {
		return unanswered("open the list: " + err.Error())
	}
	readOptions := func() error {
		opts = nil
		for try := 0; try < 10 && len(opts) == 0; try++ {
			if err := guard.Sleep(ctx, 500*time.Millisecond); err != nil {
				return err
			}
			if r, err := fl.page.Timeout(3*time.Second).Eval(dropdownOptionsJS, d.Box); err == nil {
				_ = json.Unmarshal([]byte(r.Value.JSON("", "")), &opts)
			}
		}
		return nil
	}
	if byOptions {
		if err := readOptions(); err != nil {
			return err
		}
		if len(opts) == 0 {
			return unanswered("")
		}
		a, ok, err = fl.res.Resolve(ctx, answer.Field{Label: ask, Kind: answer.KindSelect, Required: true, Options: opts})
		if err != nil {
			return err
		}
		if !ok || a.Value == "" {
			return unanswered("")
		}
	}
	// A short list (Sim / Não) has no search box: its options are there.
	if search, err := fl.page.Timeout(3 * time.Second).Element(d.Box + ` input[type="text"]`); err == nil && !byOptions {
		query := strings.TrimSpace(strings.Split(a.Value, ",")[0])
		_ = search.Focus()
		for _, r := range query {
			if err := fl.page.InsertText(string(r)); err != nil {
				return err
			}
			if err := fl.pacer.Keystroke(ctx); err != nil {
				return err
			}
		}
	}
	if !byOptions {
		if err := readOptions(); err != nil {
			return err
		}
	}
	i := pickSuggestion(a.Value, dropdownTexts(opts))
	if i < 0 {
		return unanswered(fmt.Sprintf("no option for %q among %d", a.Value, len(opts)))
	}
	if err := fl.clickListOptionIn(d.Box+` [role="option"]`, optText(fl.page, d.Box, i)); err != nil {
		return unanswered(err.Error())
	}
	_ = guard.Sleep(ctx, time.Second)
	// The picker keeps the choice in a hidden input of its own.
	r, err := fl.page.Timeout(3*time.Second).Eval(`(box) => {
		const i = document.querySelector(box + ' input[tabindex="-1"]');
		return i ? i.value : '';
	}`, d.Box)
	if err != nil || strings.TrimSpace(r.Value.Str()) == "" {
		return unanswered("the pick did not hold")
	}
	fl.out.Filled = append(fl.out.Filled, Filled{Label: label, Value: opts[i], Source: a.Source})
	return nil
}

// optText is the visible text of the i-th option, which clickListOptionIn
// matches.
func optText(page *rod.Page, box string, i int) string {
	r, err := page.Timeout(3*time.Second).Eval(`(box, i) => {
		const o = document.querySelectorAll(box + ' [role="option"]')[i];
		return o ? (o.innerText || o.textContent || '').replace(/\s+/g, ' ').trim() : '';
	}`, box, i)
	if err != nil {
		return ""
	}
	return r.Value.Str()
}

var (
	optCode = regexp.MustCompile(`\s*\([^)]*\)\s*$`)
	optDash = regexp.MustCompile(`\s+-\s+`)
)

// dropdownTexts turns option texts into the shape of a profile answer:
// "Brasil (BR)" -> "Brasil", "Campinas - SP" -> "Campinas, SP".
func dropdownTexts(opts []string) []string {
	out := make([]string, len(opts))
	for i, o := range opts {
		out[i] = optDash.ReplaceAllString(optCode.ReplaceAllString(o, ""), ", ")
	}
	return out
}
