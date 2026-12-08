package apply

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/linkedin"
	"github.com/victorcamposr/jobpilot/internal/resume"
)

//go:embed linkedin.js
var linkedinJS string

func init() {
	lines := strings.Split(linkedinJS, "\n")
	for len(lines) > 0 && strings.HasPrefix(strings.TrimSpace(lines[0]), "//") {
		lines = lines[1:]
	}
	linkedinJS = strings.Join(lines, "\n")
}

// StatusAlreadyApplied means the board shows an application sent before.
const StatusAlreadyApplied Status = "already_applied"

// LinkedIn applies through Easy Apply on linkedin.com/jobs/view/<id>/. Jobs
// whose apply button leads out are stored with the external URL and go to
// that ATS's adapter instead.
type LinkedIn struct{}

func (LinkedIn) Name() string { return linkedin.SourceName }

func (LinkedIn) Match(raw string) bool { return linkedin.IsJobURL(raw) }

// maxEasyApplySteps bounds the walk through the dialog.
const maxEasyApplySteps = 12

// Footer buttons of the Easy Apply dialog.
const (
	eaNext   = "next"
	eaReview = "review"
	eaSubmit = "submit"
)

// eaStepShot is out/<id>/apply-linkedin-stepN.png next to the main
// screenshot.
func eaStepShot(main string, n int) string {
	if main == "" {
		return ""
	}
	return strings.TrimSuffix(main, ".png") + "-step" + strconv.Itoa(n) + ".png"
}

func (l LinkedIn) Apply(ctx context.Context, page *rod.Page, in Input) (Result, error) {
	res := Result{Adapter: l.Name(), URL: in.Job.ApplyURL, Status: StatusFailed}
	id := linkedin.JobID(in.Job.ApplyURL)
	if id == "" {
		return res, fmt.Errorf("no LinkedIn job id in %s", in.Job.ApplyURL)
	}
	now := time.Now
	if in.Now != nil {
		now = in.Now
	}
	post, _, err := linkedin.ReadPosting(ctx, page, id, now())
	var ce *linkedin.ChallengeError
	if errors.As(err, &ce) {
		return challengedPage(page, in, res, &ce.Challenge)
	}
	if err != nil {
		return res, err
	}
	switch {
	case post.AlreadyApplied:
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		res.Status = StatusAlreadyApplied
		res.Note = "LinkedIn shows an application already sent"
		return res, nil
	case post.Closed:
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		res.Note = "the posting no longer accepts applications"
		return res, errors.New(res.Note)
	case !post.EasyApply:
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		if post.ExternalURL != "" {
			res.Note = "no Easy Apply: the apply button leads to " + post.ExternalURL
		} else {
			res.Note = "no Easy Apply button on the posting"
		}
		return res, errors.New(res.Note)
	}

	if err := in.pacerOrNone().Field(ctx); err != nil {
		return res, err
	}
	if err := l.open(ctx, page); err != nil {
		if ch, _ := checkChallenge(page, true); ch != nil {
			return challengedPage(page, in, res, ch)
		}
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		return res, err
	}
	res, err = l.walk(ctx, page, in, res)
	if res.Status != StatusSubmitted && res.Status != StatusChallenge {
		// Leave nothing half done: close the dialog and discard the draft.
		if derr := discardEasyApply(ctx, page); derr != nil && err == nil && res.Note == "" {
			res.Note = "could not close the Easy Apply dialog: " + derr.Error()
		}
	}
	return res, err
}

// open clicks the Easy Apply button and waits for the dialog.
func (LinkedIn) open(ctx context.Context, page *rod.Page) error {
	found, err := page.Timeout(10 * time.Second).Eval(`() => {
		const b = Array.from(document.querySelectorAll('button[aria-label], a[aria-label], .jobs-apply-button'))
			.find((e) => /(candidatura simplificada|easy apply|solicitud sencilla)/i.test((e.getAttribute('aria-label') || '') + ' ' + (e.innerText || '')) &&
				!e.closest('[componentkey^="job-card-component-ref-"]'));
		if (!b) return false;
		b.setAttribute('data-jp-ea', '1');
		return true;
	}`)
	if err != nil {
		return err
	}
	if !found.Value.Bool() {
		return errors.New("no Easy Apply button")
	}
	btn, err := page.Timeout(5 * time.Second).Element(`[data-jp-ea="1"]`)
	if err != nil {
		return err
	}
	btn = btn.CancelTimeout()
	_ = btn.ScrollIntoView()
	if err := btn.Timeout(8*time.Second).Click(proto.InputMouseButtonLeft, 1); err != nil {
		if _, err := btn.Eval(`function() { this.click(); }`); err != nil {
			return fmt.Errorf("click Easy Apply: %w", err)
		}
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if err := guard.Sleep(ctx, 700*time.Millisecond); err != nil {
			return err
		}
		if st, err := easyApplyState(page); err == nil && st.Open {
			return nil
		}
	}
	return errors.New("the Easy Apply dialog did not open")
}

