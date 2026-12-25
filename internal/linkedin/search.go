package linkedin

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/source"
)

var (
	//go:embed cards.js
	cardsJS string
	//go:embed detail.js
	detailJS string
	//go:embed applied.js
	appliedJS string
)

func init() {
	cardsJS, detailJS, appliedJS = stripComment(cardsJS), stripComment(detailJS), stripComment(appliedJS)
}

// AppliedText returns the text by which the page says the application was
// sent ("Candidatura enviada", "Applied"), or "" when it does not say so.
func AppliedText(page *rod.Page) (string, error) {
	res, err := page.Timeout(10 * time.Second).Eval(appliedJS)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Value.String()), nil
}

// stripComment drops the leading comment: the function must come first.
func stripComment(js string) string {
	lines := strings.Split(js, "\n")
	for len(lines) > 0 && strings.HasPrefix(strings.TrimSpace(lines[0]), "//") {
		lines = lines[1:]
	}
	return strings.Join(lines, "\n")
}

// PageSize is the number of cards on a results page.
const PageSize = 25

// SearchURL builds the results URL of a query, page 0-based.
func SearchURL(s Settings, query string, page int) string {
	v := url.Values{}
	v.Set("keywords", query)
	if s.GeoID != "" {
		v.Set("geoId", s.GeoID)
	}
	if s.Location != "" {
		v.Set("location", s.Location)
	}
	if s.RemoteOnly {
		v.Set("f_WT", "2")
	}
	if s.PostedWithinDays > 0 {
		v.Set("f_TPR", "r"+strconv.Itoa(s.PostedWithinDays*86400))
	}
	if s.easyApply {
		v.Set("f_AL", "true")
	}
	v.Set("sortBy", "DD")
	if page > 0 {
		v.Set("start", strconv.Itoa(page*PageSize))
	}
	return "https://www.linkedin.com/jobs/search/?" + v.Encode()
}

// ChallengeError is returned when LinkedIn asks for a human (checkpoint,
// captcha, unusual activity, sign-in wall). The platform must be paused.
type ChallengeError struct{ Challenge guard.Challenge }

func (e *ChallengeError) Error() string {
	return "linkedin asked for a human: " + e.Challenge.Kind + ": " + e.Challenge.Reason
}

// QueryStats counts what one query gave.
type QueryStats struct {
	Query  string
	Pages  int
	Cards  int // cards listed
	Known  int // already in the store, not opened
	Read   int // postings opened and read
	Failed int // postings that could not be read
}

// Search is the LinkedIn source. It drives a signed-in browser page.
type Search struct {
	Settings Settings
	// Page opens the browser page to use and returns its closer.
	Page func(ctx context.Context) (*rod.Page, func(), error)
	// Known reports whether a job id is already stored; known postings are
	// not opened again.
	Known func(ctx context.Context, id string) bool
	Now   func() time.Time
	Log   io.Writer
	// Sleep waits between page loads (tests replace it).
	Sleep func(ctx context.Context, d time.Duration) error

	Stats []QueryStats
	rnd   *rand.Rand
}

// Name implements source.Source.
func (s *Search) Name() string { return SourceName }

func (s *Search) logf(format string, a ...any) {
	if s.Log != nil {
		fmt.Fprintf(s.Log, format+"\n", a...)
	}
}

func (s *Search) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// pause waits a human interval between two loads.
func (s *Search) pause(ctx context.Context) error {
	if s.rnd == nil {
		s.rnd = rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 0x6c696e))
	}
	r := s.Settings.PageDelayS
	ms := r.Min * 1000
	if r.Max > r.Min {
		ms += s.rnd.IntN((r.Max - r.Min) * 1000)
	}
	sleep := s.Sleep
	if sleep == nil {
		sleep = guard.Sleep
	}
	return sleep(ctx, time.Duration(ms)*time.Millisecond)
}

// Fetch implements source.Source: every query, up to MaxPages pages each.
func (s *Search) Fetch(ctx context.Context) ([]source.Job, error) {
	if err := s.Settings.Validate(); err != nil {
		return nil, err
	}
	page, closePage, err := s.Page(ctx)
	if err != nil {
		return nil, err
	}
	defer closePage()
	var jobs []source.Job
	seen := map[string]bool{}
	var errs []error
	places := s.Settings.Places()
	passes := []bool{false}
	if s.Settings.EasyApplyPass {
		passes = append(passes, true)
	}
	for _, easy := range passes {
		for i, pl := range places {
			at := s.Settings.At(pl)
			if easy {
				at = at.WithEasyApply()
			}
			for _, q := range at.Queries {
				label := q
				if i > 0 {
					label = q + " @ " + pl.Location
				}
				if easy {
					label += " [easy apply]"
				}
				st, got, err := s.query(ctx, page, at, q, label, seen)
				s.Stats = append(s.Stats, st)
				jobs = append(jobs, got...)
				var ce *ChallengeError
				if errors.As(err, &ce) || ctx.Err() != nil {
					return jobs, err
				}
				if err != nil {
					errs = append(errs, fmt.Errorf("%q: %w", label, err))
				}
			}
		}
	}
	return jobs, errors.Join(errs...)
}

