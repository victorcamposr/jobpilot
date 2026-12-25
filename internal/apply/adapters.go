package apply

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/guard"
)

// common holds what the three hosted-form adapters share.
type common struct {
	name string
	spec FormSpec
	// ready is the selector that shows the form has rendered.
	ready string
	// blocked reports a page, after submit, that needs the owner.
	blocked func(text string) (string, bool)
	// closed matches the text of a page that says the posting is gone.
	closed *regexp.Regexp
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
		// A company careers page with ?gh_jid=: the form is in an iframe,
		// or the site draws its own form. Without the iframe, the form
		// hosted by Greenhouse for the same job takes the application.
		src, err := embedSource(ctx, page, target, "#grnhse_iframe, iframe[src*='greenhouse.io']")
		if err != nil {
			hosted, ok := greenhouseHostedForm(target, greenhouseBoardOnPage(page))
			if !ok {
				return Result{Adapter: g.Name(), URL: target, Status: StatusFailed}, err
			}
			src = hosted
		}
		target = src
	}
	return c.run(ctx, page, in, target)
}

// greenhouseHostedForm returns the form Greenhouse hosts for the job of a
// careers page with ?gh_jid=. Without the board name, boards.greenhouse.io
// redirects the bare token to the right board.
func greenhouseHostedForm(careersURL, board string) (string, bool) {
	u, err := url.Parse(careersURL)
	if err != nil {
		return "", false
	}
	jid := u.Query().Get("gh_jid")
	if !ghJID.MatchString(jid) {
		return "", false
	}
	q := url.Values{"token": {jid}}
	if ghBoard.MatchString(board) {
		q.Set("for", board)
		return "https://job-boards.greenhouse.io/embed/job_app?" + q.Encode(), true
	}
	return "https://boards.greenhouse.io/embed/job_app?" + q.Encode(), true
}

var (
	ghJID   = regexp.MustCompile(`^[0-9]{4,15}$`)
	ghBoard = regexp.MustCompile(`^[A-Za-z0-9_-]{2,60}$`)
	// ghFor and ghBoardPath find the board name in a Greenhouse link on a
	// careers page: .../embed/job_board/js?for=acme or
	// job-boards.greenhouse.io/acme/jobs/1.
	ghFor       = regexp.MustCompile(`greenhouse\.io/.*[?&]for=([A-Za-z0-9_-]{2,60})`)
	ghBoardPath = regexp.MustCompile(`greenhouse\.io/([A-Za-z0-9_-]{2,60})/jobs/`)
)

// greenhouseBoardIn returns the board name the Greenhouse links of a careers
// page (separated by spaces) reference, or "".
func greenhouseBoardIn(links string) string {
	for _, l := range strings.Fields(links) {
		if m := ghFor.FindStringSubmatch(l); m != nil {
			return m[1]
		}
		if m := ghBoardPath.FindStringSubmatch(l); m != nil && m[1] != "embed" {
			return m[1]
		}
	}
	return ""
}

