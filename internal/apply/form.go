package apply

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/guard"
)

//go:embed discover.js
var discoverJS string

func init() {
	// Drop the leading comment: the function must be the first token.
	lines := strings.Split(discoverJS, "\n")
	for len(lines) > 0 && strings.HasPrefix(strings.TrimSpace(lines[0]), "//") {
		lines = lines[1:]
	}
	discoverJS = strings.Join(lines, "\n")
}

// FormSpec tells the engine where the form of an ATS lives.
type FormSpec struct {
	Root     string   `json:"root"`     // form container
	Ignore   []string `json:"ignore"`   // controls or containers to leave alone
	Box      string   `json:"box"`      // per-question container
	BoxLabel string   `json:"boxLabel"` // question text inside the container
	// WrapLabel is the question text inside a <label> that wraps the
	// control (Lever).
	WrapLabel string `json:"wrapLabel"`
	Buttons   string `json:"buttons"` // button groups (Yes / No)
	Submit    string `json:"-"`       // submit button; never clicked in dry run
}

// formField is one question found on the page.
type formField struct {
	ID       string      `json:"id"`
	Kind     answer.Kind `json:"kind"`
	Label    string      `json:"label"`
	Options  []string    `json:"options"`
	Required bool        `json:"required"`
	Multiple bool        `json:"multiple"`
	Hint     string      `json:"hint"`
	Accept   string      `json:"accept"`
}

func (f formField) field() answer.Field {
	return answer.Field{Label: f.Label, Kind: f.Kind, Options: f.Options, Required: f.Required,
		Multiple: f.Multiple, Hint: f.Hint, Accept: f.Accept}
}

// Discover lists the questions of the form on the page.
func Discover(page *rod.Page, spec FormSpec) ([]formField, error) {
	res, err := page.Eval(discoverJS, spec)
	if err != nil {
		return nil, fmt.Errorf("discover: %w", err)
	}
	var fields []formField
	if err := json.Unmarshal([]byte(res.Value.JSON("", "")), &fields); err != nil {
		return nil, fmt.Errorf("discover: %w", err)
	}
	return fields, nil
}

// filler fills one form.
type filler struct {
	page  *rod.Page
	pacer *guard.Pacer
	res   *answer.Resolver
	out   *Result
	typed []typed
}

func newFiller(page *rod.Page, in Input, out *Result) *filler {
	pacer := in.Pacer
	if pacer == nil {
		pacer = guard.NoPacing()
	}
	fb := in.Fallback
	if fb == nil {
		fb = answer.Unknown{}
	}
	return &filler{page: page, pacer: pacer, out: out, res: &answer.Resolver{
		Profile: in.Profile, Answers: in.Answers, Job: in.Job.Job, Fallback: fb, Now: in.Now,
		Files: answer.Files{ResumePDF: in.ResumePDF, ResumeDOCX: in.ResumeDOCX, CoverLetter: in.CoverLetter},
	}}
}

// FillForm discovers and fills every question of the form.
func FillForm(ctx context.Context, page *rod.Page, spec FormSpec, in Input, out *Result) error {
	fields, err := Discover(page, spec)
	if err != nil {
		return err
	}
	if len(fields) == 0 {
		return errors.New("no form fields found")
	}
	fl := newFiller(page, in, out)
	out.Instructions = fl.res.Instructions()
	for _, f := range fields {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fl.fill(ctx, f); err != nil {
			out.Unanswered = append(out.Unanswered, Question{Label: f.Label, Kind: f.Kind, Required: f.Required,
				Options: f.Options, Note: err.Error()})
		}
	}
	return fl.verify(ctx)
}

// typed is a text control and the value typed into it.
type typed struct {
	f     formField
	value string
	at    int // index in Result.Filled
}

// verify reads every typed field back. A form that parses the uploaded
// resume can clear or overwrite fields after they were typed: those are
// typed again once, and reported when they still do not hold the answer.
func (fl *filler) verify(ctx context.Context) error {
	if len(fl.typed) == 0 {
		return nil
	}
	if err := guard.Sleep(ctx, time.Second); err != nil {
		return err
	}
	var lost []typed
	for _, t := range fl.typed {
		if !fl.holds(t) {
			lost = append(lost, t)
		}
	}
	for _, t := range lost {
		if err := fl.typeInto(ctx, t.f.ID, t.value); err != nil || !fl.holds(t) {
			fl.out.Filled[t.at].Source += " (did not stick)"
			fl.out.Unanswered = append(fl.out.Unanswered, Question{Label: t.f.Label, Kind: t.f.Kind,
				Required: t.f.Required, Note: "typed value was cleared by the page"})
		}
	}
	return nil
}

func (fl *filler) holds(t typed) bool {
	el, err := fl.el(t.f.ID)
	if err != nil {
		return false
	}
	v, err := el.Property("value")
	if err != nil {
		return false
	}
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	return norm(v.String()) == norm(t.value)
}

var errNoAnswer = errors.New("no answer")

