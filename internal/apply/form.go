package apply

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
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
	// Autocomplete matches text inputs that keep only a value picked from
	// their suggestions (Lever's location); Suggestions matches the items.
	Autocomplete string `json:"-"`
	Suggestions  string `json:"-"`
	// MustPick: an autocomplete box refuses typed text that no suggestion
	// confirmed (LinkedIn's city), so no suggestion is an unanswered field.
	MustPick bool   `json:"-"`
	Submit   string `json:"-"` // submit button; never clicked in dry run
	// Script replaces discover.js for forms it cannot read (LinkedIn).
	Script string `json:"-"`
	// Preset answers a field before the rules (contact data the board
	// already holds). keep leaves the field as the page filled it.
	Preset func(f answer.Field, current string) (a answer.Answer, keep, ok bool) `json:"-"`
	// AllowEmpty accepts a step with no questions.
	AllowEmpty bool `json:"-"`
	// ShortText: the form asks every question in a text box (Gupy), so a
	// yes / no question there gets the short answer ("Não") before any
	// free-text rule.
	ShortText bool `json:"-"`
	// PreferDOCX uploads the DOCX resume when the upload takes both.
	PreferDOCX bool `json:"-"`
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
	Value    string      `json:"value"`  // current value, when the script reads it
	MaxLen   int         `json:"maxLen"` // most characters a text box takes (0: no limit)
}

func (f formField) field() answer.Field {
	return answer.Field{Label: f.Label, Kind: f.Kind, Options: f.Options, Required: f.Required,
		Multiple: f.Multiple, Hint: f.Hint, Accept: f.Accept, MaxLen: f.MaxLen}
}

// Discover lists the questions of the form on the page.
func Discover(page *rod.Page, spec FormSpec) ([]formField, error) {
	js := discoverJS
	if spec.Script != "" {
		js = spec.Script
	}
	res, err := page.Eval(js, spec)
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
	spec  FormSpec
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
		if spec.AllowEmpty {
			return nil
		}
		return errors.New("no form fields found")
	}
	fl := newFiller(page, in, out)
	fl.spec = spec
	fl.res.PreferDOCX = spec.PreferDOCX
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
	at    int  // index in Result.Filled
	pick  bool // autocomplete: pick a suggestion after typing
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
		var err error
		if t.pick {
			_, err = fl.typeAndPick(ctx, t.f.ID, t.value)
		} else {
			err = fl.typeInto(ctx, t.f.ID, t.value, true)
		}
		if err != nil || !fl.holds(t) {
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
	return norm(v.String()) == norm(t.value) || maskedHolds(v.String(), t.value)
}

// maskedHolds accepts what an input mask makes of a number typed as
// digits: the same digits ("19900000000" shown as "(19) 90000-0000"), the
// country code the phone widget keeps in front ("+55 19 90000-0000"), or
// the cents a money mask adds ("9000" shown as "R$ 9.000,00").
func maskedHolds(got, typed string) bool {
	if strings.Trim(typed, "0123456789 ()-+.") != "" {
		return false
	}
	g, t := digits(got), digits(typed)
	if t == "" {
		return false
	}
	return g == t || g == "55"+t || g == t+"00"
}

// keptCode is a country code a phone widget keeps in its input ("+55").
var keptCode = regexp.MustCompile(`^\+(\d{1,3})\s*$`)

// afterKeptCode drops the country code from a phone answer when the input
// keeps that code and select-all cannot erase it: typing "+55 19 ..." after
// it would read "+55 55 19 ...".
func (fl *filler) afterKeptCode(id, value string) string {
	el, err := fl.el(id)
	if err != nil {
		return value
	}
	cur, err := el.Property("value")
	if err != nil {
		return value
	}
	m := keptCode.FindStringSubmatch(strings.TrimSpace(cur.String()))
	v := strings.TrimSpace(value)
	if m == nil || !strings.HasPrefix(v, "+"+m[1]) {
		return value
	}
	return strings.TrimSpace(strings.TrimPrefix(v, "+"+m[1]))
}

var errNoAnswer = errors.New("no answer")

