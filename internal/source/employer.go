package source

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// EmployerFinder finds the employer's own apply page of a job that a job
// board (Himalayas, We Work Remotely, RemoteOK, Remotive) lists with a link
// to its own posting. It reads the board page for a link to a known
// applicant tracking system, then asks the public Greenhouse, Lever, Ashby
// and inhire.app boards named after the company for a job with the same
// title.
type EmployerFinder struct {
	Client *Client
	// Base URLs of the ATS APIs (tests point them at a local server).
	GreenhouseURL, LeverURL, AshbyURL, InhireURL string
}

// ErrNoEmployerLink is returned when no employer page was found.
var ErrNoEmployerLink = errors.New("no employer apply link found")

// atsLink matches a job page on an ATS the apply adapters know, in a board
// page's HTML.
var atsLink = regexp.MustCompile(`https?://(?:(?:job-boards|boards)\.greenhouse\.io/[A-Za-z0-9_-]+/jobs/\d+|jobs\.lever\.co/[A-Za-z0-9_.-]+/[0-9a-f-]{36}|jobs\.ashbyhq\.com/[A-Za-z0-9_.%-]+/[0-9a-f-]{36}|[a-z0-9-]+\.gupy\.io/jobs/\d+|apply\.workable\.com/[a-z0-9-]+/j/[A-Z0-9]+)`)

// Find returns the employer's apply URL and how it was found.
func (f *EmployerFinder) Find(ctx context.Context, boardURL, company, title string) (string, string, error) {
	if body, _, err := f.Client.Get(ctx, boardURL, nil); err == nil {
		if u := uniqueATSLink(string(body)); u != "" {
			return u, "link on the board page", nil
		}
	}
	want := TitleKey(title)
	if want == "" {
		return "", "", ErrNoEmployerLink
	}
	for _, slug := range CompanySlugs(company) {
		for _, src := range f.boards(slug) {
			jobs, err := src.Fetch(ctx)
			if err != nil {
				continue
			}
			for _, j := range jobs {
				if TitleKey(j.Title) == want && j.ApplyURL != "" {
					return j.ApplyURL, src.Name() + " board " + slug, nil
				}
			}
		}
	}
	return "", "", ErrNoEmployerLink
}

func (f *EmployerFinder) boards(slug string) []Source {
	co := []string{slug}
	return []Source{
		&Greenhouse{Client: f.Client, Companies: co, BaseURL: f.GreenhouseURL},
		&Lever{Client: f.Client, Companies: co, BaseURL: f.LeverURL},
		&Ashby{Client: f.Client, Companies: co, BaseURL: f.AshbyURL},
		&Inhire{Client: f.Client, Companies: co, BaseURL: f.InhireURL},
	}
}

// uniqueATSLink returns the one ATS job link of a page, or "" when there is
// none or several different ones.
// UniqueATSLink returns the one ATS job link of a page's HTML, or "" when
// there is none or more than one.
func UniqueATSLink(html string) string { return uniqueATSLink(html) }

func uniqueATSLink(html string) string {
	found := ""
	for _, m := range atsLink.FindAllString(html, -1) {
		m = strings.TrimRight(m, ".,;")
		if u, err := url.Parse(m); err == nil {
			m = u.String()
		}
		if found != "" && found != m {
			return ""
		}
		found = m
	}
	return found
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

var accents = strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "é", "e", "ê", "e", "è", "e", "ë", "e",
	"í", "i", "î", "i", "ï", "i", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ú", "u", "û", "u", "ü", "u", "ç", "c", "ñ", "n")

// fold lowercases and strips the common accents.
func fold(s string) string {
	return accents.Replace(strings.ToLower(s))
}

// TitleKey is a job title reduced for comparison: lowercase, no accents,
// punctuation and spacing collapsed.
func TitleKey(title string) string {
	return strings.TrimSpace(nonAlnum.ReplaceAllString(fold(title), " "))
}

// companySuffix are legal-form words dropped from a company name.
var companySuffix = map[string]bool{"inc": true, "llc": true, "ltd": true, "ltda": true, "sa": true, "corp": true,
	"corporation": true, "co": true, "gmbh": true, "bv": true, "plc": true, "me": true, "eireli": true}

// CompanySlugs returns the board names a company most likely uses: the
// name joined, joined with hyphens, and its first word.
func CompanySlugs(company string) []string {
	var words []string
	for _, w := range strings.Fields(nonAlnum.ReplaceAllString(fold(company), " ")) {
		if !companySuffix[w] {
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		return nil
	}
	var out []string
	add := func(s string) {
		for _, o := range out {
			if o == s {
				return
			}
		}
		if len(s) >= 2 {
			out = append(out, s)
		}
	}
	add(strings.Join(words, ""))
	add(strings.Join(words, "-"))
	add(words[0])
	return out
}