// eaState is what the adapter reads from the dialog between steps.
type eaState struct {
	Open     bool     `json:"open"`
	Counter  string   `json:"counter"`  // "2 de 4 páginas"
	Progress string   `json:"progress"` // "50 por cento concluído"
	Buttons  []string `json:"buttons"`  // next, review, submit
	Errors   []string `json:"errors"`
	Resume   bool     `json:"resume"` // a resume picker is on this step
	Text     string   `json:"text"`
	Done     bool     `json:"done"` // the "application sent" screen
}

const eaStateJS = `() => {
	const txt = (el) => (el ? (el.innerText || el.textContent || '') : '').replace(/\s+/g, ' ').trim();
	const dialogs = Array.from(document.querySelectorAll('dialog[open], [role="dialog"]'));
	const root = dialogs.find((d) => d.querySelector('[data-view-name="unified-apply"], [data-sdui-screen*="easyapply" i]')) ||
		document.querySelector('.jobs-easy-apply-modal');
	const all = dialogs.map(txt).join(' ');
	const done = /(candidatura (foi )?enviada|your application was sent|application submitted|solicitud enviada)/i.test(all);
	if (!root) return { open: false, done, buttons: [], errors: [], text: all.slice(0, 600) };
	const buttons = [];
	for (const b of root.querySelectorAll('footer button, button[data-view-name], button[aria-label]')) {
		const v = b.getAttribute('data-view-name') || '';
		const t = txt(b) + ' ' + (b.getAttribute('aria-label') || '');
		let kind = '';
		if (v === 'submit-unify' || /^(enviar candidatura|submit application|enviar solicitud)/i.test(t)) kind = 'submit';
		else if (v === 'review-unify' || /^(avaliar|revisar|review)\b/i.test(t)) kind = 'review';
		else if (v === 'continue-unify' || /^(avan[cç]ar|next|continue|continuar|pr[oó]xim)/i.test(t)) kind = 'next';
		if (kind && !b.disabled) { b.setAttribute('data-jp-ea-btn', kind); buttons.push(kind); }
	}
	const errors = Array.from(root.querySelectorAll('[id^="error-message-"], [role="alert"], .artdeco-inline-feedback--error'))
		.map(txt).filter((t) => t && !/notifica/i.test(t));
	// The new dialog marks a refused field with aria-invalid; name it by its label.
	for (const f of root.querySelectorAll('[aria-invalid="true"]')) {
		const l = (f.id && root.querySelector('label[for="' + CSS.escape(f.id) + '"]')) || null;
		const name = txt(l) || f.getAttribute('aria-label') || f.getAttribute('name') || 'a field';
		const why = (f.getAttribute('aria-describedby') || '').split(/\s+/).map((id) => id && document.getElementById(id)).map(txt).filter(Boolean).join(' ');
		errors.push(name + (why ? ': ' + why : ' (refused)'));
	}
	const counter = txt(root.querySelector('[componentkey="sduiA11y_screenStart"]'));
	const progress = txt(root.querySelector('[role="progressbar"], progress')) || (txt(root).match(/\d+ ?(por cento conclu[ií]do|% complete|percent complete)/i) || [''])[0];
	const resume = !!root.querySelector('[data-view-name="upload-document-unify"], [data-view-name="preview-document"]');
	return { open: true, counter, progress, buttons, errors, resume, text: txt(root).slice(0, 600), done };
}`

