package apply

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/guard"
)

// Gupy applies on <company>.gupy.io. The candidate signs in once per
// browser session (Input.SignIn); the application is a chain of pages
// ("Dados adicionais", the company's questions, ...) each saved with
// "Salvar e continuar". Gupy keeps every saved page, so a run that stops
// halfway continues where it stopped the next time.
//
// Dry run fills each page and stops before the first one that cannot be
// undone: the company's questions (their answers cannot be edited later)
// or the final button.
type Gupy struct{}

func (Gupy) Name() string { return "gupy" }

func (Gupy) Match(raw string) bool {
	_, ok := gupyTarget(raw)
	return ok
}

// gupyHosts are gupy.io hosts that are not a company's careers page.
var gupyHosts = map[string]bool{"portal": true, "login": true, "secure": true, "secure-v2": true,
	"www": true, "api": true, "app": true, "help": true, "blog": true, "attachments": true}

var gupyJobPath = regexp.MustCompile(`^/(?:candidates/)?jobs/(\d+)(?:/|$)`)

// gupyTarget turns a posting (<company>.gupy.io/jobs/<id>) into its apply
// page.
func gupyTarget(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	h := strings.ToLower(u.Hostname())
	sub, ok := strings.CutSuffix(h, ".gupy.io")
	if !ok || sub == "" || strings.Contains(sub, ".") || gupyHosts[sub] {
		return "", false
	}
	id := gupySharedJob(u.Path)
	if m := gupyJobPath.FindStringSubmatch(u.Path); m != nil {
		id = m[1]
	}
	if id == "" {
		return "", false
	}
	return "https://" + h + "/candidates/jobs/" + id + "/apply?jobBoardSource=gupy_public_page", true
}

// gupySharedJob reads the job id of the link Gupy gives to other boards,
// /job/<base64 of {"jobId":123,"source":"linkedin"}>. Empty when the path
// is not one.
func gupySharedJob(path string) string {
	code, ok := strings.CutPrefix(path, "/job/")
	if !ok {
		return ""
	}
	code = strings.TrimRight(code, "/=")
	raw, err := base64.RawStdEncoding.DecodeString(code)
	if err != nil {
		if raw, err = base64.RawURLEncoding.DecodeString(code); err != nil {
			return ""
		}
	}
	var v struct {
		JobID int64 `json:"jobId"`
	}
	if json.Unmarshal(raw, &v) != nil || v.JobID <= 0 {
		return ""
	}
	return strconv.FormatInt(v.JobID, 10)
}

var gupySpec = FormSpec{
	Root: "main",
	// The "update your data" dialog holds the account's e-mail and phone:
	// never touched.
	Ignore:     []string{"[role='dialog']", "[aria-hidden='true']", "[data-jp-done]"},
	Box:        "fieldset, div:has(> h3)",
	BoxLabel:   "legend, h3, label",
	ShortText:  true,
	PreferDOCX: true,
}

// gupyPage is what the adapter reads of a page to know where it is.
type gupyPage struct {
	URL     string   `json:"url"`
	Heading string   `json:"heading"`
	Text    string   `json:"text"`
	Buttons []string `json:"buttons"`
	Fields  int      `json:"fields"`
	// Dialog are the buttons of the dialogs open over the page.
	Dialog []string `json:"dialog"`
}

type gupyStep int

const (
	gupyUnknown gupyStep = iota
	gupySignIn
	gupyClosed
	gupyApplied
	gupyDone
	gupyPosting
	gupyResume
	gupyIntro
	gupyTest
	gupyForm
	// gupyFinish: a dialog offers the final button (after the questions,
	// "Apresente-se!" with an optional cover note and "Finalizar
	// candidatura").
	gupyFinish
)

