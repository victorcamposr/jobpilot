package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// GupyCareers reads the career page of each company on Gupy
// (https://<company>.gupy.io/), which lists every open job without a sign-in.
// The list has titles and work places only, so the source opens the page of
// each remote job whose title looks technical and keeps just those: a large
// company lists hundreds of sales and store jobs that would only fill the
// database. The jobs carry Source "gupy", the same as the portal search, so a
// job found by both is stored once.
type GupyCareers struct {
	Client    *Client
	Companies []string // career page subdomains
	// PageURL is the career page address with %s for the subdomain (default
	// https://%s.gupy.io). Job pages are PageURL + "/jobs/<id>".
	PageURL string
}

func (g *GupyCareers) Name() string { return "gupy-careers" }

type gupyCareerList struct {
	Props struct {
		PageProps struct {
			Jobs []struct {
				ID        int64  `json:"id"`
				Title     string `json:"title"`
				Workplace struct {
					WorkplaceType string `json:"workplaceType"`
				} `json:"workplace"`
			} `json:"jobs"`
		} `json:"pageProps"`
	} `json:"props"`
}

type gupyCareerJob struct {
	ID                  json.Number `json:"id"`
	Name                string      `json:"name"`
	Description         string      `json:"description"`
	Responsibilities    string      `json:"responsibilities"`
	Prerequisites       string      `json:"prerequisites"`
	RelevantExperiences string      `json:"relevantExperiences"`
	WorkplaceType       string      `json:"workplaceType"`
	PublishedAt         string      `json:"publishedAt"`
	Status              string      `json:"status"`
	AddressCity         string      `json:"addressCity"`
	AddressState        string      `json:"addressState"`
	AddressCountry      string      `json:"addressCountry"`
	CareerPage          struct {
		Name string `json:"name"`
	} `json:"careerPage"`
}

// Fetch returns the remote technical jobs of every career page.
func (g *GupyCareers) Fetch(ctx context.Context) ([]Job, error) {
	pageURL := g.PageURL
	if pageURL == "" {
		pageURL = "https://%s.gupy.io"
	}
	return fetchEach(ctx, g.Companies, func(ctx context.Context, co string) ([]Job, error) {
		base := fmt.Sprintf(pageURL, co)
		body, _, err := g.Client.Get(ctx, base+"/", nil)
		if err != nil {
			return nil, err
		}
		data, err := NextData(body)
		if err != nil {
			return nil, err
		}
		var list gupyCareerList
		if err := json.Unmarshal(data, &list); err != nil {
			return nil, err
		}
		var out []Job
		var errs []error
		for _, item := range list.Props.PageProps.Jobs {
			if item.ID <= 0 || !strings.EqualFold(item.Workplace.WorkplaceType, "remote") || !TechTitle(item.Title) {
				continue
			}
			if err := ctx.Err(); err != nil {
				return out, err
			}
			id := strconv.FormatInt(item.ID, 10)
			page, _, err := g.Client.Get(ctx, base+"/jobs/"+id, nil)
			if err != nil {
				errs = append(errs, fmt.Errorf("job %s: %w", id, err))
				continue
			}
			j, err := ParseGupyJobPage(page, co)
			if err != nil {
				errs = append(errs, fmt.Errorf("job %s: %w", id, err))
				continue
			}
			out = append(out, j)
		}
		return out, errors.Join(errs...)
	})
}

// ParseGupyJobPage reads a job page of a Gupy career site
// (https://<company>.gupy.io/jobs/<id>).
func ParseGupyJobPage(page []byte, company string) (Job, error) {
	data, err := NextData(page)
	if err != nil {
		return Job{}, err
	}
	var next struct {
		Props struct {
			PageProps struct {
				Job gupyCareerJob `json:"job"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal(data, &next); err != nil {
		return Job{}, fmt.Errorf("gupy job page: %w", err)
	}
	j := next.Props.PageProps.Job
	id := j.ID.String()
	if id == "" || j.Name == "" {
		return Job{}, errors.New("gupy job page without a job")
	}
	var parts []string
	for _, s := range []string{j.Description, j.Responsibilities, j.Prerequisites, j.RelevantExperiences} {
		if t := StripHTML(s); t != "" {
			parts = append(parts, t)
		}
	}
	desc := strings.Join(parts, "\n")
	remote := strings.EqualFold(j.WorkplaceType, "remote")
	loc := strings.Trim(strings.Join([]string{j.AddressCity, j.AddressState}, ", "), ", ")
	if remote {
		loc = strings.TrimSpace("Remote " + loc)
	}
	name := strings.TrimSpace(j.CareerPage.Name)
	if name == "" {
		name = company
	}
	country := j.AddressCountry
	if country == "" || strings.EqualFold(country, "Brasil") {
		country = "Brazil"
	}
	return Job{
		Source:       "gupy",
		ExternalID:   id,
		Company:      name,
		Title:        strings.TrimSpace(j.Name),
		Location:     loc,
		Remote:       remote,
		Countries:    []string{country},
		Tags:         appendUnique(nil, strings.ToLower(j.WorkplaceType)),
		Description:  desc,
		ApplyURL:     "https://" + company + ".gupy.io/jobs/" + id,
		PostedAt:     parseTime(j.PublishedAt),
		Contract:     DetectContract(j.Name, desc),
		LocalCompany: true,
	}, nil
}
