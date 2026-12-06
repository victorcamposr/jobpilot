package apply

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/guard"
)

// common holds what the three hosted-form adapters share.
type common struct {
	name string
	spec FormSpec
	// ready is the selector that shows the form has rendered.
	ready string
}

var (
	greenhouseSpec = FormSpec{
		Root:     "#application-form, form#application_form",
		Ignore:   []string{".g-recaptcha-response", "[name='g-recaptcha-response']", ".iti__country-container", "[aria-hidden='true']"},
		Box:      "fieldset, .field-wrapper, .question, .select",
		BoxLabel: "legend, label",
		Submit:   "#application-form button[type='submit'], form#application_form [type='submit']",
	}
	leverSpec = FormSpec{
		Root:      "#application-form",
		Ignore:    []string{"#hcaptchaSubmitBtn", "[name='h-captcha-response']", "[name='g-recaptcha-response']", ".h-captcha"},
		Box:       ".application-question",
		BoxLabel:  ".application-label",
		WrapLabel: ".application-label",
		// The location box clears free text: a suggestion must be picked.
		Autocomplete: "#location-input, .location-input",
		Suggestions:  ".dropdown-results > div",
		Submit:       "#btn-submit",
	}
	ashbySpec = FormSpec{
		Root:     ".ashby-application-form-container",
		Ignore:   []string{".ashby-application-form-autofill-uploader", "[class*='autofillPane']", "[name='g-recaptcha-response']"},
		Box:      "[data-field-path], .ashby-application-form-field-entry",
		BoxLabel: ".ashby-application-form-question-title, label",
		Buttons:  "[class*='yesno'], [class*='yesNo']",
		Submit:   ".ashby-application-form-submit-button",
	}
)

// Greenhouse fills job-boards.greenhouse.io forms (and the
// boards.greenhouse.io embed, which redirects there).
type Greenhouse struct{}

func (Greenhouse) Name() string { return "greenhouse" }

