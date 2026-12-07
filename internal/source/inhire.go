package source

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"
)

// Inhire reads the public career page API of inhire.app (one tenant per
// company). The employer finder uses it to find a board job's own page;
// the list has titles and work places, not descriptions.
type Inhire struct {
	Client    *Client
	Companies []string // inhire.app tenants (the subdomain)
	BaseURL   string   // default https://api.inhire.app
}

func (s *Inhire) Name() string { return "inhire" }

type inhirePage struct {
	TenantName string `json:"tenantName"`
	JobsPage   []struct {
		JobID         string `json:"jobId"`
		DisplayName   string `json:"displayName"`
		Status        string `json:"status"`
		WorkplaceType string `json:"workplaceType"`
		Location      string `json:"location"`
	} `json:"jobsPage"`
}

// Fetch returns the published jobs of every tenant.
func (s *Inhire) Fetch(ctx context.Context) ([]Job, error) {
	base := s.BaseURL
	if base == "" {
		base = "https://api.inhire.app"
	}
	var out []Job
	var errs []error
	for _, tenant := range s.Companies {
		var p inhirePage
		h := http.Header{"X-Tenant": []string{tenant}}
		if _, err := s.Client.GetJSON(ctx, base+"/job-posts/public/pages", h, &p); err != nil {
			errs = append(errs, fmt.Errorf("inhire %s: %w", tenant, err))
			continue
		}
		for _, j := range p.JobsPage {
			if j.JobID == "" || (j.Status != "" && j.Status != "published") {
				continue
			}
			company := p.TenantName
			if company == "" {
				company = tenant
			}
			title := inhireText(j.DisplayName)
			// The page needs a slug after the id (any text: the id is what
			// counts); without it inhire.app shows its 404.
			slug := strings.ReplaceAll(TitleKey(title), " ", "-")
			if slug == "" {
				slug = "vaga"
			}
			out = append(out, Job{
				Source:     "inhire",
				ExternalID: tenant + "/" + j.JobID,
				Company:    company,
				Title:      title,
				Location:   j.Location,
				Remote:     strings.EqualFold(j.WorkplaceType, "remote"),
				ApplyURL:   "https://" + tenant + ".inhire.app/vagas/" + j.JobID + "/" + slug,
			})
		}
	}
	return out, errors.Join(errs...)
}

// inhireText drops the combining accents inhire.app writes ("e" + U+0301),
// which would split a word for TitleKey, and trims the title.
func inhireText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimFunc(s, unicode.IsSpace)
}