var (
	gupyClosedText  = regexp.MustCompile(`(?i)vaga (foi )?(encerrada|expirada|pausada)|(n[aã]o est[aá]|deixou de estar) mais dispon[ií]vel|inscri[cç][oõ]es (foram |est[aã]o )?encerradas|job (is )?(closed|no longer available)|p[aá]gina n[aã]o encontrada`)
	gupyDoneText    = regexp.MustCompile(`(?i)candidatura (foi )?(finalizada|conclu[ií]da|enviada|realizada) com sucesso|(sua )?candidatura (foi )?(finalizada|conclu[ií]da|enviada)!?$|parab[eé]ns.{0,80}candidatura|voc[eê] concluiu (a |sua )?candidatura`)
	gupyAppliedText = regexp.MustCompile(`(?i)voc[eê] j[aá] se candidatou|j[aá] (est[aá] )?(inscrit[oa]|participando) (n|d)es[st]a vaga|candidatura j[aá] (foi )?(finalizada|enviada|conclu[ií]da)`)
	gupyResumeText  = regexp.MustCompile(`(?i)vamos continuar (a |sua )?candidatura`)
	// gupyFrozen: the page's answers cannot be changed after it is saved.
	gupyFrozen = regexp.MustCompile(`(?i)n[aã]o poder[aã]o ser (editadas|alteradas)|n[aã]o ser[aã]o (edit|alter)[aá]veis|n[aã]o (ser[aá] poss[ií]vel|poder[aá]) (editar|alterar)`)

	gupyApplyBtn  = regexp.MustCompile(`(?i)^(candidatar-se|candidate-se|quero me candidatar|candidatar-se [aà] vaga)$`)
	gupyResumeBtn = regexp.MustCompile(`(?i)^(continuar|continuar candidatura)$`)
	gupyIntroBtn  = regexp.MustCompile(`(?i)^(responder agora|come[cç]ar|iniciar)$`)
	gupyTestBtn   = regexp.MustCompile(`(?i)^(iniciar|come[cç]ar|fazer|realizar|responder) (o |os )?(teste|testes|desafio|avalia[cç][aã]o)`)
	gupyNextBtn   = regexp.MustCompile(`(?i)^(salvar e continuar|salvar e avan[cç]ar|continuar|pr[oó]ximo|pr[oó]xima etapa|avan[cç]ar|prosseguir)$`)
	gupyFinalBtn  = regexp.MustCompile(`(?i)^(finalizar|enviar|concluir|confirmar)( minha)? (candidatura|inscri[cç][aã]o)$|^(finalizar|concluir)$`)
)

// gupyState says which page the browser is on. submitted is true once the
// final button was clicked in this run.
func gupyState(p gupyPage, submitted bool) gupyStep {
	u, _ := url.Parse(p.URL)
	if u != nil && (u.Hostname() == "login.gupy.io" || strings.Contains(u.Path, "/signin") || strings.Contains(u.Path, "/login")) {
		return gupySignIn
	}
	text := p.Heading + "\n" + p.Text
	in := func(list []string, re *regexp.Regexp) bool {
		for _, b := range list {
			if re.MatchString(strings.TrimSpace(b)) {
				return true
			}
		}
		return false
	}
	has := func(re *regexp.Regexp) bool { return in(p.Buttons, re) }
	switch {
	case submitted && (gupyDoneText.MatchString(text) || confirmed(text)):
		return gupyDone
	case gupyAppliedText.MatchString(text) || (!submitted && gupyDoneText.MatchString(p.Heading)):
		return gupyApplied
	case gupyClosedText.MatchString(text) && !has(gupyNextBtn) && !has(gupyFinalBtn):
		return gupyClosed
	case gupyResumeText.MatchString(text) && has(gupyResumeBtn):
		return gupyResume
	case in(p.Dialog, gupyFinalBtn):
		return gupyFinish
	case has(gupyTestBtn) && p.Fields == 0:
		return gupyTest
	case has(gupyIntroBtn) && p.Fields == 0:
		return gupyIntro
	case p.Fields > 0 && (has(gupyNextBtn) || has(gupyFinalBtn)):
		return gupyForm
	case has(gupyFinalBtn):
		return gupyForm // a last page with nothing to fill
	case has(gupyApplyBtn):
		return gupyPosting
	}
	return gupyUnknown
}

// gupyNothingToFill reports an application step whose only way on is the
// save button. Questions still loading look the same, so the caller waits
// first.
func gupyNothingToFill(p gupyPage) bool {
	return p.Fields == 0 && strings.Contains(p.URL, "/steps/") && slices.ContainsFunc(p.Buttons, func(b string) bool {
		return gupyNextBtn.MatchString(strings.TrimSpace(b))
	})
}

