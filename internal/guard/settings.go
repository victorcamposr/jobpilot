// Package guard keeps the apply engine polite: daily caps per platform, the
// live switch of each adapter, human-paced input, and the hard stop when a
// platform shows a challenge (captcha, "unusual activity", login wall).
package guard

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Range is an inclusive interval of a duration unit.
type Range struct {
	Min int `yaml:"min"`
	Max int `yaml:"max"`
}

// Pacing is how fast the engine types and moves.
type Pacing struct {
	KeystrokeMS          Range `yaml:"keystroke_ms"`
	BetweenFieldsMS      Range `yaml:"between_fields_ms"`
	BetweenApplicationsS Range `yaml:"between_applications_s"`
}

// Settings is the content of settings.yaml in JOBPILOT_HOME.
type Settings struct {
	// DailyCaps limits the live attempts that worked on a platform's form
	// per local day (store.CappedRunsSince); the key "default" covers
	// platforms not listed.
	DailyCaps map[string]int `yaml:"daily_caps"`
	// Live switches an adapter from dry run to real submission. Every
	// adapter is dry run until its dry runs look right.
	Live       map[string]bool `yaml:"live"`
	Pacing     Pacing          `yaml:"pacing"`
	PauseHours int             `yaml:"pause_hours"`
	// RenderTimeoutS is how long an apply page may take to show its form
	// once loaded before the attempt is given up.
	RenderTimeoutS int `yaml:"render_timeout_s"`
	// ResumeDefaultPDF and ResumeDefaultDOCX are used when the job has no
	// tailored resume in out/<job-id>/.
	ResumeDefaultPDF  string `yaml:"resume_default_pdf"`
	ResumeDefaultDOCX string `yaml:"resume_default_docx"`
}

// settingsKeys are the top-level keys of settings.yaml that belong to the
// apply engine.
var settingsKeys = map[string]bool{"daily_caps": true, "live": true, "pacing": true, "pause_hours": true,
	"render_timeout_s": true, "resume_default_pdf": true, "resume_default_docx": true}

// DefaultCap applies to platforms without their own cap.
const DefaultCap = 20

// Defaults returns the settings used when settings.yaml is missing, and the
// base every file is merged over.
func Defaults() Settings {
	return Settings{
		DailyCaps: map[string]int{"default": DefaultCap, "linkedin": 12, "gupy": 15},
		Live:      map[string]bool{},
		Pacing: Pacing{
			KeystrokeMS:          Range{40, 140},
			BetweenFieldsMS:      Range{400, 1500},
			BetweenApplicationsS: Range{45, 120},
		},
		PauseHours:     72,
		RenderTimeoutS: DefaultRenderTimeoutS,
	}
}

// DefaultRenderTimeoutS is render_timeout_s when settings.yaml has none.
const DefaultRenderTimeoutS = 15

// RenderTimeout is how long a loaded apply page may take to show its form.
func (s Settings) RenderTimeout() time.Duration { return time.Duration(s.RenderTimeoutS) * time.Second }

// Cap returns the daily cap of a platform.
func (s Settings) Cap(platform string) int {
	if n, ok := s.DailyCaps[platform]; ok {
		return n
	}
	if n, ok := s.DailyCaps["default"]; ok {
		return n
	}
	return DefaultCap
}

// IsLive reports whether the adapter may submit.
func (s Settings) IsLive(adapter string) bool { return s.Live[adapter] }

// PauseFor is how long a platform stays paused after a challenge.
func (s Settings) PauseFor() time.Duration { return time.Duration(s.PauseHours) * time.Hour }

// Validate checks the settings.
func (s Settings) Validate() error {
	var errs []error
	for k, v := range s.DailyCaps {
		if v < 0 {
			errs = append(errs, fmt.Errorf("daily_caps.%s cannot be negative", k))
		}
	}
	check := func(name string, r Range) {
		if r.Min < 0 || r.Max < r.Min {
			errs = append(errs, fmt.Errorf("pacing.%s: need 0 <= min <= max, got %d..%d", name, r.Min, r.Max))
		}
	}
	check("keystroke_ms", s.Pacing.KeystrokeMS)
	check("between_fields_ms", s.Pacing.BetweenFieldsMS)
	check("between_applications_s", s.Pacing.BetweenApplicationsS)
	if s.PauseHours <= 0 {
		errs = append(errs, errors.New("pause_hours must be positive"))
	}
	if s.RenderTimeoutS < 1 || s.RenderTimeoutS > 120 {
		errs = append(errs, errors.New("render_timeout_s must be 1-120"))
	}
	return errors.Join(errs...)
}

// LoadSettings reads settings.yaml over the defaults. A missing file gives
// the defaults. Relative resume paths are resolved against the file's
// directory.
func LoadSettings(path string) (Settings, error) {
	s := Defaults()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	// settings.yaml is shared: other packages read their own keys (llm,
	// levels). Keep the apply keys and decode those strictly.
	var top map[string]yaml.Node
	if err := yaml.Unmarshal(data, &top); err != nil {
		return s, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	mine := map[string]yaml.Node{}
	for k, n := range top {
		if settingsKeys[k] {
			mine[k] = n
		}
	}
	if len(mine) > 0 {
		own, err := yaml.Marshal(mine)
		if err != nil {
			return s, err
		}
		dec := yaml.NewDecoder(bytes.NewReader(own))
		dec.KnownFields(true)
		if err := dec.Decode(&s); err != nil && !errors.Is(err, io.EOF) {
			return s, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
	}
	if s.DailyCaps == nil {
		s.DailyCaps = Defaults().DailyCaps
	}
	if s.Live == nil {
		s.Live = map[string]bool{}
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return s, err
	}
	for _, p := range []*string{&s.ResumeDefaultPDF, &s.ResumeDefaultDOCX} {
		*p = strings.TrimSpace(*p)
		if *p != "" && !filepath.IsAbs(*p) {
			*p = filepath.Join(dir, *p)
		}
	}
	if err := s.Validate(); err != nil {
		return s, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return s, nil
}
