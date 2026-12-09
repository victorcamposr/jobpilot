package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Jobicy reads the public API of jobicy.com, a board of remote jobs. The
// apply URL is the Jobicy posting (the board asks for the link back); the
// apply step reads the employer link from it.
type Jobicy struct {
	Client  *Client
	Tags    []string // tag searches (nil: DefaultJobicyTags)
	BaseURL string   // default https://jobicy.com
}

// DefaultJobicyTags are the tag searches when none are given.
var DefaultJobicyTags = []string{"golang"}

// NodeJobicyTags are searched too when Node.js is accepted.
var NodeJobicyTags = []string{"node.js"}

func (s *Jobicy) Name() string { return "jobicy" }

type jobicyJob struct {
	ID          json.Number `json:"id"`
	URL         string      `json:"url"`
	Title       string      `json:"jobTitle"`
	Company     string      `json:"companyName"`
	Industry    []string    `json:"jobIndustry"`
	Type        []string    `json:"jobType"`
	Geo         string      `json:"jobGeo"`
	Level       string      `json:"jobLevel"`
	Description string      `json:"jobDescription"`
	PubDate     string      `json:"pubDate"`
	SalaryMin   json.Number `json:"annualSalaryMin"`
	SalaryMax   json.Number `json:"annualSalaryMax"`
	Currency    string      `json:"salaryCurrency"`
}

// Fetch returns the jobs of every tag search, each once.
func (s *Jobicy) Fetch(ctx context.Context) ([]Job, error) {
	base := s.BaseURL
	if base == "" {
		base = "https://jobicy.com"
	}
	tags := s.Tags
	if len(tags) == 0 {
		tags = DefaultJobicyTags
	}
	var out []Job
	var errs []error
	seen := map[string]bool{}
	for _, tag := range tags {
		var resp struct {
			Jobs []jobicyJob `json:"jobs"`
		}
		u := base + "/api/v2/remote-jobs?count=100&tag=" + url.QueryEscape(tag)
		if _, err := s.Client.GetJSON(ctx, u, nil, &resp); err != nil {
			errs = append(errs, fmt.Errorf("%q: %w", tag, err))
			continue
		}
		for _, jj := range resp.Jobs {
			id := jj.ID.String()
			if id == "" || jj.URL == "" || seen[id] {
				continue
			}
			seen[id] = true
			desc := StripHTML(jj.Description)
			var salary string
			if v := joinNonEmpty(" - ", jj.SalaryMin.String(), jj.SalaryMax.String()); v != "" {
				salary = strings.TrimSpace(jj.Currency + " " + v + " a year")
			}
			out = append(out, Job{
				Source:      "jobicy",
				ExternalID:  id,
				Company:     strings.TrimSpace(fixMojibake(jj.Company)),
				Title:       strings.TrimSpace(fixMojibake(jj.Title)),
				Location:    jj.Geo,
				Remote:      true,
				Countries:   splitLocation(jj.Geo),
				Tags:        appendUnique(append(append([]string(nil), jj.Industry...), jj.Type...), jj.Level),
				Description: desc,
				ApplyURL:    jj.URL,
				PostedAt:    parseTime(jj.PubDate),
				Salary:      salary,
				Contract:    DetectContract(jj.Title, desc),
			})
		}
	}
	return out, errors.Join(errs...)
}