func greenhouseBoardOnPage(page *rod.Page) string {
	res, err := page.Timeout(5 * time.Second).Eval(`() => Array.from(document.querySelectorAll("script[src], iframe[src], a[href]"))
		.map(e => e.src || e.href || "").filter(s => s.includes("greenhouse.io")).join(" ")`)
	if err != nil {
		return ""
	}
	return greenhouseBoardIn(res.Value.Str())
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

func (Ashby) Match(raw string) bool {
	if host(raw) == "jobs.ashbyhq.com" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && u.Query().Get("ashby_jid") != ""
}

func (a Ashby) Apply(ctx context.Context, page *rod.Page, in Input) (Result, error) {
	c := common{name: a.Name(), spec: ashbySpec, ready: ".ashby-application-form-container [data-field-path]"}
	target := in.Job.ApplyURL
	if host(target) != "jobs.ashbyhq.com" {
		// A company careers page with ?ashby_jid=: the board is embedded
		// by a script or an iframe from jobs.ashbyhq.com/<org>/embed.
		t, err := ashbyEmbedTarget(ctx, page, target)
		if err != nil {
			return Result{Adapter: a.Name(), URL: target, Status: StatusFailed}, err
		}
		target = t
	}
	return c.run(ctx, page, in, withSuffix(target, "/application"))
}

// ashbyEmbedTarget opens a careers page with ?ashby_jid= and returns the
// posting on jobs.ashbyhq.com, read from the embed script or iframe.
func ashbyEmbedTarget(ctx context.Context, page *rod.Page, target string) (string, error) {
	u, err := url.Parse(target)
	if err != nil {
		return "", err
	}
	jid := u.Query().Get("ashby_jid")
	if err := navigate(ctx, page, target); err != nil {
		return "", err
	}
	el, err := page.Context(ctx).Timeout(20 * time.Second).Element("iframe[src*='jobs.ashbyhq.com'], script[src*='jobs.ashbyhq.com']")
	if err != nil {
		return "", fmt.Errorf("no Ashby embed on %s: %w", target, err)
	}
	src, err := el.Attribute("src")
	if err != nil || src == nil {
		return "", fmt.Errorf("Ashby embed without src on %s", target)
	}
	t, ok := ashbyPosting(*src, jid)
	if !ok {
		return "", fmt.Errorf("Ashby embed %s on %s: no board name", *src, target)
	}
	return t, nil
}

// ashbyPosting builds jobs.ashbyhq.com/<org>/<jid> from an embed URL such
// as https://jobs.ashbyhq.com/acme/embed?version=2.
func ashbyPosting(embedSrc, jid string) (string, bool) {
	e, err := url.Parse(embedSrc)
	if err != nil || e.Hostname() != "jobs.ashbyhq.com" || !ashbyJID.MatchString(jid) {
		return "", false
	}
	org := strings.Split(strings.Trim(e.Path, "/"), "/")[0]
	if org == "" || org == "embed" || org == "api" {
		return "", false
	}
	return "https://jobs.ashbyhq.com/" + url.PathEscape(org) + "/" + jid, true
}

var ashbyJID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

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
	if err := waitLoad(p); err != nil {
		return fmt.Errorf("load %s: %w", target, err)
	}
	return nil
}

// waitLoad waits for the page to load. A script redirect in the middle of it
// (Gupy sends the form through its sign-in and back) destroys the context the
// wait runs in: the page it lands on is waited for instead.
func waitLoad(p *rod.Page) error {
	var err error
	for range 6 {
		if err = p.WaitLoad(); !navigatedAway(err) {
			return err
		}
		if err := guard.Sleep(p.GetContext(), 300*time.Millisecond); err != nil {
			return err
		}
	}
	return err
}

// navigatedAway reports a call cut short by the page moving on. Chrome words it
// in more than one way, always with the same code.
func navigatedAway(err error) bool {
	var ce *cdp.Error
	return errors.Is(err, cdp.ErrCtxDestroyed) || errors.Is(err, cdp.ErrCtxNotFound) ||
		(errors.As(err, &ce) && strings.HasPrefix(ce.Message, "Inspected target navigated"))
}