func (s *Search) query(ctx context.Context, page *rod.Page, at Settings, q, label string, seen map[string]bool) (QueryStats, []source.Job, error) {
	st := QueryStats{Query: label}
	var jobs []source.Job
	var prevFirst string
	for pg := 0; pg < at.MaxPages; pg++ {
		if err := s.pause(ctx); err != nil {
			return st, jobs, err
		}
		target := SearchURL(at, q, pg)
		s.logf("linkedin: %q page %d", label, pg+1)
		if err := open(ctx, page, target); err != nil {
			return st, jobs, err
		}
		if err := s.challenge(page); err != nil {
			return st, jobs, err
		}
		cards, err := s.loadCards(ctx, page)
		if err != nil {
			return st, jobs, err
		}
		if len(cards) == 0 || cards[0].ID == prevFirst {
			break // no results, or the page number was ignored
		}
		prevFirst = cards[0].ID
		st.Pages++
		st.Cards += len(cards)
		for _, c := range cards {
			if seen[c.ID] {
				continue
			}
			seen[c.ID] = true
			if s.Known != nil && s.Known(ctx, c.ID) {
				st.Known++
				continue
			}
			if err := s.pause(ctx); err != nil {
				return st, jobs, err
			}
			p, err := s.openCard(ctx, page, c)
			if err != nil {
				var ce *ChallengeError
				if errors.As(err, &ce) || ctx.Err() != nil {
					return st, jobs, err
				}
				s.logf("linkedin: job %s: %v", c.ID, err)
				st.Failed++
				continue
			}
			st.Read++
			j := p.Job()
			j.Query = label
			jobs = append(jobs, j)
		}
		if len(cards) < PageSize {
			break
		}
	}
	return st, jobs, nil
}

func open(ctx context.Context, page *rod.Page, target string) error {
	p := page.Context(ctx).Timeout(45 * time.Second)
	if err := p.Navigate(target); err != nil {
		return fmt.Errorf("open %s: %w", target, err)
	}
	// /jobs/search/ redirects to /jobs/search-results/ in the page, which
	// can drop the load wait: wait again on the new document.
	var err error
	for try := 0; try < 3; try++ {
		if err = p.WaitLoad(); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := guard.Sleep(ctx, 2*time.Second); err != nil {
			return err
		}
	}
	return fmt.Errorf("load %s: %w", target, err)
}

// challenge returns a ChallengeError when the page asks for a human or
// shows the sign-in page.
func (s *Search) challenge(page *rod.Page) error {
	ch, err := browser.Challenge(page, true)
	if err != nil || ch == nil {
		return nil
	}
	return &ChallengeError{Challenge: *ch}
}

// Cards reads the cards of the results page.
func Cards(page *rod.Page) ([]Card, error) {
	res, err := page.Timeout(15 * time.Second).Eval(cardsJS)
	if err != nil {
		return nil, fmt.Errorf("read cards: %w", err)
	}
	var cards []Card
	if err := json.Unmarshal([]byte(res.Value.JSON("", "")), &cards); err != nil {
		return nil, fmt.Errorf("read cards: %w", err)
	}
	return cards, nil
}

// ReadDetail reads the posting shown on the page.
func ReadDetail(page *rod.Page) (Detail, error) {
	var d Detail
	res, err := page.Timeout(15 * time.Second).Eval(detailJS)
	if err != nil {
		return d, fmt.Errorf("read posting: %w", err)
	}
	if err := json.Unmarshal([]byte(res.Value.JSON("", "")), &d); err != nil {
		return d, fmt.Errorf("read posting: %w", err)
	}
	return d, nil
}

// noResultsRe is the empty-search page.
var noResultsRe = `(nenhuma vaga|no matching jobs|não encontramos|we couldn.t find|nenhum resultado|no results)`

