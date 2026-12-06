package secret

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func fakeEnv(m map[string]string) Env {
	return Env{
		Lookup: func(k string) (string, bool) { v, ok := m[k]; return v, ok },
		Environ: func() []string {
			var out []string
			for k, v := range m {
				out = append(out, k+"="+v)
			}
			return out
		},
	}
}

func TestEnv(t *testing.T) {
	e := fakeEnv(map[string]string{
		"JOBPILOT_SECRET_LINKEDIN_USER":    "me@example.com",
		"JOBPILOT_SECRET_LINKEDIN_PASS":    "pw-linkedin",
		"JOBPILOT_SECRET_GEEK_HUNTER_USER": "me2@example.com",
		"JOBPILOT_SECRET_GEEK_HUNTER_PASS": "pw-geek",
		"JOBPILOT_SECRET_CATHO_USER":       "no-password@example.com",
		"OTHER":                            "x",
	})
	c, err := e.Get("linkedin")
	if err != nil || c.User != "me@example.com" || c.Password != "pw-linkedin" {
		t.Fatalf("Get linkedin = %v, %v", c, err)
	}
	if c, err := e.Get("geek-hunter"); err != nil || c.Password != "pw-geek" {
		t.Fatalf("Get geek-hunter = %v, %v", c, err)
	}
	if _, err := e.Get("catho"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get catho without password: %v, want ErrNotFound", err)
	}
	if _, err := e.Get("Bad Site"); err == nil {
		t.Fatal("bad site name accepted")
	}
	if err := e.Set(Credential{Site: "x", User: "u", Password: "p"}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Set on env: %v", err)
	}
	l, err := e.List()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range l {
		if c.Password != "" {
			t.Fatalf("List leaked a password for %s", c.Site)
		}
		got = append(got, c.Site+"="+c.User)
	}
	if want := "geek-hunter=me2@example.com,linkedin=me@example.com"; strings.Join(got, ",") != want {
		t.Fatalf("List = %v, want %s", got, want)
	}
}

func TestChain(t *testing.T) {
	mem := NewMemory()
	ch := Chain{fakeEnv(map[string]string{"JOBPILOT_SECRET_GUPY_USER": "env", "JOBPILOT_SECRET_GUPY_PASS": "env-pw"}), mem}
	if err := ch.Set(Credential{Site: "gupy", User: "mem", Password: "mem-pw"}); err != nil {
		t.Fatal(err)
	}
	if err := ch.Set(Credential{Site: "catho", User: "mem", Password: "catho-pw"}); err != nil {
		t.Fatal(err)
	}
	// The environment wins.
	if c, _ := ch.Get("gupy"); c.User != "env" {
		t.Fatalf("Get gupy = %v, want the env one", c)
	}
	if c, _ := ch.Get("catho"); c.Password != "catho-pw" {
		t.Fatalf("Get catho = %v", c)
	}
	l, _ := ch.List()
	if len(l) != 2 {
		t.Fatalf("List = %v", l)
	}
	if err := ch.Delete("catho"); err != nil {
		t.Fatal(err)
	}
	if _, err := ch.Get("catho"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if err := ch.Delete("catho"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestCredentialHidesPassword(t *testing.T) {
	c := Credential{Site: "linkedin", User: "me", Password: "s3cret-value"}
	for _, s := range []string{fmt.Sprint(c), fmt.Sprintf("%v %+v %#v %s", c, c, c, c)} {
		if strings.Contains(s, "s3cret") {
			t.Fatalf("formatted credential shows the password: %s", s)
		}
	}
}

func TestGenerate(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		p, err := Generate(20)
		if err != nil {
			t.Fatal(err)
		}
		if len(p) != 20 || !Strong(p) {
			t.Fatalf("weak password %q", p)
		}
		if seen[p] {
			t.Fatal("repeated password")
		}
		seen[p] = true
	}
	if p, _ := Generate(4); len(p) != MinGenerated {
		t.Fatalf("short length not raised: %d", len(p))
	}
}

func TestValidSite(t *testing.T) {
	for _, s := range []string{"linkedin", "geek-hunter", "x1"} {
		if ValidSite(s) != nil {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"", "LinkedIn", "a b", "-x", "a/b"} {
		if ValidSite(s) == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestBlob(t *testing.T) {
	for _, p := range []string{"abcd", "Senha-ç@2024!", "x"} {
		if got := DecodeBlob(EncodeBlob(p)); got != p {
			t.Errorf("UTF-16 round trip of %q = %q", p, got)
		}
	}
	// A blob written as UTF-8 by another tool still reads.
	if got := DecodeBlob([]byte("abcd")); got != "abcd" {
		t.Errorf("UTF-8 blob = %q", got)
	}
	// cmdkey style with a trailing NUL.
	if got := DecodeBlob(append(EncodeBlob("pw"), 0, 0)); got != "pw" {
		t.Errorf("trailing NUL = %q", got)
	}
}