func easyApplyState(page *rod.Page) (eaState, error) {
	var st eaState
	res, err := page.Timeout(10 * time.Second).Eval(eaStateJS)
	if err != nil {
		return st, err
	}
	err = json.Unmarshal([]byte(res.Value.JSON("", "")), &st)
	return st, err
}

func (st eaState) has(kind string) bool {
	for _, b := range st.Buttons {
		if b == kind {
			return true
		}
	}
	return false
}

// walk fills every step of the dialog and stops before the submit button
// in dry run.
func (l LinkedIn) walk(ctx context.Context, page *rod.Page, in Input, res Result) (Result, error) {
	spec := FormSpec{Script: linkedinJS, AllowEmpty: true, Autocomplete: "[data-jp-typeahead]", Suggestions: `[role="option"]`, MustPick: true,
		Preset: linkedInPreset(in)}
	res.Instructions = nil
	for step := 1; step <= maxEasyApplySteps; step++ {
		_ = page.Timeout(8*time.Second).WaitDOMStable(800*time.Millisecond, 0)
		if ch, err := checkChallenge(page, true); err == nil && ch != nil {
			return challengedPage(page, in, res, ch)
		}
		st, err := easyApplyState(page)
		if err != nil {
			return res, err
		}
		if !st.Open {
			return res, errors.New("the Easy Apply dialog closed")
		}
		before := len(res.Unanswered)
		if st.Resume {
			if err := chooseResume(ctx, page, in, &res); err != nil {
				res.Unanswered = append(res.Unanswered, Question{Label: "Resume", Kind: answer.KindFile, Required: true, Note: err.Error()})
			}
		}
		if err := unfollowCompany(page, &res); err != nil {
			res.Note = "follow company box: " + err.Error()
		}
		if err := FillForm(ctx, page, spec, in, &res); err != nil {
			return res, err
		}
		_ = guard.Sleep(ctx, time.Second)
		shot := eaStepShot(in.Screenshot, step)
		saveDialogHTML(page, strings.TrimSuffix(shot, ".png")+".html")
		if err := saveDialogShot(page, shot); err != nil {
			return res, err
		}
		res.Screenshot = shot
		if st, err = easyApplyState(page); err != nil {
			return res, err
		}
		var missing []string
		for _, q := range res.Unanswered[before:] {
			if q.Required {
				missing = append(missing, q.Label)
			}
		}
		if len(missing) > 0 {
			res.Status = StatusNeedsInput
			res.Note = fmt.Sprintf("step %d (%s): required questions without an answer: %s", step, st.Counter, strings.Join(missing, "; "))
			return res, nil
		}
		switch {
		case st.has(eaSubmit):
			if in.DryRun {
				res.Status = StatusDryRunOK
				res.Note = fmt.Sprintf("stopped at the submit step (%d steps)", step)
				return res, nil
			}
			return l.submitEasyApply(ctx, page, in, res)
		case st.has(eaReview):
			if err := l.advance(ctx, page, in, &res, eaReview, st); err != nil {
				return res, err
			}
		case st.has(eaNext):
			if err := l.advance(ctx, page, in, &res, eaNext, st); err != nil {
				return res, err
			}
		default:
			return res, fmt.Errorf("step %d: no next, review or submit button", step)
		}
		if res.Status == StatusNeedsInput {
			return res, nil
		}
	}
	return res, fmt.Errorf("more than %d Easy Apply steps", maxEasyApplySteps)
}

