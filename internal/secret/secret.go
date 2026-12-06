// Package secret keeps the sign-in credentials of the job sites outside the
// data dir: in the Windows Credential Manager (target "jobpilot/<site>"), or
// read-only in environment variables for CI and other systems.
//
// A password never leaves this package except to be typed into the site's own
// sign-in form: nothing here logs or prints it.
package secret

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"sort"
	"strings"
)

// Credential is the sign-in of one site.
type Credential struct {
	Site     string
	User     string
	Password string
}

// String hides the password, so a credential printed by mistake leaks nothing.
func (c Credential) String() string {
	return fmt.Sprintf("%s (%s)", c.Site, c.User)
}

// GoString hides the password from %#v too.
func (c Credential) GoString() string { return c.String() }

// Store reads and writes credentials.
type Store interface {
	// Get returns the credential of a site, or ErrNotFound.
	Get(site string) (Credential, error)
	// Set stores (or replaces) the credential of c.Site.
	Set(c Credential) error
	// Delete removes the credential of a site, or returns ErrNotFound.
	Delete(site string) error
	// List returns every stored credential without its password, by site.
	List() ([]Credential, error)
	// Name says where the credentials live, for messages.
	Name() string
}

// Errors of the stores.
var (
	ErrNotFound = errors.New("no credential stored")
	ErrReadOnly = errors.New("the credential store is read-only")
)

// TargetPrefix is the prefix of the Credential Manager target names.
const TargetPrefix = "jobpilot/"

var siteRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidSite checks a site name: lower-case letters, digits and dashes.
func ValidSite(site string) error {
	if !siteRe.MatchString(site) {
		return fmt.Errorf("site %q: use lower-case letters, digits and dashes", site)
	}
	return nil
}

// Target returns the Credential Manager target name of a site.
func Target(site string) string { return TargetPrefix + site }

// Default returns the store for this system: the environment overrides the
// Windows Credential Manager on Windows; elsewhere, or when
// JOBPILOT_SECRET_BACKEND=env, the environment alone (read-only).
func Default() Store {
	if os.Getenv("JOBPILOT_SECRET_BACKEND") == "env" {
		return Env{}
	}
	if ps := platformStore(); ps != nil {
		return Chain{Env{}, ps}
	}
	return Env{}
}

// --- environment -----------------------------------------------------------

// Env reads JOBPILOT_SECRET_<SITE>_USER and JOBPILOT_SECRET_<SITE>_PASS,
// where <SITE> is the site name in upper case with dashes as underscores.
// It cannot write.
type Env struct {
	// Lookup replaces os.LookupEnv (tests).
	Lookup func(string) (string, bool)
	// Environ replaces os.Environ (tests).
	Environ func() []string
}

func (e Env) lookup(k string) (string, bool) {
	if e.Lookup != nil {
		return e.Lookup(k)
	}
	return os.LookupEnv(k)
}

func (e Env) environ() []string {
	if e.Environ != nil {
		return e.Environ()
	}
	return os.Environ()
}

const envPrefix = "JOBPILOT_SECRET_"

// EnvName returns the environment variable of a site's user ("USER") or
// password ("PASS").
func EnvName(site, part string) string {
	return envPrefix + strings.ToUpper(strings.ReplaceAll(site, "-", "_")) + "_" + part
}

func (e Env) Name() string { return "environment" }

func (e Env) Get(site string) (Credential, error) {
	if err := ValidSite(site); err != nil {
		return Credential{}, err
	}
	user, ok1 := e.lookup(EnvName(site, "USER"))
	pass, ok2 := e.lookup(EnvName(site, "PASS"))
	if !ok1 || !ok2 || user == "" || pass == "" {
		return Credential{}, fmt.Errorf("%s: %w", site, ErrNotFound)
	}
	return Credential{Site: site, User: user, Password: pass}, nil
}

func (Env) Set(Credential) error { return ErrReadOnly }
func (Env) Delete(string) error  { return ErrReadOnly }
func (e Env) List() ([]Credential, error) {
	var out []Credential
	for _, kv := range e.environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(k, envPrefix) || !strings.HasSuffix(k, "_USER") {
			continue
		}
		site := strings.ToLower(strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(k, envPrefix), "_USER"), "_", "-"))
		if c, err := e.Get(site); err == nil {
			out = append(out, Credential{Site: c.Site, User: c.User})
		}
	}
	sortCreds(out)
	return out, nil
}

// --- memory (tests) --------------------------------------------------------

