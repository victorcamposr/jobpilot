package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Himalayas reads the public search API of himalayas.app. Its terms forbid
// redistributing the listings, so jobpilot only keeps them locally.
type Himalayas struct {
	Client   *Client
	Query    string // default "golang"
	BaseURL  string // default https://himalayas.app
	MaxPages int    // default 5, 20 jobs per page
}

func (h *Himalayas) Name() string { return "himalayas" }

func (h *Himalayas) Fetch(ctx context.Context) ([]Job, error) {
	base := h.BaseURL
	if base == "" {
		base = "https://himalayas.app"
	}
	q := h.Query
	if q == "" {
		q = "golang"
	}
	pages := h.MaxPages
	if pages <= 0 {
		pages = 5
	}
	var out []Job
	// The search pages with "page" (from 1); "offset" is ignored.
	for page := 1; page <= pages; page++ {
		u := fmt.Sprintf("%s/jobs/api/search?q=%s&page=%d", base, url.QueryEscape(q), page)
		body, _, err := h.Client.Get(ctx, u, nil)
		if err != nil {
			return out, err
		}
		jobs, total, limit, err := parseHimalayas(body)
		if err != nil {
			return out, err
		}
		out = append(out, jobs...)
		if len(jobs) == 0 || limit <= 0 || page*limit >= total {
			break
		}
	}
	return out, nil
}

type himalayasJob struct {
	Title          string   `json:"title"`
	CompanyName    string   `json:"companyName"`
	Employment     string   `json:"employmentType"`
	MinSalary      *float64 `json:"minSalary"`
	MaxSalary      *float64 `json:"maxSalary"`
	SalaryPeriod   string   `json:"salaryPeriod"`
	Currency       *string  `json:"currency"`
	Seniority      []string `json:"seniority"`
	Locations      []string `json:"locationRestrictions"`
	Categories     []string `json:"categories"`
	Description    string   `json:"description"`
	PubDate        int64    `json:"pubDate"`
	ApplicationURL string   `json:"applicationLink"`
	GUID           string   `json:"guid"`
}

func parseHimalayas(body []byte) (jobs []Job, total, limit int, err error) {
	var resp struct {
		TotalCount int               `json:"totalCount"`
		Limit      int               `json:"limit"`
		Jobs       []json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, 0, 0, fmt.Errorf("himalayas: %w", err)
	}
	for _, raw := range resp.Jobs {
		var j himalayasJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return nil, 0, 0, fmt.Errorf("himalayas: %w", err)
		}
		hints := appendUnique(nil, j.Locations...)
		if len(hints) == 0 {
			hints = []string{"Worldwide"}
		}
		var salary string
		if j.MinSalary != nil || j.MaxSalary != nil {
			cur := ""
			if j.Currency != nil {
				cur = *j.Currency
			}
			salary = joinNonEmpty(" ", cur, rangeText(j.MinSalary, j.MaxSalary), j.SalaryPeriod)
		}
		var tags []string
		for _, c := range j.Categories {
			tags = appendUnique(tags, strings.ReplaceAll(c, "-", " "))
		}
		tags = appendUnique(tags, j.Seniority...)
		var posted time.Time
		if j.PubDate > 0 {
			posted = time.Unix(j.PubDate, 0).UTC()
		}
		id := j.GUID
		if id == "" {
			id = j.ApplicationURL
		}
		desc := StripHTML(j.Description)
		jobs = append(jobs, Job{
			Source:      "himalayas",
			ExternalID:  id,
			Company:     strings.TrimSpace(j.CompanyName),
			Title:       strings.TrimSpace(j.Title),
			Location:    strings.Join(j.Locations, ", "),
			Remote:      true,
			Countries:   hints,
			Tags:        tags,
			Description: desc,
			ApplyURL:    j.ApplicationURL,
			PostedAt:    posted,
			Salary:      salary,
			Contract:    DetectContract(j.Title, desc),
			Raw:         raw,
		})
	}
	return jobs, resp.TotalCount, resp.Limit, nil
}

func rangeText(lo, hi *float64) string {
	f := func(p *float64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatFloat(*p, 'f', -1, 64)
	}
	a, b := f(lo), f(hi)
	switch {
	case a != "" && b != "":
		return a + "-" + b
	case a != "":
		return "from " + a
	default:
		return "up to " + b
	}
}
