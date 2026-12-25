package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/guard"
)

// inhire.app jobs can carry a questionnaire ("Responda as perguntas para
// finalizar sua inscrição"). Its "Continuar inscrição" opens the questions in
// an iframe (form-app.inhire.app, one question per screen behind "Iniciar"),
// and the answers go when the last one is confirmed. The click itself already
// registers the candidate: the company e-mails a confirmation for each one,
// even when no question is answered. A dry run therefore never clicks it.

// inhireFormIDJS asks the public API whether the job has a questionnaire,
// the same call the careers page makes ("" when it has none).
const inhireFormIDJS = `async () => {
  const m = location.pathname.match(/\/vagas\/([0-9a-f-]{36})/);
  if (!m) return '';
  const tenant = location.hostname.split('.')[0];
  try {
    const r = await fetch('https://api.inhire.app/forms/public/job-id/' + m[1] + '/subscription', {headers: {'X-Tenant': tenant}});
    if (!r.ok) return '';
    const j = await r.json();
    return j.typeformId || '';
  } catch (e) { return ''; }
}`

// inhireDryNote tells what a dry run leaves unseen.
const inhireDryNote = "the job has a questionnaire, not opened: opening it already registers the application"

// inhireFrame is the questionnaire iframe on the careers page.
const inhireFrame = `iframe[src*="form-app.inhire.app"]`

// inhireBlockJS reads the question on screen. Every question has a
// wrapper from the start (filled in as it comes near); the one on screen
// is .active.
const inhireBlockJS = `() => {
  const vis = (e) => { const r = e.getBoundingClientRect(); return r.width > 0 && r.height > 0; };
  const norm = (s) => (s || '').replace(/\s+/g, ' ').trim();
  const ws = [...document.querySelectorAll('.renderer-components-field-wrapper')];
  const i = ws.findIndex(w => w.classList.contains('active'));
  const start = [...document.querySelectorAll('button')].some(b => vis(b) && /^(iniciar|start|comenzar)\b/i.test(norm(b.innerText)));
  if (i < 0) return {index: -1, total: ws.length, start, text: norm(document.body ? document.body.innerText : '').slice(0, 400)};
  const w = ws[i];
  const s = w.querySelector('section[id^="block-"]');
  const l = w.querySelector('.renderer-components-block-label');
  const input = w.querySelector('textarea, input:not([type=hidden]):not([type=checkbox]):not([type=radio])');
  return {index: i, total: ws.length, start,
    id: s ? s.id : '', type: s ? (s.className.match(/blocktype-([\w-]+)/) || ['', ''])[1] : '',
    label: l ? norm(l.innerText) : '',
    options: [...w.querySelectorAll('.multipleChoice__optionLabel')].map(o => norm(o.innerText)),
    input: input ? (input.tagName === 'TEXTAREA' ? 'textarea' : (input.type || 'text')) : '',
    text: norm(w.innerText).slice(0, 600)};
}`

// inhireClickJS marks a visible button of the active question (or of the
// page, for "Iniciar") whose text matches, for a real click.
const inhireMarkJS = `(pattern, inBlock) => {
  document.querySelectorAll('[data-jp-q]').forEach(e => e.removeAttribute('data-jp-q'));
  const re = new RegExp(pattern, 'i');
  const root = inBlock ? document.querySelector('.renderer-components-field-wrapper.active') : document;
  if (!root) return false;
  const b = [...root.querySelectorAll('button, [role="button"]')].find(b => {
    const r = b.getBoundingClientRect();
    return r.width > 0 && r.height > 0 && !b.disabled && re.test((b.innerText || '').replace(/\s+/g, ' ').trim());
  });
  if (!b) return false;
  b.setAttribute('data-jp-q', '1');
  return true;
}`

