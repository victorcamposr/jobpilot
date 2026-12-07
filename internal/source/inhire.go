package source

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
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
	// Details makes Fetch a full source: it keeps only the remote jobs with
	// a technical title and reads the description of each. Without it every
	// job comes back with its title only (what the employer finder needs).
	Details bool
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
		CareerPageID  string `json:"careerPageId"`
	} `json:"jobsPage"`
}

type inhireJob struct {
	Description   string   `json:"description"`
	ContractType  []string `json:"contractType"`
	PublishedAt   string   `json:"publishedAt"`
	WorkplaceType string   `json:"workplaceType"`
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
			remote := strings.EqualFold(j.WorkplaceType, "remote")
			if s.Details && (!remote || !TechTitle(title)) {
				continue
			}
			// The page needs a slug after the id (any text: the id is what
			// counts); without it inhire.app shows its 404.
			slug := strings.ReplaceAll(TitleKey(title), " ", "-")
			if slug == "" {
				slug = "vaga"
			}
			job := Job{
				Source:     "inhire",
				ExternalID: tenant + "/" + j.JobID,
				Company:    company,
				Title:      title,
				Location:   j.Location,
				Remote:     remote,
				ApplyURL:   "https://" + tenant + ".inhire.app/vagas/" + j.JobID + "/" + slug,
			}
			if s.Details {
				page := j.CareerPageID
				if page == "" {
					page = "default"
				}
				var d inhireJob
				u := base + "/job-posts/public/pages/" + url.PathEscape(j.JobID) + "/careerPage/" + url.PathEscape(page)
				if _, err := s.Client.GetJSON(ctx, u, h, &d); err != nil {
					errs = append(errs, fmt.Errorf("inhire %s job %s: %w", tenant, j.JobID, err))
					continue
				}
				job.Description = StripHTML(d.Description)
				job.Countries = inhireCountries(j.Location)
				job.PostedAt = parseTime(d.PublishedAt)
				job.Contract = inhireContract(d.ContractType, title, job.Description)
				job.LocalCompany = true
			}
			out = append(out, job)
		}
	}
	return out, errors.Join(errs...)
}

// inhireCountries turns "Barueri, SP, BR" into location hints, spelling out
// the country code inhire.app uses for Brazil. A remote job often has no
// location: inhire.app is a Brazilian ATS, so it defaults to Brazil.
func inhireCountries(loc string) []string {
	hints := splitLocation(loc)
	for i, h := range hints {
		if h == "BR" {
			hints[i] = "Brazil"
		}
	}
	if len(hints) == 0 {
		hints = []string{"Brazil"}
	}
	return hints
}

// inhireContract reads the contract types of the job (["CLT"], ["PJ"]); both
// or none fall back to the text.
func inhireContract(types []string, texts ...string) string {
	if len(types) == 1 {
		switch strings.ToUpper(types[0]) {
		case "CLT":
			return ContractCLT
		case "PJ":
			return ContractPJ
		}
	}
	return DetectContract(texts...)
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