// advance clicks next or review and waits for the next step; errors shown
// instead are recorded as unanswered questions.
func (LinkedIn) advance(ctx context.Context, page *rod.Page, in Input, res *Result, kind string, st eaState) error {
	if err := in.pacerOrNone().Field(ctx); err != nil {
		return err
	}
	btn, err := page.Timeout(5 * time.Second).Element(`[data-jp-ea-btn="` + kind + `"]`)
	if err != nil {
		return fmt.Errorf("%s button: %w", kind, err)
	}
	btn = btn.CancelTimeout()
	_ = btn.ScrollIntoView()
	if err := dialogClick(page, btn); err != nil {
		return fmt.Errorf("click %s: %w", kind, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if err := guard.Sleep(ctx, 800*time.Millisecond); err != nil {
			return err
		}
		now, err := easyApplyState(page)
		if err != nil || !now.Open {
			continue
		}
		if now.Counter != st.Counter || now.Progress != st.Progress || !sameButtons(now.Buttons, st.Buttons) {
			return nil
		}
		if len(now.Errors) > 0 {
			for _, e := range now.Errors {
				res.Unanswered = append(res.Unanswered, Question{Label: e, Required: true, Note: "LinkedIn refused the step"})
			}
			res.Status = StatusNeedsInput
			res.Note = "LinkedIn did not accept the answers of " + st.Counter + ": " + strings.Join(now.Errors, "; ")
			return nil
		}
	}
	stuck := strings.TrimSuffix(in.Screenshot, filepath.Ext(in.Screenshot)) + "-stuck"
	saveDialogHTML(page, stuck+".html")
	_ = saveDialogShot(page, stuck+".png")
	return fmt.Errorf("the dialog did not move past %q (screenshot *-stuck.png)", st.Counter)
}

func sameButtons(a, b []string) bool {
	return strings.Join(a, ",") == strings.Join(b, ",")
}

// submitEasyApply clicks submit (live only) and waits for the sent screen.
func (l LinkedIn) submitEasyApply(ctx context.Context, page *rod.Page, in Input, res Result) (Result, error) {
	if in.DryRun {
		return res, errors.New("submit called in dry run")
	}
	if err := in.pacerOrNone().Field(ctx); err != nil {
		return res, err
	}
	btn, err := page.Timeout(5 * time.Second).Element(`[data-jp-ea-btn="submit"]`)
	if err != nil {
		return res, fmt.Errorf("submit button: %w", err)
	}
	btn = btn.CancelTimeout()
	if err := dialogClick(page, btn); err != nil {
		return res, fmt.Errorf("click submit: %w", err)
	}
	shot := strings.TrimSuffix(in.Screenshot, ".png") + "-submitted.png"
	confirmed := func(how string) (Result, error) {
		_ = saveScreenshot(page, shot)
		res.Screenshot = shot
		res.Status = StatusSubmitted
		res.Note = "LinkedIn confirmed: " + how
		// The "application sent" dialog stays over the posting: close it.
		if st, err := easyApplyState(page); err == nil && (st.Open || st.Done) {
			_ = closeDialogs(page)
		} else if t, _ := linkedin.AppliedText(page); t != "" {
			_ = closeSentDialog(page)
		}
		return res, nil
	}
	var refused []string
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if err := guard.Sleep(ctx, time.Second); err != nil {
			return res, err
		}
		if ch, err := checkChallenge(page, true); err == nil && ch != nil {
			return challengedPage(page, in, res, ch)
		}
		// The sent dialog, the "Application status" card or the button
		// turned into "Applied": any of them is the confirmation.
		if t, err := linkedin.AppliedText(page); err == nil && t != "" {
			return confirmed(t)
		}
		st, err := easyApplyState(page)
		if err != nil {
			continue
		}
		if st.Done {
			return confirmed("the application sent screen")
		}
		if st.Open {
			refused = st.Errors
			continue
		}
		// The dialog closed without saying anything yet: give the page a
		// few seconds, then read the posting again.
		if err := guard.Sleep(ctx, 3*time.Second); err != nil {
			return res, err
		}
		if t, err := linkedin.AppliedText(page); err == nil && t != "" {
			return confirmed(t)
		}
		break
	}
	_ = saveScreenshot(page, shot)
	res.Screenshot = shot
	if post, d, err := linkedin.ReadPosting(ctx, page, linkedin.JobID(in.Job.ApplyURL), time.Now()); err == nil && post.AlreadyApplied {
		_ = saveScreenshot(page, shot)
		res.Status = StatusSubmitted
		res.Note = "LinkedIn confirmed on the posting: " + d.AlreadyText
		return res, nil
	}
	res.Note = "no confirmation after submit; check the screenshot and LinkedIn's applied jobs"
	if len(refused) > 0 {
		res.Note += " (the dialog showed: " + strings.Join(refused, "; ") + ")"
	}
	return res, errors.New(res.Note)
}

