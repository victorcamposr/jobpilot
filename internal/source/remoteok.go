package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// RemoteOK reads the public API of remoteok.com. Its terms ask for a link back
// to the posting, which is the apply URL jobpilot keeps. Its tags are not
// kept: the board adds the searched tag and many unrelated ones to every
// posting, so they say nothing about the job.
type RemoteOK struct {
	Client  *Client
	Tag     string // default "golang"
	BaseURL string // default https://remoteok.com
}

func (r *RemoteOK) Name() string { return "remoteok" }

func (r *RemoteOK) Fetch(ctx context.Context) ([]Job, error) {
	base := r.BaseURL
	if base == "" {
		base = "https://remoteok.com"
	}
	tag := r.Tag
	if tag == "" {
		tag = "golang"
	}
	body, _, err := r.Client.Get(ctx, base+"/api?tag="+url.QueryEscape(tag), nil)
	if err != nil {
		return nil, err
	}
	return parseRemoteOK(body)
}

type remoteOKJob struct {
	ID          json.Number `json:"id"`
	Legal       string      `json:"legal"`
	Date        string      `json:"date"`
	Company     string      `json:"company"`
	Position    string      `json:"position"`
	Tags        []string    `json:"tags"`
	Description string      `json:"description"`
	Location    string      `json:"location"`
	ApplyURL    string      `json:"apply_url"`
	URL         string      `json:"url"`
	SalaryMin   float64     `json:"salary_min"`
	SalaryMax   float64     `json:"salary_max"`
}

func parseRemoteOK(body []byte) ([]Job, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(body, &raws); err != nil {
		return nil, fmt.Errorf("remoteok: %w", err)
	}
	out := make([]Job, 0, len(raws))
	for _, raw := range raws {
		var j remoteOKJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return nil, fmt.Errorf("remoteok: %w", err)
		}
		if j.Legal != "" || j.Position == "" {
			continue // the first element is the terms of service notice
		}
		var salary string
		if j.SalaryMax > 0 {
			salary = fmt.Sprintf("USD %.0f-%.0f annual", j.SalaryMin, j.SalaryMax)
		}
		link := j.URL
		if link == "" {
			link = j.ApplyURL
		}
		desc := fixMojibake(StripHTML(j.Description))
		j.Position, j.Company, j.Location = fixMojibake(j.Position), fixMojibake(j.Company), fixMojibake(j.Location)
		out = append(out, Job{
			Source:      "remoteok",
			ExternalID:  j.ID.String(),
			Company:     strings.TrimSpace(j.Company),
			Title:       strings.TrimSpace(j.Position),
			Location:    j.Location,
			Remote:      true,
			Countries:   splitLocation(j.Location),
			Description: desc,
			ApplyURL:    link,
			PostedAt:    parseTime(j.Date),
			Salary:      salary,
			Contract:    DetectContract(j.Position, desc),
			Raw:         raw,
		})
	}
	return out, nil
}
