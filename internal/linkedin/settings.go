// Package linkedin searches LinkedIn jobs through the signed-in jobpilot
// browser and reads each posting: title, company, location, workplace type,
// Easy Apply or the external apply link, posted date and applicant count.
//
// LinkedIn has no public jobs API and its guest API answers 429 quickly, so
// the search runs in the browser like a person would: one results page at a
// time, one posting at a time, with pauses in between. A checkpoint, captcha
// or "unusual activity" page stops the search at once.
package linkedin

import (
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// BrazilGeoID is LinkedIn's location id for Brazil.
const BrazilGeoID = "106057199"

// LatinAmericaGeoID is LinkedIn's region "Latin America" (América Latina),
// read from the location typeahead of the job search. A location name
// without its geoId is ignored by the search.
const LatinAmericaGeoID = "91000011"

// DefaultQueries are searched when settings.yaml has no linkedin.queries.
var DefaultQueries = []string{
	"golang", "go developer", "desenvolvedor go", "backend go", "engenheiro de software go",
	"golang developer", "go engineer", "backend engineer golang", "software engineer golang", "desenvolvedor golang",
}

// Place is one more location searched with every query.
type Place struct {
	GeoID    string `yaml:"geo_id"`
	Location string `yaml:"location"`
}

// DefaultExtraLocations are searched after the main location: remote jobs
// open to Latin America.
var DefaultExtraLocations = []Place{{GeoID: LatinAmericaGeoID, Location: "Latin America"}}

// Range is an inclusive interval of seconds.
type Range struct {
	Min int `yaml:"min"`
	Max int `yaml:"max"`
}

// Settings is the linkedin section of settings.yaml.
type Settings struct {
	// Enabled puts LinkedIn in "fetch" and "run" (default true).
	Enabled bool     `yaml:"enabled"`
	Queries []string `yaml:"queries"`
	// GeoID is the LinkedIn location id; Location its name (sent with it).
	GeoID    string `yaml:"geo_id"`
	Location string `yaml:"location"`
	// RemoteOnly adds the remote workplace filter (f_WT=2).
	RemoteOnly bool `yaml:"remote_only"`
	// ExtraLocations are searched with every query after the main one.
	ExtraLocations []Place `yaml:"extra_locations"`
	// PostedWithinDays limits results to postings this recent (0: any).
	PostedWithinDays int `yaml:"posted_within_days"`
	// MaxPages caps the result pages read per query (25 jobs a page).
	MaxPages int `yaml:"max_pages"`
	// PageDelayS is the pause before each page load and each posting opened.
	PageDelayS Range `yaml:"page_delay_s"`
	// EasyApplyPass searches every query and place a second time with the
	// Easy Apply filter (f_AL=true). LinkedIn ranks a filtered search
	// differently, so it surfaces jobs the plain pages stop before.
	EasyApplyPass bool `yaml:"easy_apply_pass"`
	// EasyApplyPages caps the result pages of the Easy Apply pass (default
	// 1: its first page is where it differs from the plain search).
	EasyApplyPages int `yaml:"easy_apply_pages"`
	// EasyApplyQueries are the queries of the Easy Apply pass (default: all).
	EasyApplyQueries []string `yaml:"easy_apply_queries"`

	easyApply bool // this search adds f_AL=true (set per pass by Fetch)
}

// WithEasyApply returns the settings of the Easy Apply pass.
func (s Settings) WithEasyApply() Settings {
	s.easyApply = true
	if s.EasyApplyPages > 0 {
		s.MaxPages = s.EasyApplyPages
	}
	if len(s.EasyApplyQueries) > 0 {
		s.Queries = s.EasyApplyQueries
	}
	return s
}

// Defaults returns the settings used when settings.yaml has no linkedin key.
func Defaults() Settings {
	return Settings{
		Enabled:          true,
		Queries:          append([]string(nil), DefaultQueries...),
		GeoID:            BrazilGeoID,
		Location:         "Brazil",
		RemoteOnly:       true,
		ExtraLocations:   append([]Place(nil), DefaultExtraLocations...),
		PostedWithinDays: 7,
		MaxPages:         2,
		EasyApplyPages:   1,
		PageDelayS:       Range{3, 8},
	}
}

// Validate checks the settings.
func (s Settings) Validate() error {
	var errs []error
	if len(s.Queries) == 0 {
		errs = append(errs, errors.New("linkedin.queries is empty"))
	}
	if s.MaxPages < 1 {
		errs = append(errs, errors.New("linkedin.max_pages must be at least 1"))
	}
	if s.PostedWithinDays < 0 {
		errs = append(errs, errors.New("linkedin.posted_within_days cannot be negative"))
	}
	if s.PageDelayS.Min < 1 || s.PageDelayS.Max < s.PageDelayS.Min {
		errs = append(errs, fmt.Errorf("linkedin.page_delay_s: need 1 <= min <= max, got %d..%d", s.PageDelayS.Min, s.PageDelayS.Max))
	}
	for i, pl := range s.ExtraLocations {
		if pl.GeoID == "" && pl.Location == "" {
			errs = append(errs, fmt.Errorf("linkedin.extra_locations[%d] needs geo_id or location", i))
		}
	}
	return errors.Join(errs...)
}

// Places returns the main location and the extra ones, in search order.
func (s Settings) Places() []Place {
	return append([]Place{{GeoID: s.GeoID, Location: s.Location}}, s.ExtraLocations...)
}

// At returns the settings with the main location set to pl.
func (s Settings) At(pl Place) Settings {
	s.GeoID, s.Location = pl.GeoID, pl.Location
	return s
}

// LoadSettings reads the linkedin key of settings.yaml over the defaults. A
// missing file or key gives the defaults.
func LoadSettings(path string) (Settings, error) {
	s := Defaults()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var top struct {
		LinkedIn yaml.Node `yaml:"linkedin"`
	}
	if err := yaml.Unmarshal(data, &top); err != nil {
		return s, fmt.Errorf("settings.yaml: %w", err)
	}
	if top.LinkedIn.Kind != 0 {
		if err := top.LinkedIn.Decode(&s); err != nil {
			return s, fmt.Errorf("settings.yaml linkedin: %w", err)
		}
	}
	if err := s.Validate(); err != nil {
		return s, fmt.Errorf("settings.yaml: %w", err)
	}
	return s, nil
}