// closeSentDialog closes the "application sent" dialog, which is not the
// Easy Apply form: its dismiss or "Done" button.
func closeSentDialog(page *rod.Page) error {
	r, err := page.Timeout(5 * time.Second).Eval(`() => {
		const dialogs = Array.from(document.querySelectorAll('dialog[open], [role="dialog"], [role="alertdialog"]'));
		for (const d of dialogs) {
			const b = Array.from(d.querySelectorAll('button')).find((x) => x.hasAttribute('data-dialog-dismiss') ||
				/^(fechar|dismiss|close|cerrar)$/i.test(x.getAttribute('aria-label') || '') ||
				/^(conclu[ií]do|done|listo|ok)$/i.test((x.innerText || '').trim()));
			if (b) { b.setAttribute('data-jp-close', '1'); return true; }
		}
		return false;
	}`)
	if err != nil || !r.Value.Bool() {
		return err
	}
	el, err := page.Timeout(3 * time.Second).Element(`[data-jp-close="1"]`)
	if err != nil {
		return err
	}
	return dialogClick(page, el.CancelTimeout())
}

// linkedInPreset answers the contact step from what LinkedIn already holds:
// the account e-mail, Brazil's country code and the phone number without
// the country code. A value the page already shows is kept.
func linkedInPreset(in Input) func(answer.Field, string) (answer.Answer, bool, bool) {
	email, phone := "", ""
	if in.Profile != nil {
		email, phone = strings.TrimSpace(in.Profile.Email), in.Profile.Phone
	}
	national := NationalPhone(phone)
	return func(f answer.Field, current string) (answer.Answer, bool, bool) {
		q := answer.Fold(f.Label)
		switch {
		case f.Kind == answer.KindSelect && strings.Contains(q, "mail"):
			for _, o := range f.Options {
				if email != "" && strings.EqualFold(o, email) {
					return answer.Answer{Value: o, Source: "profile e-mail"}, strings.EqualFold(current, o), true
				}
			}
			if current != "" {
				return answer.Answer{Value: current, Source: "LinkedIn account e-mail (the profile e-mail is not on the list)"}, true, true
			}
		case f.Kind == answer.KindSelect && phoneCodeLabel.MatchString(q):
			for _, o := range f.Options {
				if strings.Contains(o, "(+55)") {
					return answer.Answer{Value: o, Source: "Brazil country code"}, current == o, true
				}
			}
		case (f.Kind == answer.KindTel || phoneLabel.MatchString(q)) && !phoneCodeLabel.MatchString(q):
			if national == "" {
				return answer.Answer{}, false, false
			}
			if digits(current) == national {
				return answer.Answer{Value: current, Source: "profile phone (already filled)"}, true, true
			}
			return answer.Answer{Value: national, Source: "profile phone without +55"}, false, true
		}
		return answer.Answer{}, false, false
	}
}

var (
	phoneCodeLabel = regexp.MustCompile(`(codigo do pais|country code|phone country|codigo de pais|ddi)`)
	phoneLabel     = regexp.MustCompile(`(phone|telefone|celular|mobile)`)
)

func digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// NationalPhone drops the +55 country code: "+55 16 91234-5678" gives
// "16912345678".
func NationalPhone(p string) string {
	d := digits(p)
	if strings.HasPrefix(strings.TrimSpace(p), "+") && strings.HasPrefix(d, "55") && len(d) >= 12 {
		d = d[2:]
	}
	return d
}

// resumeCard is a resume on the picker.
type resumeCard struct {
	Name    string `json:"name"`
	Checked bool   `json:"checked"`
}

const resumeCardsJS = `() => {
	const dialogs = Array.from(document.querySelectorAll('dialog[open], [role="dialog"]'));
	const root = dialogs.find((d) => d.querySelector('[data-view-name="unified-apply"]')) || document;
	const cards = Array.from(root.querySelectorAll('[role="radio"][aria-label]'))
		.filter((r) => /\.(pdf|docx?)$/i.test(r.getAttribute('aria-label').trim()));
	return cards.map((r, i) => { r.setAttribute('data-jp-resume', String(i)); return { name: r.getAttribute('aria-label').trim(), checked: r.getAttribute('aria-checked') === 'true' }; });
}`

func resumeCards(page *rod.Page) ([]resumeCard, error) {
	res, err := page.Timeout(10 * time.Second).Eval(resumeCardsJS)
	if err != nil {
		return nil, err
	}
	var cards []resumeCard
	err = json.Unmarshal([]byte(res.Value.JSON("", "")), &cards)
	return cards, err
}

