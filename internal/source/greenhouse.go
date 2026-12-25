package source

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Greenhouse reads the public job board API of each company in the list.
type Greenhouse struct {
	Client    *Client
	Companies []string
	BaseURL   string // default https://boards-api.greenhouse.io
	// RemoteOnly drops the other jobs: a board lists every opening of the
	// company, sales and offices included.
	RemoteOnly bool
}

func (g *Greenhouse) Name() string { return "greenhouse" }

func (g *Greenhouse) Fetch(ctx context.Context) ([]Job, error) {
	base := g.BaseURL
	if base == "" {
		base = "https://boards-api.greenhouse.io"
	}
	return fetchEach(ctx, g.Companies, func(ctx context.Context, co string) ([]Job, error) {
		u := fmt.Sprintf("%s/v1/boards/%s/jobs?content=true", base, url.PathEscape(co))
		body, _, err := g.Client.Get(ctx, u, nil)
		if err != nil {
			return nil, err
		}
		jobs, err := parseGreenhouse(body, co)
		if g.RemoteOnly {
			jobs = slices.DeleteFunc(jobs, func(j Job) bool { return !j.Remote })
		}
		return jobs, err
	})
}

type ghJob struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	AbsoluteURL string `json:"absolute_url"`
	CompanyName string `json:"company_name"`
	UpdatedAt   string `json:"updated_at"`
	FirstPub    string `json:"first_published"`
	Content     string `json:"content"`
	Location    struct {
		Name string `json:"name"`
	} `json:"location"`
	Offices []struct {
		Name     string `json:"name"`
		Location string `json:"location"`
	} `json:"offices"`
	Departments []struct {
		Name string `json:"name"`
	} `json:"departments"`
}

func parseGreenhouse(body []byte, company string) ([]Job, error) {
	var resp struct {
		Jobs []json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("greenhouse: %w", err)
	}
	out := make([]Job, 0, len(resp.Jobs))
	for _, raw := range resp.Jobs {
		var j ghJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return nil, fmt.Errorf("greenhouse: %w", err)
		}
		desc := StripHTML(html.UnescapeString(j.Content))
		name := j.CompanyName
		if i := strings.Index(name, " - "); i > 0 {
			name = name[:i] // boards named "Acme - LinkedIn"
		}
		if name == "" {
			name = company
		}
		short := []string{j.Location.Name, j.Title}
		var hints []string
		hints = appendUnique(hints, splitLocation(j.Location.Name)...)
		for _, o := range j.Offices {
			short = append(short, o.Name)
			hints = appendUnique(hints, splitLocation(o.Location)...)
		}
		var tags []string
		for _, d := range j.Departments {
			tags = appendUnique(tags, d.Name)
		}
		posted := parseTime(j.FirstPub)
		if posted.IsZero() {
			posted = parseTime(j.UpdatedAt)
		}
		out = append(out, Job{
			Source:       "greenhouse",
			ExternalID:   company + ":" + strconv.FormatInt(j.ID, 10),
			Company:      strings.TrimSpace(name),
			Title:        strings.TrimSpace(j.Title),
			Location:     j.Location.Name,
			Remote:       DetectRemote(short, desc),
			Countries:    hints,
			Tags:         tags,
			Description:  desc,
			ApplyURL:     j.AbsoluteURL,
			PostedAt:     posted,
			Contract:     DetectContract(j.Title, desc),
			LocalCompany: true,
			Raw:          raw,
		})
	}
	return out, nil
}

// parseTime accepts RFC 3339 with or without a zone, and plain dates.
func parseTime(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04:05.000-0700", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