// run opens the form, fills it, screenshots it and (live only) submits.
func (c common) run(ctx context.Context, page *rod.Page, in Input, target string) (Result, error) {
	res := Result{Adapter: c.name, URL: target, Status: StatusFailed}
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
	saveFormHTML(page, c.spec.Root, in.Screenshot)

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

// saveFormHTML keeps the filled form next to its screenshot
// (apply-<adapter>.html), to fix a field the engine misread.
func saveFormHTML(page *rod.Page, root, shot string) {
	if shot == "" {
		return
	}
	r, err := page.Timeout(5*time.Second).Eval(`(sel) => {
		const f = document.querySelector(sel) || document.body;
		return f ? f.outerHTML : '';
	}`, root)
	if err != nil || r.Value.String() == "" {
		return
	}
	_ = os.WriteFile(strings.TrimSuffix(shot, ".png")+".html", []byte(r.Value.String()), 0o600)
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

var confirmText = regexp.MustCompile(`(?i)(thank you for (applying|your (application|interest))|application (has been |was )?(successfully )?(received|submitted|sent)|we('ve| have) received your application|obrigad[oa] (por|pela) (se candidatar|sua candidatura|candidatura)|(candidatura|aplica[cç][aã]o|inscri[cç][aã]o) (foi )?(enviada|recebida|realizada|finalizada)|recebemos sua candidatura|inscricao (feita|realizada|enviada) com sucesso|voce se inscreveu na vaga)`)

// confirmed reports a confirmation in the page text, also once folded
// (accents dropped: inhire.app writes them as combining marks).
func confirmed(text string) bool {
	return confirmText.MatchString(text) || confirmText.MatchString(answer.Fold(text))
}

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
	clicked := time.Now()
	if err := btn.Click(proto.InputMouseButtonLeft, 1); err != nil {
		return res, fmt.Errorf("click submit: %w", err)
	}
	return c.awaitConfirmation(ctx, page, in, res, clicked)
}

// awaitConfirmation watches the page after the final click for a
// confirmation, a challenge, a blocked state or an e-mailed code.
func (c common) awaitConfirmation(ctx context.Context, page *rod.Page, in Input, res Result, clicked time.Time) (Result, error) {
	deadline := time.Now().Add(30 * time.Second)
	codeTyped := false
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
		// The snapshot keeps the top of the page only; the code box and
		// some confirmations sit at the bottom of a long posting.
		if full := pageText(page); full != "" {
			s.Text = full
		}
		if confirmed(s.Text) || confirmed(s.Title) {
			_ = saveScreenshot(page, strings.TrimSuffix(in.Screenshot, ".png")+"-submitted.png")
			res.Status = StatusSubmitted
			return res, nil
		}
		if c.blocked != nil {
			if note, ok := c.blocked(s.Text); ok {
				shot := strings.TrimSuffix(in.Screenshot, ".png") + "-after-submit.png"
				_ = saveScreenshot(page, shot)
				res.Screenshot, res.Status, res.Note = shot, StatusNeedsOwner, note
				return res, nil
			}
		}
		if wall, n := EmailCodeWall(s.Text); wall {
			if codeTyped {
				continue // the page keeps the box until it answers
			}
			if err := c.emailCode(ctx, page, in, &res, clicked.Add(-time.Minute), n); err != nil {
				if errors.Is(err, errCodeHandled) {
					return res, nil
				}
				return res, err
			}
			codeTyped = true
			deadline = time.Now().Add(30 * time.Second)
		}
	}
	if codeTyped {
		_ = saveScreenshot(page, strings.TrimSuffix(in.Screenshot, ".png")+"-email-code.png")
		res.Screenshot = strings.TrimSuffix(in.Screenshot, ".png") + "-email-code.png"
		res.Status = StatusNeedsOwner
		res.Note = "email code typed, but no confirmation; check the screenshot and the mailbox"
		return res, nil
	}
	_ = saveScreenshot(page, strings.TrimSuffix(in.Screenshot, ".png")+"-after-submit.png")
	res.Note = "no confirmation after submit; check the screenshot and the mailbox"
	return res, errors.New(res.Note)
}

// pageText is the whole visible text of the page ("" on error).
func pageText(page *rod.Page) string {
	r, err := page.Timeout(5 * time.Second).Eval(`() => document.body ? document.body.innerText : ''`)
	if err != nil {
		return ""
	}
	return r.Value.Str()
}

func (in Input) pacerOrNone() *guard.Pacer {
	if in.Pacer != nil {
		return in.Pacer
	}
	return guard.NoPacing()
}