// inhireMarkOptionJS marks the option of the active question whose label is
// the answer.
const inhireMarkOptionJS = `(value) => {
  document.querySelectorAll('[data-jp-q]').forEach(e => e.removeAttribute('data-jp-q'));
  const w = document.querySelector('.renderer-components-field-wrapper.active');
  if (!w) return false;
  const o = [...w.querySelectorAll('.multipleChoice__optionWrapper')].find(o => {
    const l = o.querySelector('.multipleChoice__optionLabel');
    return l && l.innerText.replace(/\s+/g, ' ').trim() === value;
  });
  if (!o) return false;
  o.setAttribute('data-jp-q', '1');
  return true;
}`

// inhireMarkInputJS marks the text box of the active question.
const inhireMarkInputJS = `() => {
  document.querySelectorAll('[data-jp-q]').forEach(e => e.removeAttribute('data-jp-q'));
  const w = document.querySelector('.renderer-components-field-wrapper.active');
  const i = w && w.querySelector('textarea, input:not([type=hidden]):not([type=checkbox]):not([type=radio])');
  if (!i) return false;
  i.setAttribute('data-jp-q', '1');
  return true;
}`

type inhireBlock struct {
	Index   int      `json:"index"`
	Total   int      `json:"total"`
	Start   bool     `json:"start"`
	ID      string   `json:"id"`
	Type    string   `json:"type"`
	Label   string   `json:"label"`
	Options []string `json:"options"`
	Input   string   `json:"input"`
	Text    string   `json:"text"`
}

var (
	inhireRequired = regexp.MustCompile(`\s*\*\s*$`)
	// A multiple choice question that takes more than one option says so.
	inhireMultiple = regexp.MustCompile(`(?i)(escolha|selecione|marque) (quantas|todas|mais de uma|uma ou mais)|choose as many|select all|elige (cuantas|todas)`)
	// inhireOK confirms a question; the last one says "Enviar".
	inhireOK    = `^(ok|pr[oó]xim[oa]|next|continuar|siguiente|enviar|submit|send|finalizar|concluir)\b`
	inhireStart = `^(iniciar|start|comenzar)\b`
	inhireSend  = `^(enviar|submit|send|finalizar|concluir)\b`
)

// QuestionnaireNote starts the note of an application the company already
// has, held by a questionnaire that comes after it.
const QuestionnaireNote = "questionnaire: "

// field turns the question on screen into what the resolver answers.
func (b inhireBlock) field() (answer.Field, error) {
	f := answer.Field{Label: inhireRequired.ReplaceAllString(b.Label, ""), Required: inhireRequired.MatchString(b.Label), Options: b.Options}
	switch {
	case len(b.Options) > 0:
		f.Kind = answer.KindRadio
		if inhireMultiple.MatchString(b.Text) {
			f.Kind = answer.KindCheckbox
			f.Multiple = true
		}
	case b.Input == "textarea":
		f.Kind = answer.KindTextarea
	case b.Input == "number":
		f.Kind = answer.KindNumber
	case b.Input == "email":
		f.Kind = answer.KindEmail
	case b.Input == "tel":
		f.Kind = answer.KindTel
	case b.Input == "date":
		f.Kind = answer.KindDate
	case b.Input != "":
		f.Kind = answer.KindText
	default:
		return f, fmt.Errorf("question type %q is not supported", b.Type)
	}
	return f, nil
}