// chooseResume puts the job's resume on the application: the one already
// uploaded with the same file name is selected, else the file is uploaded
// (which selects it and leaves the older ones unselected). Without a
// resume file LinkedIn's selected one stays.
func chooseResume(ctx context.Context, page *rod.Page, in Input, res *Result) error {
	cards, err := resumeCards(page)
	if err != nil {
		return err
	}
	selected := ""
	for _, c := range cards {
		if c.Checked {
			selected = c.Name
		}
	}
	want := in.ResumePDF
	if want == "" {
		want = in.ResumeDOCX
	}
	if want == "" {
		if selected == "" {
			return errors.New("no resume file and none selected on LinkedIn")
		}
		res.Filled = append(res.Filled, Filled{Label: "Resume", Value: selected, Source: "LinkedIn's selected resume (no file of ours)"})
		return nil
	}
	name := filepath.Base(want)
	sel := func(i int, source string) error {
		if !cards[i].Checked {
			el, err := page.Timeout(5 * time.Second).Element(`[data-jp-resume="` + strconv.Itoa(i) + `"]`)
			if err != nil {
				return err
			}
			if err := dialogClick(page, el.CancelTimeout()); err != nil {
				return fmt.Errorf("select resume %s: %w", cards[i].Name, err)
			}
		}
		res.Filled = append(res.Filled, Filled{Label: "Resume", Value: cards[i].Name, Source: source})
		return nil
	}
	for i, c := range cards {
		if strings.EqualFold(c.Name, name) {
			return sel(i, "selected (uploaded before)")
		}
	}
	if in.DryRun {
		// Every upload stays in the account's resume list: a dry run picks
		// one already there and uploads nothing.
		i, why := existingResume(cards, in)
		if i >= 0 {
			return sel(i, why+" (dry run: "+name+" not uploaded)")
		}
		if selected != "" {
			res.Filled = append(res.Filled, Filled{Label: "Resume", Value: selected, Source: "LinkedIn's selected resume (dry run: " + name + " not uploaded)"})
			return nil
		}
		return errors.New("dry run: no resume of ours on LinkedIn and none selected; a live run uploads " + name)
	}
	if _, err := os.Stat(want); err != nil {
		return err
	}
	if err := uploadResume(ctx, page, want); err != nil {
		return err
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if err := guard.Sleep(ctx, time.Second); err != nil {
			return err
		}
		cards, err := resumeCards(page)
		if err != nil {
			continue
		}
		for _, c := range cards {
			if strings.EqualFold(c.Name, name) && c.Checked {
				res.Filled = append(res.Filled, Filled{Label: "Resume", Value: name, Source: "uploaded " + want})
				return nil
			}
		}
	}
	return fmt.Errorf("uploaded %s but it is not selected on the picker", name)
}

// existingResume picks the resume a dry run selects on the board: the most
// recent one jobpilot made (tailor names them First-Last-CV-company.pdf,
// and the board lists the newest first), else the default resume. -1 when
// none is there.
func existingResume(cards []resumeCard, in Input) (int, string) {
	if in.Profile != nil {
		if base := resume.FileBase(in.Profile.Name, ""); base != "CV" {
			prefix := strings.ToLower(base)
			for i, c := range cards {
				n := strings.ToLower(c.Name)
				ext := filepath.Ext(n)
				if ext != ".pdf" && ext != ".docx" {
					continue
				}
				if stem := strings.TrimSuffix(n, ext); stem == prefix || strings.HasPrefix(stem, prefix+"-") {
					return i, "the newest jobpilot resume on LinkedIn"
				}
			}
		}
	}
	if in.ResumeDefault != "" {
		def := filepath.Base(in.ResumeDefault)
		for i, c := range cards {
			if strings.EqualFold(c.Name, def) {
				return i, "the default resume on LinkedIn"
			}
		}
	}
	return -1, ""
}

