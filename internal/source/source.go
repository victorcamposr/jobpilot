// Package source fetches job postings from public job boards and applicant
// tracking systems and normalizes them into Job values.
//
// Every source here uses a documented public API or feed. Gupy and LinkedIn
// have no usable public API (Gupy's old endpoint returns 404 and LinkedIn's
// guest API answers 429 quickly), so they are left to the browser engine of a
// later phase instead of being scraped here.
package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"gopkg.in/yaml.v3"
)

// Source is one job board or ATS.
type Source interface {
	Name() string
	// Fetch returns every job the source currently lists. On a partial
	// failure (one company of an ATS list is down) it returns the jobs it got
	// together with the error.
	Fetch(ctx context.Context) ([]Job, error)
}

// Contract hints detected in a posting.
const (
	ContractCLT = "clt"
	ContractPJ  = "pj"
)

// Job is a posting normalized across sources.
type Job struct {
	Source     string
	ExternalID string
	Company    string
	Title      string
	Location   string
	Remote     bool
	// Countries holds the location hints the source gives: country names or
	// codes, regions such as "LATAM" or "Worldwide". Empty when unknown.
	Countries []string
	// Tags are structured labels from the source (skills, categories, issue
	// labels, seniority). The matcher reads them as a skills list.
	Tags        []string
	Description string // plain text, HTML stripped
	ApplyURL    string
	PostedAt    time.Time
	Salary      string
	Contract    string // ContractCLT, ContractPJ or "" when unknown or both
	// LocalCompany is true for jobs from companies.yaml, which lists
	// Brazilian and Latin American employers.
	LocalCompany bool
	// Query is the search that found the job, on the sources that search.
	Query string
	Raw   json.RawMessage
}

// ErrQuota is returned by a source that skipped its call to stay within the
// limit the board asks for.
var ErrQuota = errors.New("daily call limit reached")

// Companies is the content of companies.yaml: board slugs per ATS.
type Companies struct {
	Greenhouse []string `yaml:"greenhouse"`
	Lever      []string `yaml:"lever"`
	Ashby      []string `yaml:"ashby"`
	Workable   []string `yaml:"workable"`
	Inhire     []string `yaml:"inhire"` // tenants of <tenant>.inhire.app
	Gupy       []string `yaml:"gupy"`   // career pages <company>.gupy.io
}

// Slugs returns every slug, of all the ATS.
func (c Companies) Slugs() []string {
	return slices.Concat(c.Greenhouse, c.Lever, c.Ashby, c.Workable, c.Inhire, c.Gupy)
}

// LoadCompanies reads companies.yaml. A missing file is an empty list.
func LoadCompanies(path string) (Companies, error) {
	var c Companies
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := yaml.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("companies.yaml: %w", err)
	}
	return c, nil
}

// CallLog remembers past calls to a source. The store implements it.
type CallLog interface {
	// CallsSince counts the calls made to the source after since.
	CallsSince(ctx context.Context, source string, since time.Time) (int, error)
}

// Config holds what the sources need to be built.
type Config struct {
	Client      *Client
	Companies   Companies
	GitHubToken string
	Calls       CallLog
	// GupyTerms are the portal.gupy.io searches (nil: the default terms of
	// Languages).
	GupyTerms []string
	// Languages are the accepted languages, "go" and "node" (nil: go). The
	// boards searched by term (backend-br, Gupy, Remotar, Jobicy) search
	// each one.
	Languages []string
	// Off names the sources left out.
	Off []string
}

// langTerms joins the search terms of each accepted language: goTerms for
// "go" (also when languages is empty), nodeTerms for "node".
func langTerms(languages []string, goTerms, nodeTerms []string) []string {
	if len(languages) == 0 {
		return goTerms
	}
	var out []string
	for _, l := range languages {
		switch l {
		case "go":
			out = append(out, goTerms...)
		case "node":
			out = append(out, nodeTerms...)
		}
	}
	return out
}

// All returns every source but the ones in cfg.Off, in a stable order.
func All(cfg Config) []Source {
	return slices.DeleteFunc(every(cfg), func(s Source) bool { return slices.Contains(cfg.Off, s.Name()) })
}

func every(cfg Config) []Source {
	c := cfg.Client
	gupyTerms := cfg.GupyTerms
	if len(gupyTerms) == 0 {
		gupyTerms = langTerms(cfg.Languages, DefaultGupyTerms, NodeGupyTerms)
	}
	return []Source{
		&Greenhouse{Client: c, Companies: cfg.Companies.Greenhouse, RemoteOnly: true},
		&Lever{Client: c, Companies: cfg.Companies.Lever},
		&Ashby{Client: c, Companies: cfg.Companies.Ashby},
		&Workable{Client: c, Companies: cfg.Companies.Workable},
		&Inhire{Client: c, Companies: cfg.Companies.Inhire, Details: true},
		&GupyCareers{Client: c, Companies: cfg.Companies.Gupy},
		&BackendBR{Client: c, Token: cfg.GitHubToken, Labels: langTerms(cfg.Languages, []string{"Go"}, []string{"Node.js"})},
		&Himalayas{Client: c},
		&RemoteOK{Client: c},
		&WeWorkRemotely{Client: c},
		&Remotive{Client: c, Calls: cfg.Calls},
		&Gupy{Client: c, Terms: gupyTerms},
		&Remotar{Client: c, Terms: langTerms(cfg.Languages, DefaultRemotarTerms, NodeRemotarTerms)},
		&Jobicy{Client: c, Tags: langTerms(cfg.Languages, DefaultJobicyTags, NodeJobicyTags)},
	}
}

// fetchEach runs fetch for every company, keeping the jobs of those that work
// and joining the errors of those that fail.
func fetchEach(ctx context.Context, companies []string, fetch func(context.Context, string) ([]Job, error)) ([]Job, error) {
	var jobs []Job
	var errs []error
	for _, co := range companies {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		got, err := fetch(ctx, co)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", co, err))
			continue
		}
		jobs = append(jobs, got...)
	}
	return jobs, errors.Join(errs...)
}

func rawJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}