func (fl *filler) fill(ctx context.Context, f formField) error {
	if f.Kind == answer.KindCombobox {
		return fl.combobox(ctx, f)
	}
	a, ok, err := fl.res.Resolve(ctx, f.field())
	if err != nil {
		return err
	}
	if !ok {
		fl.out.Unanswered = append(fl.out.Unanswered, Question{Label: f.Label, Kind: f.Kind, Required: f.Required, Options: f.Options})
		return nil
	}
	if a.Skip {
		fl.out.Skipped = append(fl.out.Skipped, Filled{Label: f.Label, Value: a.Display(), Source: a.Source})
		return nil
	}
	if err := fl.pacer.Field(ctx); err != nil {
		return err
	}
	switch f.Kind {
	case answer.KindFile:
		el, err := fl.el(f.ID)
		if err != nil {
			return err
		}
		if err := el.SetFiles([]string{a.File}); err != nil {
			return fmt.Errorf("upload: %w", err)
		}
		// Some forms parse the resume and prefill fields: let that finish
		// before typing, so it does not overwrite the answers.
		if err := guard.Sleep(ctx, 3*time.Second); err != nil {
			return err
		}
	case answer.KindSelect:
		if err := fl.setSelect(f.ID, a.Value); err != nil {
			return err
		}
	case answer.KindRadio, answer.KindButtons:
		if err := fl.clickOption(f, a.Value); err != nil {
			return err
		}
	case answer.KindCheckbox:
		values := a.Values
		if len(values) == 0 && a.Check && len(f.Options) > 0 {
			values = f.Options[:1]
		}
		for _, v := range values {
			if err := fl.clickOption(f, v); err != nil {
				return err
			}
		}
	case answer.KindDate:
		if err := fl.setValue(f.ID, a.Value); err != nil {
			return err
		}
	default:
		if err := fl.typeInto(ctx, f.ID, a.Value); err != nil {
			return err
		}
		fl.typed = append(fl.typed, typed{f: f, value: a.Value, at: len(fl.out.Filled)})
	}
	fl.out.Filled = append(fl.out.Filled, Filled{Label: labelOr(f), Value: a.Display(), Source: a.Source})
	return nil
}

func labelOr(f formField) string {
	if f.Label != "" {
		return f.Label
	}
	if len(f.Options) == 1 {
		return f.Options[0]
	}
	return f.Hint
}

func (fl *filler) el(id string) (*rod.Element, error) {
	return fl.page.Timeout(5 * time.Second).Element(`[data-jp="` + id + `"]`)
}

func (fl *filler) opt(id string, i int) (*rod.Element, error) {
	return fl.page.Timeout(5 * time.Second).Element(fmt.Sprintf(`[data-jp-opt="%s.%d"]`, id, i))
}

// typeInto clears a text control and types the value key by key.
func (fl *filler) typeInto(ctx context.Context, id, value string) error {
	el, err := fl.el(id)
	if err != nil {
		return err
	}
	if err := el.ScrollIntoView(); err != nil {
		return err
	}
	if err := el.Focus(); err != nil {
		return err
	}
	if err := el.SelectAllText(); err == nil {
		_ = fl.page.Keyboard.Type(input.Backspace)
	}
	for _, r := range value {
		if r == '\n' {
			if err := fl.page.Keyboard.Type(input.Enter); err != nil {
				return err
			}
		} else if err := fl.page.InsertText(string(r)); err != nil {
			return err
		}
		if err := fl.pacer.Keystroke(ctx); err != nil {
			return err
		}
	}
	// Leaving the field closes autocomplete popups (Lever's location).
	_, _ = el.Eval(`function() { this.blur(); }`)
	got, err := el.Property("value")
	if err == nil && strings.TrimSpace(got.String()) == "" && strings.TrimSpace(value) != "" {
		return errors.New("typed text did not stick")
	}
	return nil
}

// setValue sets a value through the native setter (date inputs), so React
// sees the change.
func (fl *filler) setValue(id, value string) error {
	el, err := fl.el(id)
	if err != nil {
		return err
	}
	_, err = el.Eval(`function(v) {
		const proto = Object.getPrototypeOf(this);
		Object.getOwnPropertyDescriptor(proto, 'value').set.call(this, v);
		this.dispatchEvent(new Event('input', {bubbles: true}));
		this.dispatchEvent(new Event('change', {bubbles: true}));
	}`, value)
	return err
}

func (fl *filler) setSelect(id, text string) error {
	el, err := fl.el(id)
	if err != nil {
		return err
	}
	res, err := el.Eval(`function(t) {
		const i = Array.from(this.options).findIndex(o => o.text.trim() === t);
		if (i < 0) return false;
		this.selectedIndex = i;
		this.dispatchEvent(new Event('input', {bubbles: true}));
		this.dispatchEvent(new Event('change', {bubbles: true}));
		return true;
	}`, text)
	if err != nil {
		return err
	}
	if !res.Value.Bool() {
		return fmt.Errorf("option %q not found", text)
	}
	return nil
}

