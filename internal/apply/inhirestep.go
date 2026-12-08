package apply

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/guard"
)

// inhire.app's "2. Diversidade" tab holds two controls the form engine does
// not see as questions: a checkbox group ("Você pertence a um dos grupos
// abaixo?", each box labelled by its group only) and list pickers that are
// not on the first tab ("Deseja se candidatar para a vaga como pessoa com
// deficiência?"). Left empty, they keep "Continuar inscrição" disabled.

// inhireGroupsJS lists the checkbox groups of the form that are not done.
const inhireGroupsJS = `() => {
  const norm = (s) => (s || '').replace(/\s+/g, ' ').trim();
  return Array.from(document.querySelectorAll('form [data-component-name="FieldCheckboxGroup"]'))
    .filter(g => !g.dataset.jpDone && g.getBoundingClientRect().height > 0)
    .map((g, gi) => {
      g.dataset.jpGroup = String(gi);
      const l = g.querySelector('[data-component-name="Label"]');
      const name = (g.querySelector('input[type="hidden"]') || {}).name || '';
      const boxes = Array.from(g.querySelectorAll('label[data-component-name="Checkbox"]'));
      return {
        group: String(gi), name,
        label: l ? norm(l.innerText).replace(/\s*\*$/, '') : '',
        required: !!(l && /\*\s*$/.test(norm(l.innerText))),
        options: boxes.map(b => { const t = b.querySelector('[data-component-name="Text"]'); return norm(t ? t.innerText : b.innerText); }),
        checked: boxes.some(b => { const i = b.querySelector('input'); return i && i.checked; }),
      };
    });
}`

type inhireGroup struct {
	Group    string   `json:"group"`
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Required bool     `json:"required"`
	Options  []string `json:"options"`
	Checked  bool     `json:"checked"`
}

// ask is the question given to the resolver: the diversity tab's group
// question says only "one of the groups below".
func (g inhireGroup) ask() string {
	if strings.HasPrefix(g.Name, "questionsDiversity.") && !strings.Contains(answer.Fold(g.Label), "divers") {
		return g.Label + " (grupo de diversidade)"
	}
	return g.Label
}

// inhireStep answers the checkbox groups and the list pickers of the step
// on screen that Site.Dropdowns did not cover.
func inhireStep(ctx context.Context, fl *filler, s Site) error {
	if err := fl.inhireGroups(ctx); err != nil {
		return err
	}
	known := map[string]bool{}
	for _, d := range s.Dropdowns {
		known[boxID(d.Box)] = true
	}
	r, err := fl.page.Timeout(5 * time.Second).Eval(`() => Array.from(document.querySelectorAll('form [data-component-name="Dropdown"][id]'))
		.filter(d => !d.dataset.jpDone && d.offsetParent !== null)
		.filter(d => { const i = d.querySelector('input[tabindex="-1"]'); return i && !i.value; })
		.map(d => { d.dataset.jpDone = '1'; return d.id; })`)
	if err != nil {
		return nil
	}
	var ids []string
	_ = json.Unmarshal([]byte(r.Value.JSON("", "")), &ids)
	for _, id := range ids {
		if known[id] {
			continue
		}
		if err := fl.dropdown(ctx, Dropdown{Box: `[id="` + id + `"]`}); err != nil {
			return err
		}
	}
	return nil
}

func (fl *filler) inhireGroups(ctx context.Context) error {
	r, err := fl.page.Timeout(5 * time.Second).Eval(inhireGroupsJS)
	if err != nil {
		return nil
	}
	var groups []inhireGroup
	_ = json.Unmarshal([]byte(r.Value.JSON("", "")), &groups)
	for _, g := range groups {
		done := `(g) => { const e = document.querySelector('[data-jp-group="' + g + '"]'); if (e) { e.dataset.jpDone = '1'; e.querySelectorAll('input').forEach(i => i.dataset.jpDone = '1'); } }`
		if _, err := fl.page.Timeout(3*time.Second).Eval(done, g.Group); err != nil {
			continue
		}
		if g.Checked || len(g.Options) == 0 {
			continue
		}
		q := Question{Label: g.Label, Kind: answer.KindCheckbox, Required: g.Required, Options: g.Options}
		a, ok, err := fl.res.Resolve(ctx, answer.Field{Label: g.ask(), Kind: answer.KindCheckbox, Required: g.Required, Options: g.Options})
		if err != nil {
			return err
		}
		if ok && a.Skip {
			fl.out.Skipped = append(fl.out.Skipped, Filled{Label: g.Label, Source: a.Source})
			continue
		}
		picks := a.Values
		if len(picks) == 0 && a.Value != "" {
			picks = []string{a.Value}
		}
		if !ok || len(picks) == 0 {
			fl.out.Unanswered = append(fl.out.Unanswered, q)
			continue
		}
		var clicked []string
		for _, p := range picks {
			i := answer.PickOption(p, g.Options)
			if i < 0 {
				continue
			}
			if err := fl.pacer.Field(ctx); err != nil {
				return err
			}
			if _, err := fl.page.Timeout(3*time.Second).Eval(`(g, i) => {
				document.querySelectorAll('[data-jp-tick]').forEach(e => e.removeAttribute('data-jp-tick'));
				const b = document.querySelectorAll('[data-jp-group="' + g + '"] label[data-component-name="Checkbox"]')[i];
				if (b) b.setAttribute('data-jp-tick', '1');
			}`, g.Group, i); err != nil {
				continue
			}
			box, err := fl.page.Timeout(3 * time.Second).Element(`[data-jp-tick]`)
			if err != nil {
				continue
			}
			_ = box.ScrollIntoView()
			if err := box.CancelTimeout().Timeout(5*time.Second).Click(proto.InputMouseButtonLeft, 1); err != nil {
				continue
			}
			_ = guard.Sleep(ctx, 300*time.Millisecond)
			if r, err := fl.page.Timeout(3 * time.Second).Eval(`() => { const i = document.querySelector('[data-jp-tick] input'); return !!(i && i.checked); }`); err != nil || !r.Value.Bool() {
				continue
			}
			_, _ = fl.page.Timeout(3 * time.Second).Eval(`() => document.querySelectorAll('[data-jp-tick]').forEach(e => e.removeAttribute('data-jp-tick'))`)
			clicked = append(clicked, g.Options[i])
		}
		if len(clicked) == 0 {
			q.Note = "could not tick " + strings.Join(picks, ", ")
			fl.out.Unanswered = append(fl.out.Unanswered, q)
			continue
		}
		fl.out.Filled = append(fl.out.Filled, Filled{Label: g.Label, Value: strings.Join(clicked, ", "), Source: a.Source})
	}
	return nil
}

// boxID is the element id a list picker selector names: "#country" or
// [id="questionsDiversity.x"].
func boxID(sel string) string {
	if strings.HasPrefix(sel, "#") {
		return sel[1:]
	}
	if strings.HasPrefix(sel, `[id="`) && strings.HasSuffix(sel, `"]`) {
		return sel[len(`[id="`) : len(sel)-2]
	}
	return ""
}