// uploadResume sets the file on the dialog's file input, or answers the
// file chooser the upload button opens (no system dialog shows).
func uploadResume(ctx context.Context, page *rod.Page, path string) error {
	if in, err := page.Timeout(2 * time.Second).Element(`dialog[open] input[type="file"]`); err == nil {
		return in.CancelTimeout().SetFiles([]string{path})
	}
	btn, err := page.Timeout(5 * time.Second).Element(`dialog[open] [data-view-name="upload-document-unify"]`)
	if err != nil {
		return fmt.Errorf("upload button: %w", err)
	}
	btn = btn.CancelTimeout()
	fctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	set, err := page.Context(fctx).HandleFileDialog()
	if err != nil {
		return err
	}
	if err := dialogClick(page, btn); err != nil {
		return fmt.Errorf("click upload: %w", err)
	}
	if err := set([]string{path}); err != nil {
		return fmt.Errorf("file chooser: %w", err)
	}
	return nil
}

// unfollowCompany unticks "Follow <company>" when it is ticked.
func unfollowCompany(page *rod.Page, res *Result) error {
	r, err := page.Timeout(5 * time.Second).Eval(`() => {
		const dialogs = Array.from(document.querySelectorAll('dialog[open], [role="dialog"]'));
		const root = dialogs.find((d) => d.querySelector('[data-view-name="unified-apply"]')) || document.querySelector('.jobs-easy-apply-modal');
		if (!root) return '';
		const txt = (el) => (el ? (el.innerText || el.textContent || '') : '').replace(/\s+/g, ' ').trim();
		for (const cb of root.querySelectorAll('input[type="checkbox"]')) {
			const holder = cb.closest('[data-view-name*="follow"], [role="checkbox"]');
			const near = [holder && holder.getAttribute('aria-label'), holder && holder.getAttribute('data-view-name'),
				txt(cb.parentElement && cb.parentElement.parentElement), txt(cb.closest('label'))].join(' ');
			if (!/(siga a empresa|seguir a empresa|follow[\s-])/i.test(near) && cb.id !== 'follow-company-checkbox') continue;
			const on = holder && holder.hasAttribute('aria-checked') ? holder.getAttribute('aria-checked') === 'true' : cb.checked;
			if (!on) return 'unchecked';
			const label = cb.id ? root.querySelector('label[for="' + CSS.escape(cb.id) + '"]') : null;
			(holder || label || cb).setAttribute('data-jp-follow', '1');
			return 'checked';
		}
		return '';
	}`)
	if err != nil {
		return err
	}
	switch r.Value.String() {
	case "checked":
		el, err := page.Timeout(5 * time.Second).Element(`[data-jp-follow="1"]`)
		if err != nil {
			return err
		}
		el = el.CancelTimeout()
		if err := dialogClick(page, el); err != nil {
			return err
		}
		res.Filled = append(res.Filled, Filled{Label: "Follow the company", Value: "unchecked", Source: "policy"})
	case "unchecked":
		res.Filled = append(res.Filled, Filled{Label: "Follow the company", Value: "unchecked", Source: "already unchecked"})
	}
	return nil
}

// saveDialogHTML keeps the dialog's markup next to the step screenshot (in
// the private out/ folder), to see why a step was refused.
func saveDialogHTML(page *rod.Page, path string) {
	if path == ".html" {
		return
	}
	r, err := page.Timeout(5 * time.Second).Eval(`() => {
		// The same dialog linkedin.js reads.
		const d = Array.from(document.querySelectorAll('dialog[open], [role="dialog"]'))
			.find((x) => x.querySelector('[data-view-name="unified-apply"], [data-sdui-screen*="easyapply" i]')) ||
			document.querySelector('.jobs-easy-apply-modal');
		return d ? d.outerHTML : '';
	}`)
	if err != nil || r.Value.String() == "" {
		return
	}
	_ = os.WriteFile(path, []byte(r.Value.String()), 0o600)
}

// saveDialogShot takes a full-page screenshot with the dialog's scroll box
// opened up, so every question of the step is in the picture.
func saveDialogShot(page *rod.Page, path string) error {
	_, _ = page.Timeout(5 * time.Second).Eval(`() => {
		const d = Array.from(document.querySelectorAll('dialog[open]')).find((x) => x.querySelector('[data-view-name="unified-apply"]'));
		if (!d) return;
		for (const e of [d, ...d.querySelectorAll('*')]) {
			const cs = getComputedStyle(e);
			if (e === d || /(auto|scroll)/.test(cs.overflowY) || cs.maxHeight !== 'none') {
				e.setAttribute('data-jp-style', e.getAttribute('style') || '');
				e.style.maxHeight = 'none';
				e.style.overflow = 'visible';
				if (e === d) { e.style.height = 'auto'; e.style.position = 'absolute'; e.style.top = '10px'; }
			}
		}
	}`)
	err := saveScreenshot(page, path)
	_, _ = page.Timeout(5 * time.Second).Eval(`() => {
		for (const e of document.querySelectorAll('[data-jp-style]')) {
			const s = e.getAttribute('data-jp-style');
			if (s) e.setAttribute('style', s); else e.removeAttribute('style');
			e.removeAttribute('data-jp-style');
		}
	}`)
	return err
}