func (fl *filler) fill(ctx context.Context, f formField) error {
	if f.Kind == answer.KindCombobox {
		return fl.combobox(ctx, f)
	}
	var (
		a   answer.Answer
		ok  bool
		err error
	)
	if fl.spec.Preset != nil {
		var keep bool
		if a, keep, ok = fl.spec.Preset(f.field(), f.Value); ok && keep {
			fl.out.Filled = append(fl.out.Filled, Filled{Label: labelOr(f), Value: a.Display(), Source: a.Source})
			return nil
		}
	}
	if !ok && fl.spec.ShortText && f.Kind == answer.KindTextarea {
		// A yes / no or short question written as a text box: the short
		// rules first, without the fallback (asked below, once).
		short := f.field()
		short.Kind = answer.KindText
		fb := fl.res.Fallback
		fl.res.Fallback = nil
		a, ok, err = fl.res.Resolve(ctx, short)
		fl.res.Fallback = fb
		if err != nil {
			return err
		}
	}
	if !ok {
		if a, ok, err = fl.res.Resolve(ctx, f.field()); err != nil {
			return err
		}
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
		if fl.autocomplete(f.ID) {
			v, err := fl.typeAndPick(ctx, f.ID, a.Value)
			if err != nil {
				return err
			}
			a.Value = v
			fl.typed = append(fl.typed, typed{f: f, value: v, at: len(fl.out.Filled), pick: true})
			break
		}
		a.Value = fl.afterKeptCode(f.ID, a.Value)
		if err := fl.typeInto(ctx, f.ID, a.Value, true); err != nil {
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
// autocomplete reports whether the control only keeps a picked suggestion.
func (fl *filler) autocomplete(id string) bool {
	if fl.spec.Autocomplete == "" {
		return false
	}
	el, err := fl.el(id)
	if err != nil {
		return false
	}
	ok, err := el.Matches(fl.spec.Autocomplete)
	return err == nil && ok
}

// typeAndPick types the answer, waits for the suggestions and clicks the one
// that fits. Without suggestions (a static page) the typed text stays.
func (fl *filler) typeAndPick(ctx context.Context, id, value string) (string, error) {
	sel := fl.spec.Suggestions
	if sel == "" {
		sel = optionSelector
	}
	var opts []string
	i := -1
	// A place search may find nothing for "São Paulo, SP, Brazil" (LinkedIn
	// in Portuguese): the city alone is tried next.
	for _, q := range suggestionQueries(value) {
		if err := fl.typeInto(ctx, id, q, false); err != nil {
			return "", err
		}
		// Some lists search on key events, which inserted text does not send.
		_ = fl.page.Keyboard.Type(input.End)
		// The list refreshes while the query is typed: poll until one fits.
		opts, i = nil, -1
		deadline := time.Now().Add(6 * time.Second)
		for i < 0 && time.Now().Before(deadline) {
			opts = fl.listOptionsIn(sel, 500*time.Millisecond)
			i = pickSuggestion(value, opts)
		}
		if i >= 0 {
			break
		}
	}
	if len(opts) == 0 {
		if fl.spec.MustPick {
			return "", fmt.Errorf("no suggestion for %q", value)
		}
		// A static page: the whole answer stays typed.
		if qs := suggestionQueries(value); len(qs) > 1 {
			return value, fl.typeInto(ctx, id, value, true)
		}
		if el, err := fl.el(id); err == nil {
			_, _ = el.Eval(`function() { this.blur(); }`)
		}
		return value, nil
	}
	if i < 0 {
		_ = fl.page.Keyboard.Type(input.Escape)
		return "", fmt.Errorf("no suggestion fits %q (got %s)", value, strings.Join(opts, " | "))
	}
	// Arrow keys pick it like a person would; a banner over the list
	// (Lever's cookie notice) blocks a mouse click.
	for k := 0; k <= i; k++ {
		_ = fl.page.Keyboard.Type(input.ArrowDown)
	}
	_ = fl.page.Keyboard.Type(input.Enter)
	_ = guard.Sleep(ctx, 500*time.Millisecond)
	if !fl.valueIs(id, opts[i]) {
		if err := fl.clickListOptionIn(sel, opts[i]); err != nil {
			return "", err
		}
		_ = guard.Sleep(ctx, 500*time.Millisecond)
	}
	if el, err := fl.el(id); err == nil {
		if v, err := el.Property("value"); err == nil && strings.TrimSpace(v.String()) != "" {
			return strings.TrimSpace(v.String()), nil
		}
	}
	return opts[i], nil
}

func (fl *filler) valueIs(id, want string) bool {
	el, err := fl.el(id)
	if err != nil {
		return false
	}
	v, err := el.Property("value")
	return err == nil && answer.Fold(v.String()) == answer.Fold(want)
}

// suggestionQueries is what is typed into a type-to-search box: the answer,
// then its first part ("São Paulo" of "São Paulo, SP, Brazil").
func suggestionQueries(value string) []string {
	qs := []string{value}
	if city := strings.TrimSpace(strings.Split(value, ",")[0]); city != "" && city != strings.TrimSpace(value) {
		qs = append(qs, city)
	}
	return qs
}

// pickSuggestion finds the suggestion for a place such as "São Paulo, SP,
// Brazil": an exact option, else one whose first part is the same city.
func pickSuggestion(value string, opts []string) int {
	if i := answer.PickOption(value, opts); i >= 0 {
		return i
	}
	city := answer.Fold(strings.TrimSpace(strings.Split(value, ",")[0]))
	if city == "" {
		return -1
	}
	for i, o := range opts {
		if answer.Fold(strings.TrimSpace(strings.Split(o, ",")[0])) == city {
			return i
		}
	}
	return -1
}

// typeInto types value into a text control. It tries twice: a page that
// moves the focus away (an autocomplete closing late) loses the first try.
func (fl *filler) typeInto(ctx context.Context, id, value string, blur bool) error {
	var err error
	for try := 0; try < 2; try++ {
		if err = fl.typeOnce(ctx, id, value, blur); err == nil || ctx.Err() != nil {
			return err
		}
		if err := guard.Sleep(ctx, 500*time.Millisecond); err != nil {
			return err
		}
	}
	return err
}

var errNotStuck = errors.New("typed text did not stick")

func (fl *filler) typeOnce(ctx context.Context, id, value string, blur bool) error {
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
	for i, r := range value {
		// Keys go to whatever has the focus: stop if it moved.
		if i%8 == 0 && !fl.focused(el) {
			return errors.New("the page moved the focus while typing")
		}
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
	if !blur {
		return nil
	}
	_, _ = el.Eval(`function() { this.blur(); }`)
	got, err := el.Property("value")
	if err == nil && strings.TrimSpace(got.String()) == "" && strings.TrimSpace(value) != "" {
		return errNotStuck
	}
	return nil
}

func (fl *filler) focused(el *rod.Element) bool {
	res, err := el.Eval(`function() { return document.activeElement === this; }`)
	return err != nil || res.Value.Bool()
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
	// The lookup timeout would also cancel the click and its fallback.
	el = el.CancelTimeout()
	_ = el.Timeout(3 * time.Second).ScrollIntoView()
	if vis, _ := el.Timeout(3 * time.Second).Visible(); vis {
		if err := el.Timeout(4*time.Second).Click(proto.InputMouseButtonLeft, 1); err == nil {
			return nil
		}
	}
	// Styled controls hide the native input (or cover it with a pill):
	// click it from script.
	_, err = el.Timeout(3 * time.Second).Eval(`function() { this.click(); }`)
	return err
}

// combobox opens a type-to-search list, reads its options and picks one.
func (fl *filler) combobox(ctx context.Context, f formField) error {
	el, err := fl.el(f.ID)
	if err != nil {
		return err
	}
	// A menu left open by the previous question would lend its options.
	fl.closeMenus()
	_ = el.ScrollIntoView()
	if err := fl.pacer.Field(ctx); err != nil {
		return err
	}
	if err := el.Timeout(4*time.Second).Click(proto.InputMouseButtonLeft, 1); err != nil {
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
		// A place search that knows only countries (Ashby's Location) finds
		// nothing for the city: the city with its country, then the country
		// alone, are tried next.
		var tried []string
		for qi, q := range fl.searchQueries(ctx, f, a.Value) {
			if qi > 0 {
				if err := fl.clearText(el); err != nil {
					return err
				}
			}
			for _, r := range q.text {
				if err := fl.page.InsertText(string(r)); err != nil {
					return err
				}
				if err := fl.pacer.Keystroke(ctx); err != nil {
					return err
				}
			}
			opts = fl.listOptions(4 * time.Second)
			if i := q.pick(opts); i >= 0 {
				a.Value = opts[i]
				tried = nil
				break
			}
			tried = append(tried, fmt.Sprintf("%q (%d options)", q.text, len(opts)))
		}
		if len(tried) > 0 {
			_ = fl.page.Keyboard.Type(input.Escape)
			return fmt.Errorf("no search result for %s", strings.Join(tried, ", "))
		}
	}
	if err := fl.clickListOption(a.Value); err != nil {
		return err
	}
	fl.closeMenus()
	fl.out.Filled = append(fl.out.Filled, Filled{Label: labelOr(f), Value: a.Value, Source: a.Source})
	return nil
}

// closeMenus blurs the focused control, which closes its option list.
func (fl *filler) closeMenus() {
	_, _ = fl.page.Timeout(2 * time.Second).Eval(`() => { const a = document.activeElement; if (a && a !== document.body) a.blur(); }`)
}

const optionSelector = `[role="option"]`

const visibleOptionsJS = `(sel) => Array.from(document.querySelectorAll(sel))
	.filter(o => { const r = o.getBoundingClientRect(); return r.width > 0 && r.height > 0; })
	.map(o => (o.innerText || o.textContent || '').replace(/\s+/g, ' ').trim())`

// listOptions waits up to d for a visible list of options and returns them.
func (fl *filler) listOptions(d time.Duration) []string {
	return fl.listOptionsIn(optionSelector, d)
}

func (fl *filler) listOptionsIn(sel string, d time.Duration) []string {
	deadline := time.Now().Add(d)
	for {
		res, err := fl.page.Eval(visibleOptionsJS, sel)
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
	return fl.clickListOptionIn(optionSelector, text)
}

func (fl *filler) clickListOptionIn(sel, text string) error {
	res, err := fl.page.Eval(`(t, sel) => {
		const o = Array.from(document.querySelectorAll(sel))
			.find(o => (o.innerText || o.textContent || '').replace(/\s+/g, ' ').trim() === t);
		if (!o) return false;
		o.scrollIntoView({block: 'nearest'});
		o.setAttribute('data-jp-pick', '1');
		return true;
	}`, text, sel)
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
	// The lookup timeout would also cancel the click and its fallback.
	o = o.CancelTimeout()
	defer o.Timeout(2 * time.Second).Eval(`function() { this.removeAttribute('data-jp-pick'); }`)
	if err := o.Timeout(4*time.Second).Click(proto.InputMouseButtonLeft, 1); err != nil {
		_, err = o.Timeout(2 * time.Second).Eval(`function() {
			for (const t of ['mousedown', 'mouseup', 'click']) this.dispatchEvent(new MouseEvent(t, {bubbles: true}));
		}`)
		return err
	}
	return nil
}

// searchQuery is one text typed into a search box and the rule that picks
// a result for it.
type searchQuery struct {
	text string
	pick func(opts []string) int
}

// searchQueries is what a search combobox is given for an answer: the
// answer itself, and for a location the city with its country, then the
// country alone (taken only when a result is that country).
func (fl *filler) searchQueries(ctx context.Context, f formField, value string) []searchQuery {
	country := ""
	if answer.IsLocation(f.Label) {
		if c, ok, err := fl.res.Resolve(ctx, answer.Field{Label: "Country", Kind: answer.KindText}); err == nil && ok {
			country = c.Value
		}
	}
	return locationQueries(value, country)
}

func locationQueries(value, country string) []searchQuery {
	qs := []searchQuery{{text: value, pick: func(opts []string) int {
		i := answer.PickOption(value, opts)
		if i < 0 && len(opts) > 0 && strings.Contains(answer.Fold(opts[0]), answer.Fold(value)) {
			i = 0
		}
		return i
	}}}
	if country == "" || answer.Fold(value) == answer.Fold(country) {
		return qs
	}
	city := strings.TrimSpace(strings.Split(value, ",")[0])
	withCountry := city + ", " + country
	qs = append(qs, searchQuery{text: withCountry, pick: func(opts []string) int {
		return pickSuggestion(withCountry, opts)
	}}, searchQuery{text: country, pick: func(opts []string) int {
		for i, o := range opts {
			if answer.Fold(o) == answer.Fold(country) {
				return i
			}
		}
		return -1
	}})
	return qs
}

// clearText empties a text control the way a person does: select all,
// delete.
func (fl *filler) clearText(el *rod.Element) error {
	_ = el.Focus()
	if _, err := el.Eval(`function() { if (this.select) this.select(); }`); err != nil {
		return err
	}
	return fl.page.Keyboard.Type(input.Backspace)
}
