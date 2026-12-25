package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/guard"
)

// Solides prepares an application on <company>.vagas.solides.com.br, a
// Brazilian platform with one resume for every company. The site checks that
// resume against each job and lists the required fields still empty, so the
// adapter signs in, reads that list and takes a picture of the review page.
//
// It never saves and never submits, live or not: the review page ends in
// "Salvar e continuar" and what that button sends was never seen. The job
// goes to the owner with the link of the review page. It does not click the
// posting's own apply button either: with preApplyEnabled that button alone
// sends an application.
type Solides struct{}

func (Solides) Name() string { return "solides" }

func (Solides) Match(raw string) bool {
	_, ok := solidesVacancy(raw)
	return ok
}

var solidesJobPath = regexp.MustCompile(`^/vaga/(\d+)/?$`)

// solidesVacancy returns the job id of a posting
// (<company>.vagas.solides.com.br/vaga/<id>).
func solidesVacancy(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	sub, ok := strings.CutSuffix(strings.ToLower(u.Hostname()), ".vagas.solides.com.br")
	if !ok || sub == "" || sub == "perfil" || sub == "auth" || strings.Contains(sub, ".") {
		return "", false
	}
	m := solidesJobPath.FindStringSubmatch(u.Path)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// solidesResume is a tab of the resume page as seen for one job ("" is the
// first tab, "review" the last).
func solidesResume(vacancy, tab string) string {
	u := "https://perfil.vagas.solides.com.br/curriculo?vacancyId=" + vacancy + "&applicationSource=default"
	if tab != "" {
		u += "&aba=" + tab
	}
	return u
}

// solidesPosting is what the posting page says in its data block.
type solidesPosting struct {
	State           string            `json:"currentState"`
	Disabled        bool              `json:"isDisabled"`
	KillerQuestions []json.RawMessage `json:"killerQuestions"`
	Languages       []struct {
		Name  string `json:"name"`
		Level int    `json:"level"`
	} `json:"language"`
}

const solidesPostingJS = `() => {
  const el = document.getElementById('__NEXT_DATA__');
  const p = el ? JSON.parse(el.textContent).props?.pageProps : null;
  return p?.vacancy || null;
}`

// solidesLevels are the language levels, by the number the site gives them.
var solidesLevels = []string{"Nenhum", "Iniciante", "Básico", "Intermediário", "Avançado", "Fluente", "Domínio Pleno"}

func (p solidesPosting) closed() bool {
	return p.Disabled || (p.State != "" && p.State != "em_andamento")
}

// asks lists what the posting wants that the resume check does not cover.
func (p solidesPosting) asks() []string {
	var out []string
	for _, l := range p.Languages {
		s := l.Name
		if l.Level >= 0 && l.Level < len(solidesLevels) {
			s += " (" + solidesLevels[l.Level] + ")"
		}
		out = append(out, "asks for "+s)
	}
	if n := len(p.KillerQuestions); n > 0 {
		out = append(out, fmt.Sprintf("has %d elimination question(s)", n))
	}
	return out
}

// solidesCheck is the resume check in the side bar.
type solidesCheck struct {
	Shown   bool     `json:"shown"`
	Heading string   `json:"heading"`
	Missing []string `json:"missing"`
}

// solidesCheckJS reads the required fields the site says are empty: a
// heading followed by a list, whose texts are the field names.
const solidesCheckJS = `() => {
  const clean = (t) => (t || '').replace(/\s+/g, ' ').trim();
  const h = document.querySelector('[data-testid="missing-required-fields"]');
  if (!h) return { shown: false, heading: '', missing: [] };
  const list = h.nextElementSibling;
  const missing = list
    ? [...list.querySelectorAll('*')].filter((e) => !e.children.length).map((e) => clean(e.textContent)).filter(Boolean)
    : [];
  return { shown: true, heading: clean(h.textContent), missing };
}`

func evalInto(page *rod.Page, js string, to any) error {
	r, err := page.Timeout(10 * time.Second).Eval(js)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(r.Value.JSON("", "")), to)
}