// discardEasyApply closes the dialog and answers "discard" to "save this
// application?".
func discardEasyApply(ctx context.Context, page *rod.Page) error {
	st, err := easyApplyState(page)
	if err != nil || !st.Open {
		return err
	}
	if err := closeDialogs(page); err != nil {
		return err
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if err := guard.Sleep(ctx, 700*time.Millisecond); err != nil {
			return err
		}
		r, err := page.Timeout(5 * time.Second).Eval(`() => {
			const b = Array.from(document.querySelectorAll('dialog[open] button, [role="alertdialog"] button, [role="dialog"] button'))
				.find((x) => /^(descartar|discard|descartar candidatura)$/i.test((x.innerText || '').trim()) || x.getAttribute('data-control-name') === 'discard_application_confirm_btn');
			if (!b) return false;
			b.setAttribute('data-jp-discard', '1');
			return true;
		}`)
		if err == nil && r.Value.Bool() {
			if el, err := page.Timeout(3 * time.Second).Element(`[data-jp-discard="1"]`); err == nil {
				_ = dialogClick(page, el.CancelTimeout())
			}
			_ = guard.Sleep(ctx, time.Second)
			return nil
		}
		if st, err := easyApplyState(page); err == nil && !st.Open {
			return nil // closed without asking
		}
	}
	return errors.New("the discard prompt did not show")
}

// closeDialogs clicks the close button of the open dialog.
func closeDialogs(page *rod.Page) error {
	r, err := page.Timeout(5 * time.Second).Eval(`() => {
		const b = Array.from(document.querySelectorAll('dialog[open] button[data-dialog-dismiss], dialog[open] button[aria-label], [role="dialog"] button[aria-label]'))
			.find((x) => x.hasAttribute('data-dialog-dismiss') || /^(fechar|dismiss|close|cerrar)$/i.test(x.getAttribute('aria-label') || ''));
		if (!b) return false;
		b.setAttribute('data-jp-close', '1');
		return true;
	}`)
	if err != nil {
		return err
	}
	if !r.Value.Bool() {
		return errors.New("no close button")
	}
	el, err := page.Timeout(3 * time.Second).Element(`[data-jp-close="1"]`)
	if err != nil {
		return err
	}
	el = el.CancelTimeout()
	defer el.Timeout(2 * time.Second).Eval(`function() { this.removeAttribute('data-jp-close'); }`)
	return dialogClick(page, el)
}

// challengedPage records a challenge seen outside the hosted-form flow.
func challengedPage(page *rod.Page, in Input, res Result, ch *guard.Challenge) (Result, error) {
	return common{name: res.Adapter}.challenged(page, in, res, ch)
}

// dialogClick clicks an element of the Easy Apply dialog with a real mouse
// event at its centre. rod's Click first waits until its hit test finds the
// element, and inside LinkedIn's modal dialog that wait timed out on the
// next and upload buttons (live run, Dec 2026). A real mouse event keeps the
// user activation the file chooser needs; a script click is the last resort.
func dialogClick(page *rod.Page, el *rod.Element) error {
	_ = el.Timeout(3 * time.Second).ScrollIntoView()
	if shape, err := el.Timeout(3 * time.Second).Shape(); err == nil {
		if box := shape.Box(); box != nil && box.Width > 0 && box.Height > 0 {
			pt := proto.Point{X: box.X + box.Width/2, Y: box.Y + box.Height/2}
			if err := page.Mouse.MoveTo(pt); err == nil {
				if err := page.Mouse.Click(proto.InputMouseButtonLeft, 1); err == nil {
					return nil
				}
			}
		}
	}
	_, err := el.Timeout(3 * time.Second).Eval(`function() { this.click(); }`)
	return err
}