// Memory keeps credentials in a map. Tests use it.
type Memory struct{ m map[string]Credential }

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory { return &Memory{m: map[string]Credential{}} }

func (m *Memory) Name() string { return "memory" }

func (m *Memory) Get(site string) (Credential, error) {
	c, ok := m.m[site]
	if !ok {
		return Credential{}, fmt.Errorf("%s: %w", site, ErrNotFound)
	}
	return c, nil
}

func (m *Memory) Set(c Credential) error {
	if err := check(c); err != nil {
		return err
	}
	m.m[c.Site] = c
	return nil
}

func (m *Memory) Delete(site string) error {
	if _, ok := m.m[site]; !ok {
		return fmt.Errorf("%s: %w", site, ErrNotFound)
	}
	delete(m.m, site)
	return nil
}

func (m *Memory) List() ([]Credential, error) {
	var out []Credential
	for _, c := range m.m {
		out = append(out, Credential{Site: c.Site, User: c.User})
	}
	sortCreds(out)
	return out, nil
}

// --- chain -----------------------------------------------------------------

// Chain reads from the first store that has the site and writes to the last
// one that is writable.
type Chain []Store

// Name is the store that takes the writes.
func (c Chain) Name() string {
	if len(c) == 0 {
		return "no store"
	}
	return c[len(c)-1].Name()
}

func (c Chain) Get(site string) (Credential, error) {
	for _, s := range c {
		cr, err := s.Get(site)
		if err == nil {
			return cr, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return Credential{}, err
		}
	}
	return Credential{}, fmt.Errorf("%s: %w", site, ErrNotFound)
}

func (c Chain) Set(cr Credential) error {
	for i := len(c) - 1; i >= 0; i-- {
		if err := c[i].Set(cr); !errors.Is(err, ErrReadOnly) {
			return err
		}
	}
	return ErrReadOnly
}

func (c Chain) Delete(site string) error {
	for i := len(c) - 1; i >= 0; i-- {
		if err := c[i].Delete(site); !errors.Is(err, ErrReadOnly) {
			return err
		}
	}
	return ErrReadOnly
}

func (c Chain) List() ([]Credential, error) {
	seen := map[string]bool{}
	var out []Credential
	for _, s := range c {
		l, err := s.List()
		if err != nil {
			return nil, err
		}
		for _, cr := range l {
			if !seen[cr.Site] {
				seen[cr.Site] = true
				out = append(out, cr)
			}
		}
	}
	sortCreds(out)
	return out, nil
}

func sortCreds(c []Credential) {
	sort.Slice(c, func(i, j int) bool { return c[i].Site < c[j].Site })
}

func check(c Credential) error {
	if err := ValidSite(c.Site); err != nil {
		return err
	}
	if strings.TrimSpace(c.User) == "" {
		return errors.New("the user name is empty")
	}
	if c.Password == "" {
		return errors.New("the password is empty")
	}
	return nil
}

// --- generation ------------------------------------------------------------

// Character classes of a generated password. The symbols are the ones sign-up
// forms accept almost everywhere.
const (
	lower   = "abcdefghijkmnpqrstuvwxyz"
	upper   = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	digits  = "23456789"
	symbols = "!@#$%*-_+="
)

// MinGenerated is the shortest password Generate makes.
const MinGenerated = 12

// Generate returns a random password of n characters (at least
// MinGenerated) with lower and upper case letters, digits and symbols.
func Generate(n int) (string, error) {
	if n < MinGenerated {
		n = MinGenerated
	}
	all := lower + upper + digits + symbols
	b := make([]byte, n)
	// One of each class first, then any, then shuffle.
	for i, set := range []string{lower, upper, digits, symbols} {
		ch, err := randChar(set)
		if err != nil {
			return "", err
		}
		b[i] = ch
	}
	for i := 4; i < n; i++ {
		ch, err := randChar(all)
		if err != nil {
			return "", err
		}
		b[i] = ch
	}
	for i := n - 1; i > 0; i-- {
		j, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", err
		}
		b[i], b[j.Int64()] = b[j.Int64()], b[i]
	}
	return string(b), nil
}

func randChar(set string) (byte, error) {
	i, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
	if err != nil {
		return 0, err
	}
	return set[i.Int64()], nil
}

// Strong reports whether a password has every class Generate uses.
func Strong(p string) bool {
	return len(p) >= MinGenerated && strings.ContainsAny(p, lower) && strings.ContainsAny(p, upper) &&
		strings.ContainsAny(p, digits) && strings.ContainsAny(p, symbols)
}