// gupyPageJS reads the page: the main part only, without dialogs.
const gupyPageJS = `() => {
  const vis = (el) => {
    if (!el) return false;
    const r = el.getBoundingClientRect();
    if (r.width < 1 || r.height < 1) return false;
    const s = getComputedStyle(el);
    return s.visibility !== 'hidden' && s.display !== 'none';
  };
  const main = document.querySelector('main') || document.body;
  const h1 = main.querySelector('h1') || document.querySelector('h1');
  const clean = (t) => (t || '').replace(/\s+/g, ' ').trim();
  const buttons = [...main.querySelectorAll('button, [role="button"], a')]
    .filter((b) => vis(b) && !b.closest('[role="dialog"]') && !b.disabled)
    .map((b) => clean(b.innerText || b.getAttribute('aria-label')))
    .filter((t) => t && t.length < 60);
  const fields = [...main.querySelectorAll('input:not([type="hidden"]), textarea, select')]
    .filter((e) => !e.closest('[role="dialog"]') && (vis(e) || (['radio', 'checkbox', 'file'].includes(e.type) && vis(e.parentElement))))
    .length;
  const dialog = [...document.querySelectorAll('[role="dialog"] button, [role="dialog"] [role="button"]')]
    .filter((b) => vis(b) && !b.disabled)
    .map((b) => clean(b.innerText || b.getAttribute('aria-label')))
    .filter((t) => t && t.length < 60);
  return { url: location.href, heading: clean(h1 && h1.innerText), text: (main.innerText || '').slice(0, 6000), buttons, fields, dialog };
}`

// gupyDismissJS closes what Gupy lays over the page: the news prompt, the
// "update your data" dialog (never updated: "Me lembrar depois") and the
// cookie banner. Returns what it clicked.
const gupyDismissJS = `() => {
  const vis = (el) => {
    if (!el) return false;
    const r = el.getBoundingClientRect();
    return r.width > 0 && r.height > 0 && getComputedStyle(el).visibility !== 'hidden';
  };
  const done = [];
  const re = /^(n[aã]o,? obrigad[oa]|me lembrar depois|lembrar depois|agora n[aã]o|rejeitar todos)$/i;
  const els = [...document.querySelectorAll('[role="dialog"] button, [role="dialog"] [role="button"], #pushActionRefuse, .cc-window [role="button"]')];
  for (const el of els) {
    const t = (el.innerText || el.getAttribute('aria-label') || '').replace(/\s+/g, ' ').trim();
    if (re.test(t) && vis(el)) {
      el.click();
      done.push(t);
    }
  }
  return done;
}`

func readGupy(page *rod.Page) (gupyPage, error) {
	var p gupyPage
	r, err := page.Timeout(10 * time.Second).Eval(gupyPageJS)
	if err != nil {
		return p, err
	}
	err = json.Unmarshal([]byte(r.Value.JSON("", "")), &p)
	return p, err
}

// markDialogJS marks the visible button of an open dialog whose text
// matches the pattern with data-jp-gupy.
const markDialogJS = `(pattern) => {
  document.querySelectorAll('[data-jp-gupy]').forEach((b) => b.removeAttribute('data-jp-gupy'));
  const re = new RegExp(pattern, 'i');
  const b = [...document.querySelectorAll('[role="dialog"] button, [role="dialog"] [role="button"]')].find((b) => {
    const r = b.getBoundingClientRect();
    return re.test((b.innerText || '').replace(/\s+/g, ' ').trim()) && !b.disabled && r.width > 0 && r.height > 0;
  });
  if (!b) return false;
  b.setAttribute('data-jp-gupy', '1');
  return true;
}`

// clickGupy clicks the visible button in main whose text matches (in an
// open dialog with inDialog).
func clickGupy(ctx context.Context, page *rod.Page, re *regexp.Regexp, inDialog ...bool) error {
	marked := false
	if len(inDialog) > 0 && inDialog[0] {
		r, err := page.Timeout(5*time.Second).Eval(markDialogJS, goPattern(re))
		marked = err == nil && r.Value.Bool()
	} else {
		marked = markButton(page, "main", re, "gupy")
	}
	if !marked {
		return fmt.Errorf("no %q button", goPattern(re))
	}
	btn, err := page.Context(ctx).Timeout(5 * time.Second).Element(`[data-jp-gupy]`)
	if err != nil {
		return err
	}
	_ = btn.ScrollIntoView()
	if err := btn.CancelTimeout().Timeout(10*time.Second).Click(proto.InputMouseButtonLeft, 1); err != nil {
		return fmt.Errorf("click %q: %w", goPattern(re), err)
	}
	return nil
}

