package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ClaudeCLI runs the Claude Code CLI in print mode: no tools, no session
// saved, no user or project settings, JSON output. The prompt goes in on
// stdin, so its size is not limited by the command line.
type ClaudeCLI struct {
	Command   string
	Model     string
	Timeout   time.Duration
	ExtraArgs []string
	// Dir is the working directory of the CLI. It defaults to the system
	// temp dir, so no project instructions (CLAUDE.md) are picked up.
	Dir string

	args []string // replaces Args in tests
}

// NewClaudeCLI builds the provider from a Config, filling the defaults.
func NewClaudeCLI(c Config) (*ClaudeCLI, error) {
	timeout, err := c.TimeoutOrDefault()
	if err != nil {
		return nil, err
	}
	p := &ClaudeCLI{Command: c.Command, Model: c.Model, Timeout: timeout, ExtraArgs: c.ExtraArgs}
	if p.Command == "" {
		p.Command = DefaultCommand
	}
	if p.Model == "" {
		p.Model = DefaultModel
	}
	return p, nil
}

// Args returns the command line arguments for one completion.
func (c *ClaudeCLI) Args(system string) []string {
	args := []string{
		"--print",
		"--output-format", "json",
		"--tools", "",
		"--no-session-persistence",
		"--setting-sources", "",
		"--strict-mcp-config",
	}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	if system != "" {
		args = append(args, "--system-prompt", system)
	}
	return append(args, c.ExtraArgs...)
}

// cliResult is the part of the CLI's JSON output jobpilot reads.
type cliResult struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
}

// Complete implements Provider.
func (c *ClaudeCLI) Complete(ctx context.Context, system, prompt string) (string, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := c.Args(system)
	if c.args != nil {
		args = c.args
	}
	cmd := exec.CommandContext(ctx, c.Command, args...)
	cmd.Dir = c.Dir
	if cmd.Dir == "" {
		cmd.Dir = os.TempDir()
	}
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A child the CLI started may keep the pipes open after the kill.
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("%s: no answer within %s", c.Command, timeout)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", c.Command, err, tail(stderr.String()+stdout.String(), 400))
	}
	return parseCLIOutput(stdout.Bytes())
}

func parseCLIOutput(out []byte) (string, error) {
	var r cliResult
	if err := json.Unmarshal(bytes.TrimSpace(out), &r); err != nil {
		return "", fmt.Errorf("claude output is not JSON: %w: %s", err, tail(string(out), 200))
	}
	if r.IsError || (r.Subtype != "" && r.Subtype != "success") {
		return "", fmt.Errorf("claude answered with an error (%s): %s", r.Subtype, tail(r.Result, 400))
	}
	return r.Result, nil
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return "..." + string(r[len(r)-n:])
	}
	return s
}
