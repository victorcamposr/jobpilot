package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/guard"
)

// CodeReader reads a verification code mailed to the candidate: the newest
// e-mail whose inbox line matches from, received after since. length is
// the number of characters the page asks for (0: any number of digits).
type CodeReader interface {
	EmailCode(ctx context.Context, from *regexp.Regexp, since time.Time, length int) (string, error)
}

var (
	// emailCodeAsk is the page asking for a code; emailCodeSent says the
	// code went to the mailbox (so it is not an SMS or an app).
	emailCodeAsk  = regexp.MustCompile(`(?i)(verification code|security code|confirmation code|enter the code|c[oó]digo de (verifica[cç][aã]o|seguran[cç]a|confirma[cç][aã]o)|(digite|insira|informe) o c[oó]digo)`)
	emailCodeSent = regexp.MustCompile(`(?i)(sent to|emailed|e-?mail|enviad[oa] para|enviamos|foi enviado|we sent|your inbox|sua caixa)`)
	codeByPhone   = regexp.MustCompile(`(?i)\b(sms|phone|celular|telefone|whatsapp|text message|authenticator)\b`)
	codeLength    = regexp.MustCompile(`(?i)\b(\d{1,2})[- ]?(characters?|caracteres|digits?|d[ií]gitos|letters?)\b`)
)

// EmailCodeWall reports whether a page text asks for a code that was sent
// by e-mail, and the code length it names (0 when it names none).
func EmailCodeWall(text string) (bool, int) {
	t := strings.Join(strings.Fields(text), " ")
	loc := emailCodeAsk.FindStringIndex(t)
	if loc == nil {
		return false, 0
	}
	// The mailbox must be named near the ask, not anywhere on the form.
	lo, hi := max(0, loc[0]-400), min(len(t), loc[1]+400)
	near := t[lo:hi]
	if !emailCodeSent.MatchString(near) || codeByPhone.MatchString(near) {
		return false, 0
	}
	n := 0
	if m := codeLength.FindStringSubmatch(near); m != nil {
		n, _ = strconv.Atoi(m[1])
	}
	return true, n
}

// codeInputsJS marks the inputs of the code (data-jp-code="0".."n-1") and
// returns how many there are and the length they hold: split boxes of one
// character each (Greenhouse's #security-input-0..7) or one text box whose
// label, name or placeholder says code.
const codeInputsJS = `() => {
  document.querySelectorAll('[data-jp-code]').forEach(el => el.removeAttribute('data-jp-code'));
  const vis = el => { const r = el.getBoundingClientRect(); const s = getComputedStyle(el);
    return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; };
  const skip = ['hidden','checkbox','radio','file','submit','button','email','password','search'];
  const inputs = [...document.querySelectorAll('input')].filter(el => !skip.includes((el.type || '').toLowerCase()) && !el.disabled && vis(el));
  let boxes = inputs.filter(el => el.maxLength === 1 && /security-input-\d|otp|code|codigo|digit/i.test(el.id + ' ' + el.name + ' ' + (el.getAttribute('autocomplete') || '')));
  if (boxes.length < 4) boxes = inputs.filter(el => el.maxLength === 1);
  if (boxes.length >= 4) {
    boxes.forEach((el, i) => el.setAttribute('data-jp-code', String(i)));
    return {boxes: boxes.length, length: boxes.length};
  }
  const re = /(code|c[oó]digo|otp|token|verif|security|seguran)/i;
  const text = el => [...(el.labels || [])].map(l => l.innerText).join(' ') + ' ' + el.id + ' ' + el.name + ' ' +
    (el.placeholder || '') + ' ' + (el.getAttribute('aria-label') || '') + ' ' + (el.getAttribute('autocomplete') || '');
  const one = inputs.find(el => re.test(text(el)) && !el.value);
  if (one) {
    one.setAttribute('data-jp-code', '0');
    return {boxes: 1, length: one.maxLength > 0 && one.maxLength < 20 ? one.maxLength : 0};
  }
  return {boxes: 0, length: 0};
}`

