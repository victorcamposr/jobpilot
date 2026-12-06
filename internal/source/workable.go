package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// Workable reads the public widget API of each company in the list.
//
// Workable throttles a client that asks for many accounts that do not exist,
// so keep companies.yaml clean: a slug that answers 404 should be removed.
type Workable struct {
	Client    *Client
	Companies []string
	BaseURL   string // default https://apply.workable.com
}

func (w *Workable) Name() string { return "workable" }

func (w *Workable) Fetch(ctx context.Context) ([]Job, error) {
	base := w.BaseURL
	if base == "" {
		base = "https://apply.workable.com"
	}
	return fetchEach(ctx, w.Companies, func(ctx context.Context, co string) ([]Job, error) {
		u := fmt.Sprintf("%s/api/v1/widget/accounts/%s?details=true", base, url.PathEscape(co))
		body, _, err := w.Client.Get(ctx, u, nil)
		if err != nil {
			return nil, err
		}
		return parseWorkable(body, co)
	})
}

type workableJob struct {
	Title         string `json:"title"`
	Shortcode     string `json:"shortcode"`
	Employment    string `json:"employment_type"`
	Telecommuting bool   `json:"telecommuting"`
	Department    string `json:"department"`
	URL           string `json:"url"`
	Shortlink     string `json:"shortlink"`
	PublishedOn   string `json:"published_on"`
	CreatedAt     string `json:"created_at"`
	Country       string `json:"country"`
	City          string `json:"city"`
	State         string `json:"state"`
	Experience    string `json:"experience"`
	Function      string `json:"function"`
	Description   string `json:"description"`
	Locations     []struct {
		Country     string `json:"country"`
		CountryCode string `json:"countryCode"`
		City        string `json:"city"`
		Region      string `json:"region"`
		Hidden      bool   `json:"hidden"`
	} `json:"locations"`
}

func parseWorkable(body []byte, company string) ([]Job, error) {
	var resp struct {
		Name string            `json:"name"`
		Jobs []json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("workable: %w", err)
	}
	name := strings.TrimSpace(resp.Name)
	if name == "" {
		name = displayName(company)
	}
	out := make([]Job, 0, len(resp.Jobs))
	// The widget lists a job once per location, with the same shortcode:
	// those entries become one job with every location.
	seen := map[string]int{}
	for _, raw := range resp.Jobs {
		var j workableJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return nil, fmt.Errorf("workable: %w", err)
		}
		loc := joinNonEmpty(", ", j.City, j.State, j.Country)
		hints := appendUnique(nil, j.Country)
		for _, l := range j.Locations {
			if !l.Hidden {
				hints = appendUnique(hints, l.Country)
			}
		}
		if i, dup := seen[j.Shortcode]; dup && j.Shortcode != "" {
			out[i].Countries = appendUnique(out[i].Countries, hints...)
			if !strings.Contains(out[i].Location, loc) {
				out[i].Location = joinNonEmpty("; ", out[i].Location, loc)
			}
			continue
		}
		seen[j.Shortcode] = len(out)
		desc := StripHTML(j.Description)
		apply := j.URL
		if apply == "" {
			apply = j.Shortlink
		}
		posted := parseTime(j.PublishedOn)
		if posted.IsZero() {
			posted = parseTime(j.CreatedAt)
		}
		out = append(out, Job{
			Source:       "workable",
			ExternalID:   company + ":" + j.Shortcode,
			Company:      name,
			Title:        strings.TrimSpace(j.Title),
			Location:     loc,
			Remote:       j.Telecommuting || DetectRemote([]string{loc, j.Title}, desc),
			Countries:    hints,
			Tags:         appendUnique(nil, j.Department, j.Function, j.Experience, j.Employment),
			Description:  desc,
			ApplyURL:     apply,
			PostedAt:     posted,
			Contract:     DetectContract(j.Title, j.Employment, desc),
			LocalCompany: true,
			Raw:          raw,
		})
	}
	return out, nil
}