func settle(ctx context.Context, page *rod.Page) {
	_ = guard.Sleep(ctx, 2*time.Second)
	_ = page.Timeout(15 * time.Second).WaitLoad()
	_ = page.Timeout(10*time.Second).WaitDOMStable(time.Second, 0)
}

const gupyMaxPages = 40

func (g Gupy) Apply(ctx context.Context, page *rod.Page, in Input) (Result, error) {
	c := common{name: g.Name(), spec: gupySpec}
	res := Result{Adapter: g.Name(), Status: StatusFailed}
	target, ok := gupyTarget(in.Job.ApplyURL)
	if !ok {
		return res, fmt.Errorf("not a Gupy posting: %s", in.Job.ApplyURL)
	}
	res.URL = target
	base := strings.TrimSuffix(in.Screenshot, ".png")
	shot := func(path string) string {
		_ = saveScreenshot(page, path)
		res.Screenshot = path
		return path
	}
	stop := func(st Status, note string) (Result, error) {
		if res.Screenshot == "" {
			shot(in.Screenshot)
		}
		res.Status, res.Note = st, note
		return res, nil
	}

	// The Gupy session cookie dies with the browser: sign in first.
	if in.SignIn != nil {
		if err := in.SignIn(ctx, page); err != nil {
			return stop(StatusNeedsOwner, "gupy sign-in: "+err.Error())
		}
	}
	if err := navigate(ctx, page, target); err != nil {
		return res, err
	}
	settle(ctx, page)

	submitted := false
	signedIn := false
	last := ""
	same, waits := 0, 0
	emptySaved := false
	for n := 0; n < gupyMaxPages; n++ {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if clicked, err := page.Timeout(5 * time.Second).Eval(gupyDismissJS); err == nil && len(clicked.Value.Arr()) > 0 {
			_ = guard.Sleep(ctx, time.Second)
		}
		if ch, err := checkChallenge(page, false); err == nil && ch != nil {
			return c.challenged(page, in, res, ch)
		}
		p, err := readGupy(page)
		if err != nil {
			_ = guard.Sleep(ctx, time.Second)
			continue
		}
		step := gupyState(p, submitted)
		key := fmt.Sprintf("%d|%s|%s", step, p.URL, p.Heading)
		if key == last {
			same++
		} else {
			last, same = key, 0
		}
		if same >= 3 && step != gupyUnknown {
			shot(base + "-stuck.png")
			if submitted {
				return stop(StatusNeedsOwner, "clicked the final button, but no confirmation; check the screenshot and Gupy's applications page")
			}
			return stop(StatusNeedsInput, fmt.Sprintf("the page %q did not move; it shows what it wants in the screenshot", p.Heading))
		}
		switch step {
		case gupyDone:
			shot(base + "-submitted.png")
			res.Status = StatusSubmitted
			return res, nil
		case gupyApplied:
			shot(base + "-applied.png")
			res.Status = StatusAlreadyApplied
			return res, nil
		case gupyClosed:
			return stop(StatusFailed, "posting closed: "+firstLine(p.Heading, p.Text))
		case gupySignIn:
			if signedIn || in.SignIn == nil {
				return stop(StatusNeedsOwner, "Gupy asks to sign in again; run jobpilot login gupy")
			}
			signedIn = true
			if err := in.SignIn(ctx, page); err != nil {
				return stop(StatusNeedsOwner, "gupy sign-in: "+err.Error())
			}
			if err := navigate(ctx, page, target); err != nil {
				return res, err
			}
		case gupyPosting:
			if err := clickGupy(ctx, page, gupyApplyBtn); err != nil {
				return res, err
			}
		case gupyResume:
			if err := clickGupy(ctx, page, gupyResumeBtn); err != nil {
				return res, err
			}
		case gupyIntro:
			// Behind this button come the questions; opening them saves
			// nothing, so the dry run goes on to fill them.
			if err := clickGupy(ctx, page, gupyIntroBtn); err != nil {
				return res, err
			}
		case gupyFinish:
			if err := saveScreenshot(page, in.Screenshot); err != nil {
				return res, err
			}
			res.Screenshot = in.Screenshot
			if in.DryRun {
				res.Status, res.Note = StatusDryRunOK, "dry run stopped before the final button"
				return res, nil
			}
			if err := in.pacerOrNone().Field(ctx); err != nil {
				return res, err
			}
			// The optional cover note ("Personalizar candidatura") is
			// skipped.
			if err := clickGupy(ctx, page, gupyFinalBtn, true); err != nil {
				return res, err
			}
			submitted = true
		case gupyTest:
			shot(base + "-test.png")
			return stop(StatusNeedsOwner, "Gupy asks for a test ("+p.Heading+"); take it on the site")
		case gupyForm:
			done, r, err := g.form(ctx, page, in, &res, p, base, &submitted)
			if done {
				return r, err
			}
		default:
			// A page still loading (the session handoff at
			// /candidates/auth shows a spinner for a while).
			if waits++; waits < 8 {
				_ = guard.Sleep(ctx, 2*time.Second)
				continue
			}
			if !in.DryRun && !emptySaved && gupyNothingToFill(p) {
				// A company page without questions: save it and go on.
				emptySaved, waits = true, 0
				if err := clickGupy(ctx, page, gupyNextBtn); err != nil {
					return res, err
				}
				continue
			}
			shot(base + "-unknown.png")
			return stop(StatusFailed, fmt.Sprintf("unknown Gupy page %q at %s (buttons: %s)", p.Heading, p.URL, strings.Join(p.Buttons, " | ")))
		}
		waits = 0
		settle(ctx, page)
	}
	shot(base + "-unknown.png")
	return stop(StatusFailed, fmt.Sprintf("more than %d Gupy pages", gupyMaxPages))
}

