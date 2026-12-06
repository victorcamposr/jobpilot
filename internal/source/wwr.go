package source

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"strings"
	"time"
)

// WeWorkRemotely reads the back-end programming RSS feed of
// weworkremotely.com. Its terms ask for attribution: the apply URL points back
// to the listing.
type WeWorkRemotely struct {
	Client *Client
	URL    string // default the back-end programming feed
}

func (w *WeWorkRemotely) Name() string { return "weworkremotely" }

func (w *WeWorkRemotely) Fetch(ctx context.Context) ([]Job, error) {
	u := w.URL
	if u == "" {
		u = "https://weworkremotely.com/categories/remote-back-end-programming-jobs.rss"
	}
	body, _, err := w.Client.Get(ctx, u, nil)
	if err != nil {
		return nil, err
	}
	return parseWWR(body)
}

type wwrItem struct {
	Title       string `xml:"title" json:"title"`
	Region      string `xml:"region" json:"region"`
	Country     string `xml:"country" json:"country"`
	State       string `xml:"state" json:"state"`
	Skills      string `xml:"skills" json:"skills"`
	Category    string `xml:"category" json:"category"`
	Type        string `xml:"type" json:"type"`
	Description string `xml:"description" json:"-"`
	PubDate     string `xml:"pubDate" json:"pubDate"`
	GUID        string `xml:"guid" json:"guid"`
	Link        string `xml:"link" json:"link"`
}

func parseWWR(body []byte) ([]Job, error) {
	var feed struct {
		Items []wwrItem `xml:"channel>item"`
	}
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.Strict = false
	if err := dec.Decode(&feed); err != nil {
		return nil, fmt.Errorf("weworkremotely: %w", err)
	}
	out := make([]Job, 0, len(feed.Items))
	for _, it := range feed.Items {
		company, title := "", strings.TrimSpace(it.Title)
		if i := strings.Index(title, ": "); i > 0 {
			company, title = strings.TrimSpace(title[:i]), strings.TrimSpace(title[i+2:])
		}
		country := strings.TrimSpace(stripFlags(it.Country))
		hints := appendUnique(splitLocation(it.Region), country)
		var tags []string
		for _, s := range strings.Split(it.Skills, ",") {
			tags = appendUnique(tags, s)
		}
		var posted time.Time
		if t, err := time.Parse(time.RFC1123Z, strings.TrimSpace(it.PubDate)); err == nil {
			posted = t.UTC()
		}
		id := strings.TrimSpace(it.GUID)
		if id == "" {
			id = strings.TrimSpace(it.Link)
		}
		desc := StripHTML(it.Description)
		out = append(out, Job{
			Source:      "weworkremotely",
			ExternalID:  id,
			Company:     company,
			Title:       title,
			Location:    joinNonEmpty(", ", it.Region, country),
			Remote:      true,
			Countries:   hints,
			Tags:        tags,
			Description: desc,
			ApplyURL:    strings.TrimSpace(it.Link),
			PostedAt:    posted,
			Contract:    DetectContract(title, desc),
			Raw:         rawJSON(it),
		})
	}
	return out, nil
}
