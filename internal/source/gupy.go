package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Gupy reads the job search of portal.gupy.io. Gupy has no public API; the
// search page is rendered on the server with the result list in its
// __NEXT_DATA__ script, so a plain GET is enough (no browser, no sign-in).
// One page (the first 12 results) per term: the Go searches return a few
// jobs.
type Gupy struct {
	Client *Client
	// Terms are the searches (default: golang, go developer, desenvolvedor go).
	Terms []string
	// Workplace filters the results: remote (default), hybrid, on-site.
	Workplace string
	BaseURL   string // default https://portal.gupy.io
}

// DefaultGupyTerms are the searches when settings give none.
var DefaultGupyTerms = []string{"golang", "go developer", "desenvolvedor go"}

// NodeGupyTerms are added to the defaults when Node.js is accepted.
var NodeGupyTerms = []string{"node.js", "nodejs", "desenvolvedor node"}

func (g *Gupy) Name() string { return "gupy" }

func (g *Gupy) Fetch(ctx context.Context) ([]Job, error) {
	base := g.BaseURL
	if base == "" {
		base = "https://portal.gupy.io"
	}
	terms := g.Terms
	if len(terms) == 0 {
		terms = DefaultGupyTerms
	}
	wp := g.Workplace
	if wp == "" {
		wp = "remote"
	}
	var out []Job
	var errs []error
	seen := map[string]bool{}
	for _, t := range terms {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		// The filters live in the path: /job-search/term=golang&workplaceTypes[]=remote.
		u := base + "/job-search/term=" + url.PathEscape(t) + "&workplaceTypes[]=" + url.PathEscape(wp)
		body, _, err := g.Client.Get(ctx, u, nil)
		if err != nil {
			errs = append(errs, fmt.Errorf("%q: %w", t, err))
			continue
		}
		jobs, err := ParseGupySearch(body)
		if err != nil {
			errs = append(errs, fmt.Errorf("%q: %w", t, err))
			continue
		}
		for _, j := range jobs {
			if !seen[j.ExternalID] {
				seen[j.ExternalID] = true
				out = append(out, j)
			}
		}
	}
	return out, errors.Join(errs...)
}

var nextDataRe = regexp.MustCompile(`(?s)<script id="__NEXT_DATA__"[^>]*>(.*?)</script>`)

// NextData returns the __NEXT_DATA__ JSON of a Next.js page.
func NextData(page []byte) ([]byte, error) {
	m := nextDataRe.FindSubmatch(page)
	if m == nil {
		return nil, errors.New("no __NEXT_DATA__ in the page (challenge or new layout?)")
	}
	return m[1], nil
}

type gupyJob struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	CareerPage    string `json:"careerPageName"`
	Type          string `json:"type"`
	Published     string `json:"publishedDate"`
	Deadline      string `json:"applicationDeadline"`
	WorkplaceType string `json:"workplaceType"`
	City          string `json:"city"`
	State         string `json:"state"`
	JobURL        string `json:"jobUrl"`
}

// ParseGupySearch reads the result list of a portal.gupy.io search page.
func ParseGupySearch(page []byte) ([]Job, error) {
	data, err := NextData(page)
	if err != nil {
		return nil, err
	}
	var next struct {
		Props struct {
			PageProps struct {
				InitialJobList struct {
					Data []json.RawMessage `json:"data"`
				} `json:"initialJobList"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal(data, &next); err != nil {
		return nil, fmt.Errorf("gupy: %w", err)
	}
	var out []Job
	for _, raw := range next.Props.PageProps.InitialJobList.Data {
		var j gupyJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return nil, fmt.Errorf("gupy: %w", err)
		}
		apply, ok := GupyJobURL(j.JobURL, j.ID)
		if !ok {
			continue
		}
		loc := strings.Trim(strings.Join([]string{j.City, j.State}, ", "), ", ")
		remote := j.WorkplaceType == "remote"
		if remote {
			loc = strings.TrimSpace("Remote " + loc)
		}
		desc := StripHTML(j.Description)
		out = append(out, Job{
			Source:      "gupy",
			ExternalID:  strconv.FormatInt(j.ID, 10),
			Company:     strings.TrimSpace(j.CareerPage),
			Title:       strings.TrimSpace(j.Name),
			Location:    loc,
			Remote:      remote,
			Countries:   []string{"Brazil"},
			Tags:        appendUnique(nil, j.WorkplaceType),
			Description: desc,
			ApplyURL:    apply,
			PostedAt:    parseTime(j.Published),
			Contract:    DetectContract(j.Name, desc),
			Raw:         raw,
		})
	}
	return out, nil
}

// GupyJobURL turns the portal link of a job
// (https://acme.gupy.io/job/<base64>?jobBoardSource=gupy_portal) into its
// page, https://acme.gupy.io/jobs/<id>.
func GupyJobURL(portalURL string, id int64) (string, bool) {
	u, err := url.Parse(portalURL)
	if err != nil || id <= 0 {
		return "", false
	}
	h := u.Hostname()
	if !strings.HasSuffix(h, ".gupy.io") || h == "portal.gupy.io" || h == "login.gupy.io" {
		return "", false
	}
	return "https://" + h + "/jobs/" + strconv.FormatInt(id, 10), true
}