// form fills one page and saves it (live) or stops (dry run, before a page
// that cannot be undone). done is true when the run ends here.
func (g Gupy) form(ctx context.Context, page *rod.Page, in Input, res *Result, p gupyPage, base string, submitted *bool) (bool, Result, error) {
	before := len(res.Unanswered)
	if p.Fields > 0 {
		if err := FillForm(ctx, page, gupySpec, in, res); err != nil {
			_ = saveScreenshot(page, in.Screenshot)
			res.Screenshot = in.Screenshot
			return true, *res, fmt.Errorf("page %q: %w", p.Heading, err)
		}
		_ = guard.Sleep(ctx, 2*time.Second)
	}
	missing := requiredMissing(Result{Unanswered: res.Unanswered[before:]})
	final := false
	for _, b := range p.Buttons {
		if gupyFinalBtn.MatchString(strings.TrimSpace(b)) {
			final = true
		}
	}
	frozen := gupyFrozen.MatchString(p.Text)
	if len(missing) > 0 {
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		saveFormHTML(page, gupySpec.Root, in.Screenshot)
		res.Status = StatusNeedsInput
		res.Note = "required questions without an answer: " + strings.Join(missing, "; ")
		return true, *res, nil
	}
	if final || frozen {
		// The picture of what is about to be sent.
		if err := saveScreenshot(page, in.Screenshot); err != nil {
			return true, *res, err
		}
		res.Screenshot = in.Screenshot
		saveFormHTML(page, gupySpec.Root, in.Screenshot)
		if in.DryRun {
			res.Status = StatusDryRunOK
			what := "the final button"
			if frozen && !final {
				what = fmt.Sprintf("saving %q (its answers cannot be edited later)", p.Heading)
			}
			res.Note = "dry run stopped before " + what
			return true, *res, nil
		}
		if err := in.pacerOrNone().Field(ctx); err != nil {
			return true, *res, err
		}
		if frozen && !final {
			_ = saveScreenshot(page, base+"-questions.png")
		}
	}
	btn := gupyNextBtn
	if final {
		btn = gupyFinalBtn
	}
	if err := clickGupy(ctx, page, btn); err != nil {
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		return true, *res, err
	}
	if final {
		*submitted = true
	}
	return false, Result{}, nil
}

func firstLine(heading, text string) string {
	if heading != "" {
		return heading
	}
	t, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return cutText(t, 120)
}

func cutText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