// clickOption clicks the radio, checkbox or button whose label is value.
func (fl *filler) clickOption(f formField, value string) error {
	idx := -1
	for i, o := range f.Options {
		if o == value {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("option %q not found", value)
	}
	el, err := fl.opt(f.ID, idx)
	if err != nil {
		return err
	}
	_ = el.ScrollIntoView()
	if vis, _ := el.Visible(); vis {
		if err := el.Click(proto.InputMouseButtonLeft, 1); err == nil {
			return nil
		}
	}
	// Styled controls hide the native input: click it from script.
	_, err = el.Eval(`function() { this.click(); }`)
	return err
}

// combobox opens a type-to-search list, reads its options and picks one.
func (fl *filler) combobox(ctx context.Context, f formField) error {
	el, err := fl.el(f.ID)
	if err != nil {
		return err
	}
	_ = el.ScrollIntoView()
	if err := fl.pacer.Field(ctx); err != nil {
		return err
	}
	if err := el.Click(proto.InputMouseButtonLeft, 1); err != nil {
		_ = el.Focus()
	}
	opts := fl.listOptions(800 * time.Millisecond)
	if len(opts) == 0 {
		_ = fl.page.Keyboard.Type(input.ArrowDown)
		opts = fl.listOptions(800 * time.Millisecond)
	}
	field := f.field()
	field.Options = opts
	a, ok, err := fl.res.Resolve(ctx, field)
	if err != nil {
		return err
	}
	if !ok || a.Skip {
		_ = fl.page.Keyboard.Type(input.Escape)
		if ok && a.Skip {
			fl.out.Skipped = append(fl.out.Skipped, Filled{Label: f.Label, Value: a.Display(), Source: a.Source})
			return nil
		}
		fl.out.Unanswered = append(fl.out.Unanswered, Question{Label: f.Label, Kind: f.Kind, Required: f.Required, Options: opts})
		return nil
	}
	if len(opts) == 0 {
		// Search box: type the answer and pick the first result that fits.
		for _, r := range a.Value {
			if err := fl.page.InsertText(string(r)); err != nil {
				return err
			}
			if err := fl.pacer.Keystroke(ctx); err != nil {
				return err
			}
		}
		opts = fl.listOptions(4 * time.Second)
		i := answer.PickOption(a.Value, opts)
		if i < 0 && len(opts) > 0 && strings.Contains(answer.Fold(opts[0]), answer.Fold(a.Value)) {
			i = 0
		}
		if i < 0 {
			_ = fl.page.Keyboard.Type(input.Escape)
			return fmt.Errorf("no search result for %q (got %d options)", a.Value, len(opts))
		}
		a.Value = opts[i]
	}
	if err := fl.clickListOption(a.Value); err != nil {
		return err
	}
	fl.out.Filled = append(fl.out.Filled, Filled{Label: labelOr(f), Value: a.Value, Source: a.Source})
	return nil
}

const visibleOptionsJS = `() => Array.from(document.querySelectorAll('[role="option"]'))
	.filter(o => { const r = o.getBoundingClientRect(); return r.width > 0 && r.height > 0; })
	.map(o => (o.innerText || o.textContent || '').replace(/\s+/g, ' ').trim())`

// listOptions waits up to d for a visible list of options and returns them.
func (fl *filler) listOptions(d time.Duration) []string {
	deadline := time.Now().Add(d)
	for {
		res, err := fl.page.Eval(visibleOptionsJS)
		if err == nil {
			var opts []string
			if json.Unmarshal([]byte(res.Value.JSON("", "")), &opts) == nil && len(opts) > 0 {
				// Loading placeholders are not options.
				if !(len(opts) == 1 && isPlaceholder(opts[0])) {
					return opts
				}
			}
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func isPlaceholder(s string) bool {
	f := answer.Fold(s)
	return f == "" || strings.HasPrefix(f, "loading") || strings.HasPrefix(f, "carregando") || strings.HasPrefix(f, "no options") ||
		strings.HasPrefix(f, "nenhuma opcao") || strings.HasPrefix(f, "sem opcoes") || strings.HasPrefix(f, "no results")
}

func (fl *filler) clickListOption(text string) error {
	res, err := fl.page.Eval(`(t) => {
		const o = Array.from(document.querySelectorAll('[role="option"]'))
			.find(o => (o.innerText || o.textContent || '').replace(/\s+/g, ' ').trim() === t);
		if (!o) return false;
		o.scrollIntoView({block: 'nearest'});
		o.setAttribute('data-jp-pick', '1');
		return true;
	}`, text)
	if err != nil {
		return err
	}
	if !res.Value.Bool() {
		return fmt.Errorf("option %q vanished", text)
	}
	o, err := fl.page.Timeout(3 * time.Second).Element(`[data-jp-pick="1"]`)
	if err != nil {
		return err
	}
	defer o.Eval(`function() { this.removeAttribute('data-jp-pick'); }`)
	if err := o.Click(proto.InputMouseButtonLeft, 1); err != nil {
		_, err = o.Eval(`function() { this.click(); }`)
		return err
	}
	return nil
}