// inhireQuestionnaire walks the questionnaire of an inhire.app job, when it
// has one: it clicks "Continuar inscrição", answers each question through
// the resolver and confirms the last one, which sends the answers. A question
// without an answer stops it (needs_input). A dry run stops before the click.
func inhireQuestionnaire(ctx context.Context, page *rod.Page, c common, in Input, res Result) (Result, bool, error) {
	r, err := page.Context(ctx).Timeout(20 * time.Second).Eval(inhireFormIDJS)
	if err != nil || r.Value.Str() == "" {
		return res, false, nil // no questionnaire: the submit sends the form
	}
	fail := func(err error) (Result, bool, error) {
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		return res, true, fmt.Errorf("questionnaire: %w", err)
	}
	// Step one is complete: keep its picture before the questions cover it.
	_ = saveScreenshot(page, in.Screenshot)
	saveFormHTML(page, c.spec.Root, in.Screenshot)
	if in.DryRun {
		res.Screenshot, res.Status, res.Note = in.Screenshot, StatusDryRunOK, inhireDryNote
		return res, true, nil
	}

	btn, err := page.Context(ctx).Timeout(10 * time.Second).Element(c.spec.Submit)
	if err != nil {
		return fail(fmt.Errorf("submit button: %w", err))
	}
	_ = btn.ScrollIntoView()
	if err := in.pacerOrNone().Field(ctx); err != nil {
		return res, true, err
	}
	if err := btn.Click(proto.InputMouseButtonLeft, 1); err != nil {
		return fail(fmt.Errorf("click submit: %w", err))
	}
	frame, err := framePage(ctx, page, inhireFrame, "https://form-app.inhire.app/")
	if err != nil {
		if ch, _ := checkChallenge(page, false); ch != nil {
			r, err := c.challenged(page, in, res, ch)
			return r, true, err
		}
		return fail(err)
	}
	shot := strings.TrimSuffix(in.Screenshot, ".png") + "-questions.png"
	stop := func(status Status, note string) (Result, bool, error) {
		_ = saveScreenshot(page, shot)
		res.Screenshot, res.Status, res.Note = shot, status, note
		return res, true, nil
	}

	fl := newFiller(frame, in, &res)
	b, err := inhireWaitBlock(ctx, frame, "", true)
	if err != nil {
		return fail(err)
	}
	if b.Start {
		if err := inhireClick(ctx, frame, inhireMarkJS, inhireStart, false); err != nil {
			return fail(fmt.Errorf("start: %w", err))
		}
		if b, err = inhireWaitBlock(ctx, frame, "", false); err != nil {
			return fail(err)
		}
	}
	for n := 0; n < 60; n++ {
		if b.Index < 0 {
			return fail(fmt.Errorf("no question on screen: %s", b.Text))
		}
		f, err := b.field()
		if err != nil {
			res.Unanswered = append(res.Unanswered, Question{Label: f.Label, Required: true, Note: err.Error()})
			return stop(StatusNeedsInput, QuestionnaireNote+""+err.Error())
		}
		a, ok, err := fl.res.Resolve(ctx, f)
		if err != nil {
			return res, true, err
		}
		if !ok || a.Skip {
			if f.Required {
				res.Unanswered = append(res.Unanswered, Question{Label: f.Label, Kind: f.Kind, Required: true, Options: f.Options})
				return stop(StatusNeedsInput, QuestionnaireNote+"required questions without an answer: "+f.Label)
			}
			res.Skipped = append(res.Skipped, Filled{Label: f.Label, Source: "questionnaire, optional"})
		} else {
			if err := fl.pacer.Field(ctx); err != nil {
				return res, true, err
			}
			if err := inhireAnswer(ctx, fl, f, a); err != nil {
				res.Unanswered = append(res.Unanswered, Question{Label: f.Label, Kind: f.Kind, Required: f.Required, Options: f.Options, Note: err.Error()})
				return stop(StatusNeedsInput, QuestionnaireNote+""+err.Error())
			}
			res.Filled = append(res.Filled, Filled{Label: f.Label, Value: a.Display(), Source: a.Source + " (questionnaire)"})
		}
		last := b.Index == b.Total-1
		// A single choice moves on by itself; the rest wait for "OK".
		_ = guard.Sleep(ctx, 1500*time.Millisecond)
		if cur, err := inhireBlockNow(frame); err == nil && cur.ID == b.ID && cur.Index == b.Index {
			if err := inhireClick(ctx, frame, inhireMarkJS, inhireOK, true); err != nil {
				return stop(StatusNeedsInput, QuestionnaireNote+"no button to confirm "+f.Label)
			}
		}
		if last {
			// Some forms end on a screen of their own with a send button.
			_ = guard.Sleep(ctx, 2*time.Second)
			_ = inhireClick(ctx, frame, inhireMarkJS, inhireSend, false)
			res, err := c.awaitConfirmation(ctx, page, in, res, time.Now())
			if err == nil && res.Status == StatusSubmitted {
				res.Screenshot = shot
				_ = saveScreenshot(page, shot)
			}
			return res, true, err
		}
		next, err := inhireWaitBlock(ctx, frame, b.ID, false)
		if err != nil && ctx.Err() == nil {
			// The click can land while the question still animates in:
			// "OK" once more, from script.
			if r, err := frame.Timeout(5*time.Second).Eval(inhireMarkJS, inhireOK, true); err == nil && r.Value.Bool() {
				_, _ = frame.Timeout(3 * time.Second).Eval(`() => { const b = document.querySelector('[data-jp-q]'); if (b) b.click(); }`)
			}
			next, err = inhireWaitBlock(ctx, frame, b.ID, false)
		}
		if err != nil {
			return stop(StatusNeedsInput, fmt.Sprintf(QuestionnaireNote+"the page kept %s (%v, on screen: %q %q); it shows why in the screenshot", f.Label, err, next.ID, next.Label))
		}
		b = next
	}
	return fail(errors.New("more than 60 questions"))
}

