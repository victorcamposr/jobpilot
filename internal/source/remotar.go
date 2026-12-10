package source

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Remotar reads the public search API of remotar.com.br, a Brazilian board
// of remote jobs. Every posting links to the employer's own page (Gupy,
// inhire, Greenhouse...), which becomes the apply URL.
type Remotar struct {
	Client   *Client
	Terms    []string // searches (nil: DefaultRemotarTerms)
	BaseURL  string   // default https://api.remotar.com.br
	MaxPages int      // result pages per term (0: 5); 50 jobs a page
	// MaxAge drops older postings (0: 30 days). Remotar keeps a job listed
	// after the employer closes it; an old one is often gone.
	MaxAge time.Duration
	Now    func() time.Time
}

// DefaultRemotarTerms are the searches when none are given.
var DefaultRemotarTerms = []string{"golang", "go developer", "desenvolvedor go"}

// NodeRemotarTerms are searched too when Node.js is accepted. The search
// is literal: "nodejs" finds many more jobs than "node.js".
var NodeRemotarTerms = []string{"nodejs", "node.js"}

func (r *Remotar) Name() string { return "remotar" }

type remotarPage struct {
	Meta struct {
		LastPage int `json:"last_page"`
	} `json:"meta"`
	Data []remotarJob `json:"data"`
}

type remotarJob struct {
	ID                 json.Number `json:"id"`
	Title              string      `json:"title"`
	Subtitle           string      `json:"subtitle"`
	Description        string      `json:"description"`
	CompanyDisplayName string      `json:"companyDisplayName"`
	Company            struct {
		Name string `json:"name"`
	} `json:"company"`
	City         string `json:"city"`
	State        string `json:"state"`
	Type         string `json:"type"`
	ExternalLink string `json:"externalLink"`
	Expired      bool   `json:"expired"`
	Active       *bool  `json:"active"`
	CreatedAt    string `json:"createdAt"`
	Country      *struct {
		Name string `json:"name"`
	} `json:"country"`
	JobTags []struct {
		Tag struct {
			Name string `json:"name"`
		} `json:"tag"`
	} `json:"jobTags"`
	JobSalary *struct {
		From     *float64 `json:"from"`
		To       *float64 `json:"to"`
		Currency string   `json:"currency"`
		Type     string   `json:"type"`
	} `json:"jobSalary"`
}

// Fetch runs every term and returns each job once.
func (r *Remotar) Fetch(ctx context.Context) ([]Job, error) {
	base := r.BaseURL
	if base == "" {
		base = "https://api.remotar.com.br"
	}
	terms := r.Terms
	if len(terms) == 0 {
		terms = DefaultRemotarTerms
	}
	maxPages := r.MaxPages
	if maxPages <= 0 {
		maxPages = 5
	}
	maxAge := r.MaxAge
	if maxAge <= 0 {
		maxAge = 30 * 24 * time.Hour
	}
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	oldest := now().Add(-maxAge)
	var out []Job
	var errs []error
	seen := map[string]bool{}
	for _, t := range terms {
		for pg := 1; pg <= maxPages; pg++ {
			if err := ctx.Err(); err != nil {
				return out, errors.Join(append(errs, err)...)
			}
			u := base + "/jobs?search=" + url.QueryEscape(t) + "&page=" + strconv.Itoa(pg)
			var p remotarPage
			if _, err := r.Client.GetJSON(ctx, u, nil, &p); err != nil {
				errs = append(errs, fmt.Errorf("%q page %d: %w", t, pg, err))
				break
			}
			for _, rj := range p.Data {
				j, ok := rj.job()
				if !ok || seen[j.ExternalID] || (!j.PostedAt.IsZero() && j.PostedAt.Before(oldest)) {
					continue
				}
				seen[j.ExternalID] = true
				out = append(out, j)
			}
			if pg >= p.Meta.LastPage {
				break
			}
		}
	}
	return out, errors.Join(errs...)
}

func (rj remotarJob) job() (Job, bool) {
	id := rj.ID.String()
	apply := remotarApplyURL(rj.ExternalLink)
	if id == "" || rj.Title == "" || apply == "" || rj.Expired || (rj.Active != nil && !*rj.Active) {
		return Job{}, false
	}
	company := strings.TrimSpace(rj.CompanyDisplayName)
	if company == "" {
		company = strings.TrimSpace(rj.Company.Name)
	}
	var tags []string
	for _, t := range rj.JobTags {
		tags = appendUnique(tags, stripSymbols(t.Tag.Name))
	}
	desc := StripHTML(rj.Description)
	remote := rj.Type == "remote"
	loc := joinNonEmpty(", ", rj.City, rj.State)
	if remote {
		loc = strings.TrimSpace("Remote " + loc)
	}
	var countries []string
	if rj.Country != nil && rj.Country.Name != "" {
		countries = []string{rj.Country.Name}
	}
	return Job{
		Source:      "remotar",
		ExternalID:  id,
		Company:     company,
		Title:       strings.TrimSpace(rj.Title),
		Location:    loc,
		Remote:      remote,
		Countries:   countries,
		Tags:        tags,
		Description: desc,
		ApplyURL:    apply,
		PostedAt:    parseTime(rj.CreatedAt),
		Salary:      rj.salary(),
		Contract:    DetectContract(rj.Title, desc),
	}, true
}

func (rj remotarJob) salary() string {
	s := rj.JobSalary
	if s == nil || s.Type == "uninformed" || (s.From == nil && s.To == nil) {
		return ""
	}
	num := func(f *float64) string {
		if f == nil || *f <= 0 {
			return ""
		}
		return strconv.FormatFloat(*f/100, 'f', -1, 64) // the API sends cents
	}
	v := joinNonEmpty(" - ", num(s.From), num(s.To))
	if v == "" {
		return ""
	}
	return strings.TrimSpace(s.Currency + " " + v)
}

// remotarApplyURL cleans the employer link of a Remotar job: it drops the
// utm_* tracking and turns a Gupy share link (/job/<base64>) into the job
// page Gupy's adapter knows (/jobs/<id>).
func remotarApplyURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(k, "utm_") || k == "jobBoardSource" {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	if strings.HasSuffix(u.Hostname(), ".gupy.io") && strings.HasPrefix(u.Path, "/job/") {
		if id := gupyShareID(strings.TrimPrefix(u.Path, "/job/")); id > 0 {
			if page, ok := GupyJobURL(raw, id); ok {
				return page
			}
		}
	}
	return u.String()
}

// gupyShareID reads the job id of a Gupy share token, base64 of
// {"jobId":123,"source":"..."}.
func gupyShareID(token string) int64 {
	token = strings.TrimRight(token, "=")
	data, err := base64.RawURLEncoding.DecodeString(strings.NewReplacer("+", "-", "/", "_").Replace(token))
	if err != nil {
		return 0
	}
	var v struct {
		JobID int64 `json:"jobId"`
	}
	if json.Unmarshal(data, &v) != nil {
		return 0
	}
	return v.JobID
}

// stripSymbols drops emoji and other symbols ("🧓🏽 Sênior" -> "Sênior").
func stripSymbols(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsSpace(r) || strings.ContainsRune("+#.-/", r) {
			return r
		}
		return -1
	}, s)
	return strings.TrimSpace(s)
}
