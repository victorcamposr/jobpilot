package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Lever reads the public postings API of each company in the list.
type Lever struct {
	Client    *Client
	Companies []string
	BaseURL   string // default https://api.lever.co
}

func (l *Lever) Name() string { return "lever" }

func (l *Lever) Fetch(ctx context.Context) ([]Job, error) {
	base := l.BaseURL
	if base == "" {
		base = "https://api.lever.co"
	}
	return fetchEach(ctx, l.Companies, func(ctx context.Context, co string) ([]Job, error) {
		u := fmt.Sprintf("%s/v0/postings/%s?mode=json", base, url.PathEscape(co))
		body, _, err := l.Client.Get(ctx, u, nil)
		if err != nil {
			return nil, err
		}
		return parseLever(body, co)
	})
}

type leverJob struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	HostedURL  string `json:"hostedUrl"`
	ApplyURL   string `json:"applyUrl"`
	CreatedAt  int64  `json:"createdAt"`
	Country    string `json:"country"`
	Workplace  string `json:"workplaceType"`
	Desc       string `json:"descriptionPlain"`
	Additional string `json:"additionalPlain"`
	Categories struct {
		Commitment   string   `json:"commitment"`
		Department   string   `json:"department"`
		Location     string   `json:"location"`
		Team         string   `json:"team"`
		AllLocations []string `json:"allLocations"`
	} `json:"categories"`
	Lists []struct {
		Text    string `json:"text"`
		Content string `json:"content"`
	} `json:"lists"`
	SalaryRange *struct {
		Currency string  `json:"currency"`
		Interval string  `json:"interval"`
		Min      float64 `json:"min"`
		Max      float64 `json:"max"`
	} `json:"salaryRange"`
	SalaryDesc string `json:"salaryDescriptionPlain"`
}

func parseLever(body []byte, company string) ([]Job, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(body, &raws); err != nil {
		return nil, fmt.Errorf("lever: %w", err)
	}
	out := make([]Job, 0, len(raws))
	for _, raw := range raws {
		var j leverJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return nil, fmt.Errorf("lever: %w", err)
		}
		parts := []string{j.Desc}
		for _, li := range j.Lists {
			parts = append(parts, li.Text, StripHTML(li.Content))
		}
		parts = append(parts, j.Additional)
		desc := tidy(strings.Join(parts, "\n\n"))

		hints := appendUnique(nil, splitLocation(j.Categories.Location)...)
		for _, loc := range j.Categories.AllLocations {
			hints = appendUnique(hints, splitLocation(loc)...)
		}
		hints = appendUnique(hints, j.Country)

		salary := strings.TrimSpace(j.SalaryDesc)
		if r := j.SalaryRange; r != nil && r.Max > 0 {
			salary = joinNonEmpty(" ", fmt.Sprintf("%s %.0f-%.0f", r.Currency, r.Min, r.Max), r.Interval)
		}
		var remote bool
		switch strings.ToLower(j.Workplace) {
		case "remote":
			remote = true
		case "hybrid", "on-site", "onsite":
			remote = false
		default:
			remote = DetectRemote([]string{j.Categories.Location, j.Text}, desc)
		}
		var posted time.Time
		if j.CreatedAt > 0 {
			posted = time.UnixMilli(j.CreatedAt).UTC()
		}
		out = append(out, Job{
			Source:       "lever",
			ExternalID:   company + ":" + j.ID,
			Company:      displayName(company),
			Title:        strings.TrimSpace(j.Text),
			Location:     j.Categories.Location,
			Remote:       remote,
			Countries:    hints,
			Tags:         appendUnique(nil, j.Categories.Team, j.Categories.Department, j.Categories.Commitment),
			Description:  desc,
			ApplyURL:     j.HostedURL,
			PostedAt:     posted,
			Salary:       salary,
			Contract:     DetectContract(j.Text, j.Categories.Commitment, desc),
			LocalCompany: true,
			Raw:          raw,
		})
	}
	return out, nil
}
