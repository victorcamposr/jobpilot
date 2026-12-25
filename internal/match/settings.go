package match

import (
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// filterSettings are the keys of settings.yaml the matcher reads.
type filterSettings struct {
	Levels    []string `yaml:"levels"`
	Languages []string `yaml:"languages"`
	English   string   `yaml:"english"`
	Local     []string `yaml:"local_companies"`
}

// readSettings reads the matcher keys of a settings file. A missing file
// gives the zero value, which means the defaults.
func readSettings(path string) (filterSettings, error) {
	var s filterSettings
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := yaml.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// LoadLevels reads the levels list of a settings file (settings.yaml). A
// missing file or list gives DefaultLevels.
func LoadLevels(path string) ([]Level, error) {
	s, err := readSettings(path)
	if err != nil {
		return nil, err
	}
	levels, err := ParseLevels(s.Levels)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return levels, nil
}

// LoadLanguages reads the languages list of a settings file. A missing file
// or list gives DefaultLanguages.
func LoadLanguages(path string) ([]Language, error) {
	s, err := readSettings(path)
	if err != nil {
		return nil, err
	}
	langs, err := ParseLanguages(s.Languages)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return langs, nil
}

// LoadLocalCompanies reads the local_companies list of a settings file: the
// names of Brazilian and Latin American companies.
func LoadLocalCompanies(path string) ([]string, error) {
	s, err := readSettings(path)
	return s.Local, err
}

// LoadEnglish reads the english key of a settings file. A missing file or
// key gives EnglishAny.
func LoadEnglish(path string) (English, error) {
	s, err := readSettings(path)
	if err != nil {
		return "", err
	}
	e, err := ParseEnglish(s.English)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return e, nil
}