func (Greenhouse) Match(raw string) bool {
	h := host(raw)
	if strings.HasSuffix(h, "greenhouse.io") {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && u.Query().Get("gh_jid") != ""
}

func (g Greenhouse) Apply(ctx context.Context, page *rod.Page, in Input) (Result, error) {
	c := common{name: g.Name(), spec: greenhouseSpec, ready: "#application-form, form#application_form"}
	target := in.Job.ApplyURL
	if !strings.HasSuffix(host(target), "greenhouse.io") {
		// A company careers page with ?gh_jid=: the form is in an iframe.
		src, err := embedSource(ctx, page, target, "#grnhse_iframe, iframe[src*='greenhouse.io']")
		if err != nil {
			return Result{Adapter: g.Name(), URL: target, Status: StatusFailed}, err
		}
		target = src
	}
	return c.run(ctx, page, in, target)
}

// Lever fills jobs.lever.co/<company>/<id>/apply.
type Lever struct{}

func (Lever) Name() string { return "lever" }

func (Lever) Match(raw string) bool { return strings.HasSuffix(host(raw), "lever.co") }

func (l Lever) Apply(ctx context.Context, page *rod.Page, in Input) (Result, error) {
	c := common{name: l.Name(), spec: leverSpec, ready: "#application-form"}
	return c.run(ctx, page, in, withSuffix(in.Job.ApplyURL, "/apply"))
}

// Ashby fills jobs.ashbyhq.com/<company>/<id>/application.
type Ashby struct{}

func (Ashby) Name() string { return "ashby" }

func (Ashby) Match(raw string) bool { return host(raw) == "jobs.ashbyhq.com" }

func (a Ashby) Apply(ctx context.Context, page *rod.Page, in Input) (Result, error) {
	c := common{name: a.Name(), spec: ashbySpec, ready: ".ashby-application-form-container [data-field-path]"}
	return c.run(ctx, page, in, withSuffix(in.Job.ApplyURL, "/application"))
}

// withSuffix appends the form path to a posting URL (no query, no
// trailing slash), unless it is already there.
func withSuffix(raw, suffix string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	p := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(p, suffix) {
		p += suffix
	}
	u.Path, u.RawPath, u.Fragment = p, "", ""
	return u.String()
}

func embedSource(ctx context.Context, page *rod.Page, target, sel string) (string, error) {
	if err := navigate(ctx, page, target); err != nil {
		return "", err
	}
	el, err := page.Context(ctx).Timeout(20 * time.Second).Element(sel)
	if err != nil {
		return "", fmt.Errorf("no embedded form on %s: %w", target, err)
	}
	src, err := el.Attribute("src")
	if err != nil || src == nil || *src == "" {
		return "", fmt.Errorf("embedded form without src on %s", target)
	}
	return *src, nil
}

func navigate(ctx context.Context, page *rod.Page, target string) error {
	p := page.Context(ctx).Timeout(45 * time.Second)
	if err := p.Navigate(target); err != nil {
		return fmt.Errorf("open %s: %w", target, err)
	}
	if err := p.WaitLoad(); err != nil {
		return fmt.Errorf("load %s: %w", target, err)
	}
	return nil
}

// run opens the form, fills it, screenshots it and (live only) submits.
func (c common) run(ctx context.Context, page *rod.Page, in Input, target string) (Result, error) {
	res := Result{Adapter: c.name, URL: target, Status: StatusFailed}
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
	if ch, err := checkChallenge(page, true); err == nil && ch != nil {
		return c.challenged(page, in, res, ch)
	}

	if err := FillForm(ctx, page, c.spec, in, &res); err != nil {
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		return res, err
	}
	// Let uploads settle (some forms parse the resume) before the picture.
	_ = guard.Sleep(ctx, 2*time.Second)
	if ch, err := checkChallenge(page, false); err == nil && ch != nil {
		return c.challenged(page, in, res, ch)
	}
	if err := saveScreenshot(page, in.Screenshot); err != nil {
		return res, err
	}
	res.Screenshot = in.Screenshot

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

func requiredMissing(r Result) []string {
	var out []string
	for _, q := range r.Unanswered {
		if q.Required {
			out = append(out, q.Label)
		}
	}
	return out
}

func (c common) challenged(page *rod.Page, in Input, res Result, ch *guard.Challenge) (Result, error) {
	_ = saveScreenshot(page, in.Screenshot)
	res.Screenshot = in.Screenshot
	res.Status = StatusChallenge
	res.Challenge = ch
	return res, fmt.Errorf("%w: %s", ErrChallenge, ch.Reason)
}

var confirmText = regexp.MustCompile(`(?i)(thank you for (applying|your (application|interest))|application (has been )?(received|submitted|sent)|we('ve| have) received your application|obrigad[oa] (por|pela) (se candidatar|sua candidatura|candidatura)|candidatura (foi )?(enviada|recebida|realizada)|recebemos sua candidatura)`)

// submit clicks the submit button and looks for a confirmation. It runs only
// when the adapter is live and the command was not a dry run.
func (c common) submit(ctx context.Context, page *rod.Page, in Input, res Result) (Result, error) {
	if in.DryRun {
		return res, errors.New("submit called in dry run")
	}
	btn, err := page.Context(ctx).Timeout(10 * time.Second).Element(c.spec.Submit)
	if err != nil {
		return res, fmt.Errorf("submit button: %w", err)
	}
	_ = btn.ScrollIntoView()
	if err := in.pacerOrNone().Field(ctx); err != nil {
		return res, err
	}
	if err := btn.Click(proto.InputMouseButtonLeft, 1); err != nil {
		return res, fmt.Errorf("click submit: %w", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if err := guard.Sleep(ctx, time.Second); err != nil {
			return res, err
		}
		s, err := Snapshot(page)
		if err != nil {
			continue
		}
		if ch, ok := guard.DetectChallenge(s); ok {
			return c.challenged(page, in, res, &ch)
		}
		if confirmText.MatchString(s.Text) || confirmText.MatchString(s.Title) {
			_ = saveScreenshot(page, strings.TrimSuffix(in.Screenshot, ".png")+"-submitted.png")
			res.Status = StatusSubmitted
			return res, nil
		}
	}
	_ = saveScreenshot(page, strings.TrimSuffix(in.Screenshot, ".png")+"-after-submit.png")
	res.Note = "no confirmation after submit; check the screenshot and the mailbox"
	return res, errors.New(res.Note)
}

func (in Input) pacerOrNone() *guard.Pacer {
	if in.Pacer != nil {
		return in.Pacer
	}
	return guard.NoPacing()
}
