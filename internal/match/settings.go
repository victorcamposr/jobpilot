package match

import (
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// LoadLevels reads the levels list of a settings file (settings.yaml). A
// missing file or list gives DefaultLevels.
func LoadLevels(path string) ([]Level, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ParseLevels(nil)
	}
	if err != nil {
		return nil, err
	}
	var s struct {
		Levels []string `yaml:"levels"`
	}
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	levels, err := ParseLevels(s.Levels)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return levels, nil
}
