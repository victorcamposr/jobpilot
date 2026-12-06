package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

// Ashby reads the public job board API of each company in the list.
type Ashby struct {
	Client    *Client
	Companies []string
	BaseURL   string // default https://api.ashbyhq.com
}

func (a *Ashby) Name() string { return "ashby" }

func (a *Ashby) Fetch(ctx context.Context) ([]Job, error) {
	base := a.BaseURL
	if base == "" {
		base = "https://api.ashbyhq.com"
	}
	return fetchEach(ctx, a.Companies, func(ctx context.Context, co string) ([]Job, error) {
		u := fmt.Sprintf("%s/posting-api/job-board/%s?includeCompensation=true", base, url.PathEscape(co))
		body, _, err := a.Client.Get(ctx, u, nil)
		if err != nil {
			return nil, err
		}
		return parseAshby(body, co)
	})
}

type ashbyAddress struct {
	PostalAddress struct {
		Locality string `json:"addressLocality"`
		Region   string `json:"addressRegion"`
		Country  string `json:"addressCountry"`
	} `json:"postalAddress"`
}

type ashbyJob struct {
	ID          string       `json:"id"`
	Title       string       `json:"title"`
	Department  string       `json:"department"`
	Team        string       `json:"team"`
	Employment  string       `json:"employmentType"`
	Location    string       `json:"location"`
	PublishedAt string       `json:"publishedAt"`
	IsListed    *bool        `json:"isListed"`
	IsRemote    bool         `json:"isRemote"`
	Workplace   string       `json:"workplaceType"`
	Address     ashbyAddress `json:"address"`
	Secondary   []struct {
		Location string       `json:"location"`
		Address  ashbyAddress `json:"address"`
	} `json:"secondaryLocations"`
	JobURL       string `json:"jobUrl"`
	DescPlain    string `json:"descriptionPlain"`
	DescHTML     string `json:"descriptionHtml"`
	Compensation *struct {
		TierSummary   *string `json:"compensationTierSummary"`
		SalarySummary *string `json:"scrapeableCompensationSalarySummary"`
	} `json:"compensation"`
}

func parseAshby(body []byte, company string) ([]Job, error) {
	var resp struct {
		Jobs []json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("ashby: %w", err)
	}
	out := make([]Job, 0, len(resp.Jobs))
	for _, raw := range resp.Jobs {
		var j ashbyJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return nil, fmt.Errorf("ashby: %w", err)
		}
		if j.IsListed != nil && !*j.IsListed {
			continue
		}
		desc := tidy(j.DescPlain)
		if desc == "" {
			desc = StripHTML(j.DescHTML)
		}
		hints := appendUnique(nil, splitLocation(j.Location)...)
		hints = appendUnique(hints, j.Address.PostalAddress.Country)
		for _, s := range j.Secondary {
			hints = appendUnique(hints, splitLocation(s.Location)...)
			hints = appendUnique(hints, s.Address.PostalAddress.Country)
		}
		var remote bool
		switch strings.ToLower(j.Workplace) {
		case "remote":
			remote = true
		case "hybrid", "onsite", "on-site":
			remote = false
		default:
			remote = j.IsRemote || DetectRemote([]string{j.Location, j.Title}, desc)
		}
		var salary string
		if c := j.Compensation; c != nil {
			if c.SalarySummary != nil {
				salary = *c.SalarySummary
			} else if c.TierSummary != nil {
				salary = *c.TierSummary
			}
		}
		out = append(out, Job{
			Source:       "ashby",
			ExternalID:   company + ":" + j.ID,
			Company:      displayName(company),
			Title:        strings.TrimSpace(j.Title),
			Location:     j.Location,
			Remote:       remote,
			Countries:    hints,
			Tags:         appendUnique(nil, j.Team, j.Department, j.Employment),
			Description:  desc,
			ApplyURL:     j.JobURL,
			PostedAt:     parseTime(j.PublishedAt),
			Salary:       salary,
			Contract:     DetectContract(j.Title, desc),
			LocalCompany: true,
			Raw:          raw,
		})
	}
	return out, nil
}

// displayName turns a board slug such as "acme-labs" into "Acme Labs".
func displayName(slug string) string {
	words := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' || r == '_' || r == ' ' })
	for i, w := range words {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}