type codeInputs struct {
	Boxes  int `json:"boxes"`
	Length int `json:"length"`
}

// findCodeInputs marks the code inputs of the page.
func findCodeInputs(page *rod.Page) (codeInputs, error) {
	r, err := page.Timeout(10 * time.Second).Eval(codeInputsJS)
	if err != nil {
		return codeInputs{}, err
	}
	var ci codeInputs
	if err := json.Unmarshal([]byte(r.Value.JSON("", "")), &ci); err != nil {
		return codeInputs{}, err
	}
	return ci, nil
}

// typeCode types the code into the marked inputs.
func typeCode(ctx context.Context, page *rod.Page, ci codeInputs, code string) error {
	if ci.Boxes > 1 {
		if len(code) != ci.Boxes {
			return fmt.Errorf("the code has %d characters, the page has %d boxes", len(code), ci.Boxes)
		}
		for i, ch := range code {
			el, err := page.Timeout(5 * time.Second).Element(fmt.Sprintf(`[data-jp-code="%d"]`, i))
			if err != nil {
				return err
			}
			if err := el.CancelTimeout().Timeout(5 * time.Second).Input(string(ch)); err != nil {
				return err
			}
			if err := guard.Sleep(ctx, 150*time.Millisecond); err != nil {
				return err
			}
		}
		return nil
	}
	el, err := page.Timeout(5 * time.Second).Element(`[data-jp-code="0"]`)
	if err != nil {
		return err
	}
	return el.CancelTimeout().Timeout(10 * time.Second).Input(code)
}

// codeSender is the inbox line of the code e-mail: the board, the company
// or a subject about a code. The time window does the rest.
func codeSender(adapter, company string) *regexp.Regexp {
	parts := []string{`verifica`, `verification`, `security`, `seguran`, `c[oó]digo`, `\bcode\b`}
	if adapter != "" {
		parts = append(parts, regexp.QuoteMeta(adapter))
	}
	if c := strings.TrimSpace(company); len(c) >= 3 {
		parts = append(parts, regexp.QuoteMeta(c))
	}
	return regexp.MustCompile(`(?i)(` + strings.Join(parts, "|") + `)`)
}

// errCodeHandled ends the submit loop with the result already set.
var errCodeHandled = errors.New("email code handled")

// emailCode answers the e-mail code wall after a submit: it reads the code
// from the mailbox, types it and clicks submit again. Without a mailbox, or
// when the code does not come, the application waits for the owner
// (needs_owner) with a screenshot; it is never left as a plain failure.
func (c common) emailCode(ctx context.Context, page *rod.Page, in Input, res *Result, since time.Time, length int) error {
	shot := strings.TrimSuffix(in.Screenshot, ".png") + "-email-code.png"
	owner := func(note string) error {
		_ = saveScreenshot(page, shot)
		res.Screenshot = shot
		res.Status = StatusNeedsOwner
		res.Note = note
		return errCodeHandled
	}
	ci, err := findCodeInputs(page)
	if err != nil || ci.Boxes == 0 {
		return owner("email code: no input for the code found")
	}
	if length == 0 {
		length = ci.Length
	}
	if in.Mail == nil {
		return owner("email code: no mailbox set")
	}
	code, err := in.Mail.EmailCode(ctx, codeSender(c.name, in.Job.Company), since, length)
	if err != nil {
		return owner("email code: " + err.Error())
	}
	if err := typeCode(ctx, page, ci, code); err != nil {
		return owner("email code: type the code: " + err.Error())
	}
	res.Filled = append(res.Filled, Filled{Label: "e-mail code", Value: strings.Repeat("*", len(code)), Source: "mailbox"})
	_ = guard.Sleep(ctx, time.Second)
	btn, err := page.Context(ctx).Timeout(10 * time.Second).Element(c.spec.Submit)
	if err != nil {
		return owner("email code: submit button after the code: " + err.Error())
	}
	_ = btn.ScrollIntoView()
	if err := btn.Click(proto.InputMouseButtonLeft, 1); err != nil {
		return owner("email code: click submit after the code: " + err.Error())
	}
	return nil
}
