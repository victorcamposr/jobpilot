package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// BackendBR reads the open issues of the backend-br/vagas repository with
// one of Labels, where Brazilian companies post backend jobs. A GitHub token
// is optional; without one the API allows 60 requests per hour.
type BackendBR struct {
	Client   *Client
	Token    string
	Labels   []string // default ["Go"]; "Node.js" is the Node label
	BaseURL  string   // default https://api.github.com
	MaxPages int      // default 5 per label
}

func (b *BackendBR) Name() string { return "backend-br" }

var nextLinkRe = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

func (b *BackendBR) Fetch(ctx context.Context) ([]Job, error) {
	base := b.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	pages := b.MaxPages
	if pages <= 0 {
		pages = 5
	}
	h := http.Header{}
	h.Set("Accept", "application/vnd.github+json")
	h.Set("X-GitHub-Api-Version", "2022-11-28")
	if b.Token != "" {
		h.Set("Authorization", "Bearer "+b.Token)
	}
	labels := b.Labels
	if len(labels) == 0 {
		labels = []string{"Go"}
	}
	var out []Job
	seen := map[string]bool{} // an issue with both labels comes twice
	for _, label := range labels {
		// The labels parameter ANDs a comma list, so one search per label.
		u := base + "/repos/backend-br/vagas/issues?state=open&labels=" + url.QueryEscape(label) + "&per_page=100"
		for i := 0; i < pages && u != ""; i++ {
			body, hdr, err := b.Client.Get(ctx, u, h)
			if err != nil {
				return out, err
			}
			jobs, err := parseBackendBR(body)
			if err != nil {
				return out, err
			}
			for _, j := range jobs {
				if !seen[j.ApplyURL] {
					seen[j.ApplyURL] = true
					out = append(out, j)
				}
			}
			u = ""
			if m := nextLinkRe.FindStringSubmatch(hdr.Get("Link")); m != nil {
				u = m[1]
			}
		}
	}
	return out, nil
}

type ghIssue struct {
	ID          int64           `json:"id"`
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	HTMLURL     string          `json:"html_url"`
	Body        string          `json:"body"`
	CreatedAt   string          `json:"created_at"`
	PullRequest json.RawMessage `json:"pull_request"`
	Labels      []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

// Labels used by the repository for modality and contract. The remaining
// labels (stack, level) become tags.
var bbrMeta = map[string]bool{"verificada": true, "formato-sugerido": true}

var (
	bbrPrefixRe  = regexp.MustCompile(`^\s*\[([^\]]*)\]\s*`)
	bbrCompanyRe = regexp.MustCompile(`(?i)\s+(?:na|no|at|@)\s+([^-–()]+?)\s*$`)
)

func parseBackendBR(body []byte) ([]Job, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(body, &raws); err != nil {
		return nil, fmt.Errorf("backend-br: %w", err)
	}
	out := make([]Job, 0, len(raws))
	for _, raw := range raws {
		var is ghIssue
		if err := json.Unmarshal(raw, &is); err != nil {
			return nil, fmt.Errorf("backend-br: %w", err)
		}
		if len(is.PullRequest) > 0 && string(is.PullRequest) != "null" {
			continue
		}
		title, where := is.Title, ""
		if m := bbrPrefixRe.FindStringSubmatch(title); m != nil {
			where = m[1]
			title = title[len(m[0]):]
		}
		title, company := splitTitleCompany(title)

		var tags []string
		var remote, onsite bool
		contract := ""
		for _, l := range is.Labels {
			n := strings.TrimSpace(l.Name)
			switch strings.ToLower(n) {
			case "remoto", "remote":
				remote = true
			case "híbrido", "hibrido", "presencial":
				onsite = true
			case "clt":
				contract = ContractCLT
			case "pj":
				if contract == ContractCLT {
					contract = ""
				} else {
					contract = ContractPJ
				}
			default:
				if !bbrMeta[strings.ToLower(n)] {
					tags = append(tags, n)
				}
			}
		}
		desc := tidy(is.Body)
		if !remote && !onsite {
			remote = DetectRemote([]string{where, title}, desc)
		}
		if contract == "" {
			contract = DetectContract(is.Title, desc)
		}
		hints := appendUnique(splitLocation(where), "Brazil")
		out = append(out, Job{
			Source:       "backend-br",
			ExternalID:   strconv.Itoa(is.Number),
			Company:      company,
			Title:        title,
			Location:     where,
			Remote:       remote && !onsite,
			Countries:    hints,
			Tags:         tags,
			Description:  desc,
			ApplyURL:     is.HTMLURL,
			PostedAt:     parseTime(is.CreatedAt),
			Contract:     contract,
			LocalCompany: true,
			Raw:          raw,
		})
	}
	return out, nil
}

// splitTitleCompany reads "Backend Engineer na Acme" or "Backend Engineer -
// Acme" and returns the title and the company.
func splitTitleCompany(s string) (string, string) {
	s = strings.TrimSpace(s)
	if m := bbrCompanyRe.FindStringSubmatchIndex(s); m != nil {
		return strings.TrimSpace(s[:m[0]]), strings.TrimSpace(s[m[2]:m[3]])
	}
	if i := strings.LastIndex(s, " - "); i > 0 {
		return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+3:])
	}
	return s, ""
}