// inhireAnswer gives the answer to the question on screen.
func inhireAnswer(ctx context.Context, fl *filler, f answer.Field, a answer.Answer) error {
	switch f.Kind {
	case answer.KindRadio, answer.KindCheckbox:
		values := a.Values
		if len(values) == 0 && a.Value != "" {
			values = []string{a.Value}
		}
		if len(values) == 0 {
			return fmt.Errorf("no option chosen for %q", f.Label)
		}
		for _, v := range values {
			if err := inhireClick(ctx, fl.page, inhireMarkOptionJS, v, false); err != nil {
				return fmt.Errorf("option %q: %w", v, err)
			}
			_ = guard.Sleep(ctx, 400*time.Millisecond)
		}
		return nil
	}
	r, err := fl.page.Timeout(5 * time.Second).Eval(inhireMarkInputJS)
	if err != nil || !r.Value.Bool() {
		return errors.New("no text box on the question")
	}
	el, err := fl.page.Timeout(5 * time.Second).Element(`[data-jp-q]`)
	if err != nil {
		return err
	}
	el = el.CancelTimeout()
	_ = el.Timeout(3 * time.Second).ScrollIntoView()
	if err := el.Timeout(3 * time.Second).Focus(); err != nil {
		return err
	}
	for _, ch := range a.Value {
		if err := fl.page.InsertText(string(ch)); err != nil {
			return err
		}
		if err := fl.pacer.Keystroke(ctx); err != nil {
			return err
		}
	}
	// Read the box of the question on screen again: the mark can move to a
	// copy when the form re-renders.
	for try := 0; try < 3; try++ {
		r, err := fl.page.Timeout(3 * time.Second).Eval(`() => {
			const w = document.querySelector('.renderer-components-field-wrapper.active');
			const i = w && w.querySelector('textarea, input:not([type=hidden]):not([type=checkbox]):not([type=radio])');
			return i ? i.value : '';
		}`)
		if err == nil && strings.TrimSpace(r.Value.Str()) != "" {
			return nil
		}
		if err := guard.Sleep(ctx, 500*time.Millisecond); err != nil {
			return err
		}
	}
	return errors.New("typed text did not stick")
}