var solidesNothingMissing = regexp.MustCompile(`(?i)^nenhum campo`)

// complete is an error when the check cannot be read either way.
func (c solidesCheck) complete() (bool, error) {
	switch {
	case !c.Shown:
		return false, errors.New("the resume page shows no check of the required fields")
	case len(c.Missing) > 0:
		return false, nil
	case solidesNothingMissing.MatchString(c.Heading):
		return true, nil
	}
	return false, fmt.Errorf("the resume check says %q and lists nothing", c.Heading)
}

func (s Solides) Apply(ctx context.Context, page *rod.Page, in Input) (Result, error) {
	c := common{name: s.Name()}
	res := Result{Adapter: s.Name(), Status: StatusFailed, URL: in.Job.ApplyURL}
	id, ok := solidesVacancy(in.Job.ApplyURL)
	if !ok {
		return res, fmt.Errorf("not a Sólides posting: %s", in.Job.ApplyURL)
	}
	if err := navigate(ctx, page, in.Job.ApplyURL); err != nil {
		return res, err
	}
	if ch, err := checkChallenge(page, false); err == nil && ch != nil {
		return c.challenged(page, in, res, ch)
	}
	var post *solidesPosting
	if err := evalInto(page, solidesPostingJS, &post); err != nil {
		return res, fmt.Errorf("read the posting: %w", err)
	}
	if post == nil {
		return res, errors.New("the posting page has no job data")
	}
	if post.closed() {
		return res, fmt.Errorf("%w: the site says %q", ErrClosed, post.State)
	}
	if in.SignIn != nil {
		if err := in.SignIn(ctx, page); err != nil {
			_ = saveScreenshot(page, in.Screenshot)
			res.Status, res.Screenshot, res.Note = StatusNeedsOwner, in.Screenshot, "solides sign-in: "+err.Error()
			return res, nil
		}
	}

	res.URL = solidesResume(id, "review")
	if err := navigate(ctx, page, solidesResume(id, "")); err != nil {
		return res, err
	}
	var check solidesCheck
	for end := time.Now().Add(in.renderTimeout()); ; {
		if ch, err := checkChallenge(page, true); err == nil && ch != nil {
			return c.challenged(page, in, res, ch)
		}
		if err := evalInto(page, solidesCheckJS, &check); err == nil && check.Shown {
			break
		}
		if time.Now().After(end) {
			break
		}
		if err := guard.Sleep(ctx, time.Second); err != nil {
			return res, err
		}
	}
	// The heading comes before the job's own fields are loaded: read it
	// again once the page is quiet.
	settle(ctx, page)
	if err := evalInto(page, solidesCheckJS, &check); err != nil {
		return res, fmt.Errorf("read the resume check: %w", err)
	}
	complete, err := check.complete()
	if err != nil {
		_ = saveScreenshot(page, in.Screenshot)
		res.Screenshot = in.Screenshot
		return res, err
	}
	if complete {
		if err := navigate(ctx, page, res.URL); err != nil {
			return res, err
		}
		settle(ctx, page)
	}
	if err := saveScreenshot(page, in.Screenshot); err != nil {
		return res, err
	}
	res.Screenshot = in.Screenshot
	for _, m := range check.Missing {
		res.Unanswered = append(res.Unanswered, Question{Label: m, Kind: answer.KindText, Required: true, Note: "empty in the Sólides resume"})
	}
	res.Status, res.Note = StatusNeedsOwner, solidesNote(res.URL, check.Missing, post.asks())
	return res, nil
}

// solidesNote tells the owner what is left to do by hand.
func solidesNote(review string, missing, asks []string) string {
	n := "resume complete for this job; review and send it at " + review
	if len(missing) > 0 {
		n = "the Sólides resume misses " + strings.Join(missing, ", ") + "; fill it and send at " + review
	}
	if len(asks) > 0 {
		n += " (the posting " + strings.Join(asks, "; ") + ")"
	}
	return n
}
