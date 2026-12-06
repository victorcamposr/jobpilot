// Package llm talks to a language model. The default provider runs the
// Claude Code CLI in print mode, so jobpilot needs no API key: it uses the
// login the CLI already has.
package llm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Provider completes one prompt.
type Provider interface {
	Complete(ctx context.Context, system, prompt string) (string, error)
}

// Config selects and tunes the provider. It lives in settings.yaml in the
// data dir, under the "llm" key; every field is optional.
type Config struct {
	// Command is the Claude Code CLI binary (default "claude").
	Command string `yaml:"command"`
	// Model is passed to --model: an alias such as "sonnet" or a full name.
	Model string `yaml:"model"`
	// Timeout of one completion, as a Go duration ("3m").
	Timeout string `yaml:"timeout"`
	// ExtraArgs are appended to the command line.
	ExtraArgs []string `yaml:"extra_args"`
}

// Defaults of Config.
const (
	DefaultCommand = "claude"
	DefaultModel   = "sonnet"
	DefaultTimeout = 3 * time.Minute
)

// TimeoutOrDefault parses Timeout, falling back to DefaultTimeout.
func (c Config) TimeoutOrDefault() (time.Duration, error) {
	if strings.TrimSpace(c.Timeout) == "" {
		return DefaultTimeout, nil
	}
	d, err := time.ParseDuration(c.Timeout)
	if err != nil {
		return 0, fmt.Errorf("llm.timeout: %w", err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("llm.timeout must be positive, got %s", c.Timeout)
	}
	return d, nil
}

type settingsFile struct {
	LLM Config `yaml:"llm"`
}

// LoadConfig reads the llm section of a settings file. A missing file gives
// the defaults.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var s settingsFile
	if err := yaml.Unmarshal(data, &s); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := s.LLM.TimeoutOrDefault(); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return s.LLM, nil
}

// Fake is a Provider for tests: it answers from a function or a fixed reply
// and records the prompts it got.
type Fake struct {
	Reply string
	Func  func(system, prompt string) (string, error)

	mu    sync.Mutex
	calls []Call
}

// Call is one recorded completion request.
type Call struct {
	System, Prompt string
}

// Complete implements Provider.
func (f *Fake) Complete(ctx context.Context, system, prompt string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	f.mu.Lock()
	f.calls = append(f.calls, Call{system, prompt})
	f.mu.Unlock()
	if f.Func != nil {
		return f.Func(system, prompt)
	}
	return f.Reply, nil
}

// Calls returns the requests made so far.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}

// ExtractJSON returns the first JSON object of a reply, dropping a Markdown
// code fence or prose around it.
func ExtractJSON(reply string) (string, error) {
	start := strings.IndexByte(reply, '{')
	end := strings.LastIndexByte(reply, '}')
	if start < 0 || end < start {
		return "", errors.New("no JSON object in the reply")
	}
	return reply[start : end+1], nil
}