// loadCards waits for the list, scrolls it to the end (cards render
// lazily) and reads every card.
func (s *Search) loadCards(ctx context.Context, page *rod.Page) ([]Card, error) {
	deadline := time.Now().Add(25 * time.Second)
	var cards []Card
	for time.Now().Before(deadline) {
		var err error
		if cards, err = Cards(page); err == nil && len(cards) > 0 {
			break
		}
		if empty, _ := page.Eval(`(re) => new RegExp(re, 'i').test((document.body && document.body.innerText || '').slice(0, 3000))`, noResultsRe); empty != nil && empty.Value.Bool() {
			return nil, nil
		}
		if err := guard.Sleep(ctx, time.Second); err != nil {
			return nil, err
		}
	}
	if len(cards) == 0 {
		if err := s.challenge(page); err != nil {
			return nil, err
		}
		return nil, errors.New("the results list did not load")
	}
	// Scroll the list a few screens at a time, like a reader.
	for i := 0; i < 12; i++ {
		res, err := page.Eval(scrollListJS)
		if err != nil || !res.Value.Bool() {
			break
		}
		if err := guard.Sleep(ctx, 700*time.Millisecond+time.Duration(s.rndInt(600))*time.Millisecond); err != nil {
			return nil, err
		}
	}
	more, err := Cards(page)
	if err == nil && len(more) >= len(cards) {
		cards = more
	}
	return cards, nil
}

func (s *Search) rndInt(n int) int {
	if s.rnd == nil {
		s.rnd = rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 0x6c696e))
	}
	return s.rnd.IntN(n)
}

// scrollListJS scrolls the scrollable box around the cards one screen down;
// false when it is at the end.
const scrollListJS = `() => {
	const card = document.querySelector('[componentkey^="job-card-component-ref-"], [data-occludable-job-id]');
	let box = card;
	while (box && box !== document.body) {
		const cs = getComputedStyle(box);
		if (/(auto|scroll)/.test(cs.overflowY) && box.scrollHeight > box.clientHeight + 4) break;
		box = box.parentElement;
	}
	if (!box || box === document.body) {
		const before = window.scrollY;
		window.scrollBy(0, window.innerHeight * 0.8);
		return window.scrollY > before;
	}
	const before = box.scrollTop;
	box.scrollTop = before + box.clientHeight * 0.8;
	return box.scrollTop > before;
}`

// openCard clicks a card, waits for its posting in the detail panel and
// reads it.
func (s *Search) openCard(ctx context.Context, page *rod.Page, c Card) (Posting, error) {
	el, err := page.Context(ctx).Timeout(8 * time.Second).Element(`[componentkey="job-card-component-ref-` + c.ID + `"], [data-occludable-job-id="` + c.ID + `"], [data-job-id="` + c.ID + `"]`)
	if err != nil {
		return Posting{}, fmt.Errorf("card not found: %w", err)
	}
	el = el.CancelTimeout()
	_ = el.ScrollIntoView()
	if err := el.Timeout(8*time.Second).Click(proto.InputMouseButtonLeft, 1); err != nil {
		if _, err := el.Eval(`function() { this.click(); }`); err != nil {
			return Posting{}, fmt.Errorf("click card: %w", err)
		}
	}
	var d Detail
	deadline := time.Now().Add(15 * time.Second)
	for {
		if err := guard.Sleep(ctx, 800*time.Millisecond); err != nil {
			return Posting{}, err
		}
		var err error
		d, err = ReadDetail(page)
		if err == nil && d.JobID == c.ID && d.HasTopCard && d.Description != "" && (d.ApplyLabel != "" || d.AlreadyText != "" || d.ClosedText != "") {
			break
		}
		if time.Now().After(deadline) {
			if err := s.challenge(page); err != nil {
				return Posting{}, err
			}
			if d.JobID != c.ID {
				return Posting{}, fmt.Errorf("the panel did not switch to the posting (shows %q)", d.JobID)
			}
			break // read what is there
		}
	}
	if err := s.challenge(page); err != nil {
		return Posting{}, err
	}
	p := Normalize(d, c, s.now())
	if p.Title == "" || p.Company == "" {
		return p, errors.New("posting without title or company")
	}
	return p, nil
}

// ReadPosting opens a posting page and reads it (the apply adapters use it
// to refresh a job before applying).
func ReadPosting(ctx context.Context, page *rod.Page, id string, now time.Time) (Posting, Detail, error) {
	if err := open(ctx, page, ViewURL(id)); err != nil {
		return Posting{}, Detail{}, err
	}
	var d Detail
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if err := guard.Sleep(ctx, time.Second); err != nil {
			return Posting{}, d, err
		}
		var err error
		if d, err = ReadDetail(page); err != nil {
			continue
		}
		if d.AlreadyText == "" {
			// An applied posting has no apply button: the status card says it.
			if t, err := AppliedText(page); err == nil && t != "" {
				d.AlreadyText = t
			}
		}
		if d.AlreadyText != "" || (d.HasTopCard && (d.ApplyLabel != "" || d.ClosedText != "")) {
			break
		}
	}
	if ch, err := browser.Challenge(page, true); err == nil && ch != nil {
		return Posting{}, d, &ChallengeError{Challenge: *ch}
	}
	if d.JobID == "" {
		d.JobID = id
	}
	return Normalize(d, Card{ID: id}, now), d, nil
}
