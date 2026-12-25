package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/linkedin"
	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/source"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// newLinkedInSource builds the LinkedIn search when the fetch wants it. A
// nil source comes with the reason it was left out ("" when not asked).
func newLinkedInSource(ctx context.Context, e *env, o fetchOptions, out io.Writer) (*linkedin.Search, string, error) {
	if o.Only != "" && o.Only != linkedin.SourceName {
		return nil, "", nil
	}
	if o.NoBrowser {
		if o.Only == linkedin.SourceName {
			return nil, "--no-browser leaves the browser sources out", nil
		}
		return nil, "", nil
	}
	s, err := linkedin.LoadSettings(settingsPath(e.dir))
	if err != nil {
		return nil, "", err
	}
	if !s.Enabled {
		return nil, "disabled in settings.yaml (linkedin.enabled)", nil
	}
	if p, on, err := e.store.ActivePause(ctx, linkedin.SourceName); err != nil {
		return nil, "", err
	} else if on {
		return nil, fmt.Sprintf("paused until %s (%s); jobpilot unpause linkedin", p.Until.Local().Format("2006-01-02 15:04"), p.Reason), nil
	}
	page := o.Page
	if page == nil {
		page = func(ctx context.Context) (*rod.Page, func(), error) {
			b, err := browser.Launch(ctx, browser.Options{Home: e.dir, Mode: o.Mode})
			if err != nil {
				return nil, nil, err
			}
			p, err := b.NewPage()
			if err != nil {
				b.Close()
				return nil, nil, err
			}
			return p, func() { _ = p.Close(); _ = b.Close() }, nil
		}
	}
	return &linkedin.Search{
		Settings: s,
		Page:     page,
		Known: func(ctx context.Context, id string) bool {
			ok, err := e.store.KnownSourceJob(ctx, linkedin.SourceName, id)
			return err == nil && ok
		},
		Log: out,
	}, "", nil
}

// pauseLinkedIn pauses the platform after a challenge, like a failed apply.
func pauseLinkedIn(ctx context.Context, e *env, c guard.Challenge) (time.Time, error) {
	settings, err := guard.LoadSettings(settingsPath(e.dir))
	if err != nil {
		return time.Time{}, err
	}
	g := &guard.Guard{Settings: settings, Store: e.store}
	return g.Trip(ctx, linkedin.SourceName, c)
}

// printLinkedInStats prints the per-query counts, the Easy Apply / external
// split and the external hosts, with the adapter each one goes to.
func printLinkedInStats(out io.Writer, s *linkedin.Search, jobs []source.Job, ids []int64, scores map[int64]match.Result, yields map[string]store.QueryYield, took time.Duration) {
	var pages, cards, read int
	for _, q := range s.Stats {
		pages, cards, read = pages+q.Pages, cards+q.Cards, read+q.Read
	}
	fmt.Fprintf(out, "\nLinkedIn search: %d searches, %d pages, %d cards, %d postings opened in %s\n",
		len(s.Stats), pages, cards, read, took.Round(time.Second))
	fmt.Fprintln(out, "LinkedIn queries")
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	// The last columns add up every run: what tells a query worth keeping.
	fmt.Fprintln(tw, "QUERY\tPAGES\tCARDS\tKNOWN\tREAD\tFAILED\tALL READ\tPASSED\tGOOD\tSENT")
	for _, q := range s.Stats {
		y := yields[q.Query]
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n", q.Query, q.Pages, q.Cards, q.Known, q.Read, q.Failed,
			y.Read, y.Passed, y.Good, y.Sent)
	}
	_ = tw.Flush()
	if len(jobs) == 0 {
		return
	}
	type split struct {
		all, passed int
		sample      string
	}
	channels := map[string]*split{}
	hosts := map[string]*split{}
	for i, j := range jobs {
		p, ok := linkedin.RawPosting(j.Raw)
		if !ok {
			continue
		}
		passed := i < len(ids) && scores[ids[i]].Passed
		ch := p.Channel()
		if ch == "" {
			ch = "unknown"
		}
		if channels[ch] == nil {
			channels[ch] = &split{}
		}
		channels[ch].all++
		if passed {
			channels[ch].passed++
		}
		if p.ExternalURL != "" {
			h := hostKey(p.ExternalURL)
			if hosts[h] == nil {
				hosts[h] = &split{sample: p.ExternalURL}
			}
			hosts[h].all++
			if passed {
				hosts[h].passed++
			}
		}
	}
	fmt.Fprintln(out, "\nLinkedIn postings read this run, by apply channel")
	tw = tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "CHANNEL\tJOBS\tPASSED")
	for _, ch := range []string{"easy_apply", "external", "unknown"} {
		if c := channels[ch]; c != nil {
			fmt.Fprintf(tw, "%s\t%d\t%d\n", ch, c.all, c.passed)
		}
	}
	_ = tw.Flush()
	if len(hosts) == 0 {
		return
	}
	keys := make([]string, 0, len(hosts))
	for h := range hosts {
		keys = append(keys, h)
	}
	sort.Slice(keys, func(a, b int) bool {
		if hosts[keys[a]].all != hosts[keys[b]].all {
			return hosts[keys[a]].all > hosts[keys[b]].all
		}
		return keys[a] < keys[b]
	})
	fmt.Fprintln(out, "\nExternal apply hosts")
	tw = tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "HOST\tJOBS\tPASSED\tADAPTER")
	for i, h := range keys {
		if i == 15 {
			fmt.Fprintf(tw, "(%d more)\t\t\t\n", len(keys)-15)
			break
		}
		ad := "needs_adapter"
		if a, ok := apply.For(hosts[h].sample); ok {
			ad = a.Name()
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%s\n", h, hosts[h].all, hosts[h].passed, ad)
	}
	_ = tw.Flush()
}

// hostKey groups external hosts by ATS: boards.greenhouse.io and
// job-boards.greenhouse.io are one, a company subdomain of a known ATS too.
func hostKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	h := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	parts := strings.Split(h, ".")
	if len(parts) > 2 {
		base := strings.Join(parts[len(parts)-2:], ".")
		if base == "com.br" { // company.vagas.solides.com.br
			base = strings.Join(parts[len(parts)-3:], ".")
		}
		switch base {
		case "greenhouse.io", "lever.co", "ashbyhq.com", "workable.com", "gupy.io", "myworkdayjobs.com", "smartrecruiters.com",
			"recruitee.com", "breezy.hr", "teamtailor.com", "bamboohr.com", "jobvite.com", "icims.com", "inhire.app", "kenoby.com",
			"solides.jobs", "solides.com.br", "pandape.com.br", "jazzhr.com", "rippling-ats.com", "personio.de", "workday.com":
			return base
		}
	}
	return h
}