// inhireClick marks an element with one of the mark scripts and clicks it
// (from script when the click cannot reach it).
func inhireClick(ctx context.Context, frame *rod.Page, markJS, arg string, inBlock bool) (err error) {
	defer recoverFrameGone(&err)
	var r *proto.RuntimeRemoteObject
	if markJS == inhireMarkJS {
		r, err = frame.Context(ctx).Timeout(5*time.Second).Eval(markJS, arg, inBlock)
	} else {
		r, err = frame.Context(ctx).Timeout(5*time.Second).Eval(markJS, arg)
	}
	if err != nil {
		return err
	}
	if !r.Value.Bool() {
		return errors.New("not on screen")
	}
	el, err := frame.Timeout(5 * time.Second).Element(`[data-jp-q]`)
	if err != nil {
		return err
	}
	el = el.CancelTimeout()
	_ = el.Timeout(3 * time.Second).ScrollIntoView()
	if err := el.Timeout(3*time.Second).Click(proto.InputMouseButtonLeft, 1); err == nil {
		return nil
	}
	// Covered while the question slides in: click it from script.
	_, err = frame.Context(ctx).Timeout(5 * time.Second).Eval(`() => { const e = document.querySelector('[data-jp-q]'); if (!e) return false; e.click(); return true; }`)
	return err
}

// errFrameGone is a questionnaire the site already closed.
var errFrameGone = errors.New("the questions frame is gone")

// recoverFrameGone turns rod's panic into errFrameGone: the site removes the
// iframe after the last answer, and rod dereferences the missing document.
func recoverFrameGone(err *error) {
	if v := recover(); v != nil {
		*err = fmt.Errorf("%w: %v", errFrameGone, v)
	}
}

func inhireBlockNow(frame *rod.Page) (b inhireBlock, err error) {
	defer recoverFrameGone(&err)
	r, err := frame.Timeout(5 * time.Second).Eval(inhireBlockJS)
	if err != nil {
		return b, err
	}
	err = json.Unmarshal([]byte(r.Value.JSON("", "")), &b)
	return b, err
}

// inhireWaitBlock waits for a question other than prev with its label
// rendered (or, with start, for the "Iniciar" screen).
func inhireWaitBlock(ctx context.Context, frame *rod.Page, prev string, start bool) (inhireBlock, error) {
	var b inhireBlock
	var err error
	for try := 0; try < 30; try++ {
		if err := guard.Sleep(ctx, 500*time.Millisecond); err != nil {
			return b, err
		}
		b, err = inhireBlockNow(frame)
		if err != nil {
			continue
		}
		if (start && b.Start) || (b.Index >= 0 && b.ID != prev && b.Label != "") {
			return b, nil
		}
	}
	if err == nil {
		err = errors.New("the next question did not show")
	}
	return b, err
}

// framePage is the document of an iframe once it shows a page under
// prefix. A cross-site iframe runs in a process of its own, which the
// page's session does not reach: it is attached as a target.
func framePage(ctx context.Context, page *rod.Page, sel, prefix string) (*rod.Page, error) {
	el, err := page.Context(ctx).Timeout(25 * time.Second).Element(sel)
	if err != nil {
		return nil, fmt.Errorf("the questions did not open: %w", err)
	}
	// The frame opens on about:blank and then loads the questions.
	for try := 0; try < 40; try++ {
		if fp, err := el.Frame(); err == nil {
			if r, err := fp.Timeout(3 * time.Second).Eval(`() => location.href`); err == nil && strings.HasPrefix(r.Value.Str(), prefix) {
				// The clone keeps the lookup's deadline: drop it.
				return fp.Context(ctx), nil
			}
		}
		if ts, err := (proto.TargetGetTargets{}).Call(page.Browser()); err == nil {
			for _, t := range ts.TargetInfos {
				if t.Type == "iframe" && strings.HasPrefix(t.URL, prefix) {
					p, err := page.Browser().PageFromTarget(t.TargetID)
					if err != nil {
						return nil, err
					}
					return p.Context(ctx), nil
				}
			}
		}
		if err := guard.Sleep(ctx, 500*time.Millisecond); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("the questions frame did not load")
}
