package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/secret"
)

// useMemorySecrets swaps the credential store and stdin for the test.
func useMemorySecrets(t *testing.T, in string) *secret.Memory {
	t.Helper()
	mem := secret.NewMemory()
	oldStore, oldIn := secretStore, stdin
	secretStore = func() secret.Store { return mem }
	stdin = strings.NewReader(in)
	t.Cleanup(func() { secretStore, stdin = oldStore, oldIn })
	return mem
}

func TestSecretCommandsNeverPrintThePassword(t *testing.T) {
	const pass = "Tr0ub4dor&3-horse"
	mem := useMemorySecrets(t, pass+"\r\n")
	ctx := context.Background()
	var out bytes.Buffer
	steps := [][]string{
		{"secret", "set", "linkedin", "--user", "me@example.com"},
		{"secret", "list"},
		{"secret", "generate", "catho", "--user", "me@example.com"},
		{"secret", "list"},
	}
	for _, args := range steps {
		if err := run(ctx, args, &out); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	c, err := mem.Get("linkedin")
	if err != nil || c.Password != pass || c.User != "me@example.com" {
		t.Fatalf("stored %v, %v", c, err)
	}
	gen, err := mem.Get("catho")
	if err != nil || !secret.Strong(gen.Password) {
		t.Fatalf("generated %v, %v", gen, err)
	}
	text := out.String()
	for _, p := range []string{pass, gen.Password} {
		if strings.Contains(text, p) {
			t.Fatalf("output shows a password:\n%s", text)
		}
	}
	if !strings.Contains(text, "linkedin      me@example.com") || !strings.Contains(text, "catho ") {
		t.Fatalf("list output:\n%s", text)
	}

	out.Reset()
	if err := run(ctx, []string{"secret", "delete", "linkedin"}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Get("linkedin"); err == nil {
		t.Fatal("delete left the credential")
	}
}

func TestSecretSetRefusesBadInput(t *testing.T) {
	useMemorySecrets(t, "")
	ctx := context.Background()
	var out bytes.Buffer
	for _, args := range [][]string{
		{"secret", "set", "linkedin", "--user", "me"},  // empty stdin
		{"secret", "set", "linkedin"},                  // no user
		{"secret", "set", "Linked In", "--user", "me"}, // bad site
		{"secret", "delete", "nothing-here"},           // not stored
		{"secret", "set", "--user", "me", "a", "b"},    // two sites
	} {
		if err := run(ctx, args, &out); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}
