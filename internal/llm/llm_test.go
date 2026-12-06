package llm

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	c, err := LoadConfig(filepath.Join(dir, "missing.yaml"))
	if err != nil || c.Model != "" {
		t.Fatalf("missing file should give defaults: %+v %v", c, err)
	}
	path := filepath.Join(dir, "settings.yaml")
	if err := os.WriteFile(path, []byte("llm:\n  model: haiku\n  timeout: 90s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewClaudeCLI(c)
	if err != nil {
		t.Fatal(err)
	}
	if p.Model != "haiku" || p.Timeout != 90*time.Second || p.Command != DefaultCommand {
		t.Errorf("provider %+v", p)
	}
	if err := os.WriteFile(path, []byte("llm:\n  timeout: soon\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Error("bad timeout should fail")
	}
}

func TestClaudeArgs(t *testing.T) {
	p, _ := NewClaudeCLI(Config{})
	args := p.Args("be brief")
	for _, want := range []string{"--print", "json", "--no-session-persistence", "--model", DefaultModel, "--system-prompt", "be brief"} {
		if !slices.Contains(args, want) {
			t.Errorf("args %v lack %q", args, want)
		}
	}
	i := slices.Index(args, "--tools")
	if i < 0 || args[i+1] != "" {
		t.Errorf("tools must be disabled: %v", args)
	}
}

func TestParseCLIOutput(t *testing.T) {
	got, err := parseCLIOutput([]byte(`{"type":"result","subtype":"success","is_error":false,"result":"{\"ok\":true}"}`))
	if err != nil || got != `{"ok":true}` {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := parseCLIOutput([]byte(`{"type":"result","subtype":"error_max_turns","is_error":true,"result":"x"}`)); err == nil {
		t.Error("error result should fail")
	}
	if _, err := parseCLIOutput([]byte("not json")); err == nil {
		t.Error("garbage should fail")
	}
}

func TestClaudeTimeout(t *testing.T) {
	// The fake CLI is this test binary running TestHelperSleep.
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	p := &ClaudeCLI{Command: exe, Timeout: 300 * time.Millisecond, args: []string{"-test.run=^TestHelperSleep$"}}
	t.Setenv("JOBPILOT_LLM_HELPER", "sleep")
	start := time.Now()
	_, err = p.Complete(context.Background(), "", "")
	if err == nil || !strings.Contains(err.Error(), "no answer within") {
		t.Fatalf("want a timeout error, got %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("timeout not enforced: %s", time.Since(start))
	}
}

// TestHelperSleep is the fake CLI of TestClaudeTimeout.
func TestHelperSleep(t *testing.T) {
	if os.Getenv("JOBPILOT_LLM_HELPER") != "sleep" {
		t.Skip("helper process only")
	}
	time.Sleep(time.Minute)
}

func TestFake(t *testing.T) {
	f := &Fake{Reply: "hi"}
	got, err := f.Complete(context.Background(), "s", "p")
	if err != nil || got != "hi" || len(f.Calls()) != 1 || f.Calls()[0].Prompt != "p" {
		t.Fatalf("fake: %q %v %+v", got, err, f.Calls())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Complete(ctx, "", ""); err == nil {
		t.Error("canceled context should fail")
	}
}

func TestExtractJSON(t *testing.T) {
	got, err := ExtractJSON("Sure:\n```json\n{\"a\": {\"b\": 1}}\n```")
	if err != nil || got != `{"a": {"b": 1}}` {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := ExtractJSON("nothing"); err == nil {
		t.Error("want error")
	}
}
