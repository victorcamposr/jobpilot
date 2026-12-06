package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// RemotiveDailyLimit is the number of calls per day Remotive asks API users
// not to exceed.
const RemotiveDailyLimit = 4

// Remotive reads the public API of remotive.com. Before each call it asks the
// call log how many calls the last 24 hours had and skips the call with
// ErrQuota at the limit.
type Remotive struct {
	Client  *Client
	Calls   CallLog
	Search  string // default "golang"
	BaseURL string // default https://remotive.com
	Now     func() time.Time
}

func (r *Remotive) Name() string { return "remotive" }

func (r *Remotive) Fetch(ctx context.Context) ([]Job, error) {
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	if r.Calls != nil {
		n, err := r.Calls.CallsSince(ctx, r.Name(), now().Add(-24*time.Hour))
		if err != nil {
			return nil, err
		}
		if n >= RemotiveDailyLimit {
			return nil, fmt.Errorf("remotive: %d calls in the last 24h: %w", n, ErrQuota)
		}
	}
	base := r.BaseURL
	if base == "" {
		base = "https://remotive.com"
	}
	q := r.Search
	if q == "" {
		q = "golang"
	}
	body, _, err := r.Client.Get(ctx, base+"/api/remote-jobs?search="+url.QueryEscape(q), nil)
	if err != nil {
		return nil, err
	}
	return parseRemotive(body)
}

type remotiveJob struct {
	ID        int64    `json:"id"`
	URL       string   `json:"url"`
	Title     string   `json:"title"`
	Company   string   `json:"company_name"`
	Category  string   `json:"category"`
	Tags      []string `json:"tags"`
	JobType   string   `json:"job_type"`
	Published string   `json:"publication_date"`
	Location  string   `json:"candidate_required_location"`
	Salary    string   `json:"salary"`
	Desc      string   `json:"description"`
}

func parseRemotive(body []byte) ([]Job, error) {
	var resp struct {
		Jobs []json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("remotive: %w", err)
	}
	out := make([]Job, 0, len(resp.Jobs))
	for _, raw := range resp.Jobs {
		var j remotiveJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return nil, fmt.Errorf("remotive: %w", err)
		}
		desc := StripHTML(j.Desc)
		out = append(out, Job{
			Source:      "remotive",
			ExternalID:  strconv.FormatInt(j.ID, 10),
			Company:     strings.TrimSpace(j.Company),
			Title:       strings.TrimSpace(j.Title),
			Location:    j.Location,
			Remote:      true,
			Countries:   splitLocation(j.Location),
			Tags:        appendUnique(append([]string{}, j.Tags...), j.Category),
			Description: desc,
			ApplyURL:    j.URL,
			PostedAt:    parseTime(j.Published),
			Salary:      strings.TrimSpace(j.Salary),
			Contract:    DetectContract(j.Title, j.JobType, desc),
			Raw:         raw,
		})
	}
	return out, nil
}
