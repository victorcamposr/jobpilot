package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/victorcamposr/jobpilot/internal/secret"
)

// secretStore is the credential store the commands use (tests swap it).
var secretStore = secret.Default

// stdin is where `secret set` reads the password (tests swap it).
var stdin io.Reader = os.Stdin

func cmdSecret(_ context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("secret set|list|delete|generate: %w", errUsage)
	}
	switch args[0] {
	case "set":
		return cmdSecretSet(args[1:], out)
	case "list":
		return cmdSecretList(args[1:], out)
	case "delete":
		return cmdSecretDelete(args[1:], out)
	case "generate":
		return cmdSecretGenerate(args[1:], out)
	}
	return fmt.Errorf("unknown secret command %q: use set, list, delete or generate", args[0])
}

// siteAndFlags parses "<site> [flags]" with the site first or last.
func siteAndFlags(fs interface {
	Parse([]string) error
	Args() []string
}, args []string) (string, error) {
	var site string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		site, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if site == "" && len(fs.Args()) == 1 {
		site = fs.Args()[0]
	} else if len(fs.Args()) > 0 {
		return "", fmt.Errorf("unexpected arguments %q", fs.Args())
	}
	if site == "" {
		return "", fmt.Errorf("give the site name: %w", errUsage)
	}
	return site, secret.ValidSite(site)
}

func cmdSecretSet(args []string, out io.Writer) error {
	fs := newFlags("secret set")
	user := fs.String("user", "", "user name or e-mail of the account")
	site, err := siteAndFlags(fs, args)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*user) == "" {
		return errors.New("secret set: --user is required")
	}
	pass, err := readPassword(out, site)
	if err != nil {
		return err
	}
	st := secretStore()
	if err := st.Set(secret.Credential{Site: site, User: *user, Password: pass}); err != nil {
		return err
	}
	fmt.Fprintf(out, "stored the %s sign-in of %s in the %s\n", site, *user, st.Name())
	return nil
}

// readPassword reads one line from stdin without echo when it is a terminal.
// The password never comes from the command line, where the shell history
// and the process list would keep it.
func readPassword(out io.Writer, site string) (string, error) {
	var pass string
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprintf(out, "password for %s (not shown): ", site)
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(out)
		if err != nil {
			return "", err
		}
		pass = string(b)
	} else {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		pass = line
	}
	pass = strings.TrimRight(pass, "\r\n")
	if pass == "" {
		return "", errors.New("secret set: empty password on stdin")
	}
	return pass, nil
}

func cmdSecretList(args []string, out io.Writer) error {
	fs := newFlags("secret list")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st := secretStore()
	list, err := st.List()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintf(out, "no sign-in stored (%s)\n", st.Name())
		return nil
	}
	for _, c := range list {
		fmt.Fprintf(out, "%-13s %s\n", c.Site, c.User)
	}
	return nil
}

func cmdSecretDelete(args []string, out io.Writer) error {
	fs := newFlags("secret delete")
	site, err := siteAndFlags(fs, args)
	if err != nil {
		return err
	}
	if err := secretStore().Delete(site); err != nil {
		return err
	}
	fmt.Fprintf(out, "deleted the %s sign-in\n", site)
	return nil
}

func cmdSecretGenerate(args []string, out io.Writer) error {
	fs := newFlags("secret generate")
	user := fs.String("user", "", "user name or e-mail of the new account")
	n := fs.Int("length", 20, "password length")
	site, err := siteAndFlags(fs, args)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*user) == "" {
		return errors.New("secret generate: --user is required")
	}
	if _, err := generateSecret(site, *user, *n); err != nil {
		return err
	}
	fmt.Fprintf(out, "stored a new random %s password for %s in the %s (not shown)\n", site, *user, secretStore().Name())
	return nil
}

// generateSecret makes and stores a random password; signup uses it.
func generateSecret(site, user string, n int) (secret.Credential, error) {
	pass, err := secret.Generate(n)
	if err != nil {
		return secret.Credential{}, err
	}
	c := secret.Credential{Site: site, User: user, Password: pass}
	if err := secretStore().Set(c); err != nil {
		return secret.Credential{}, err
	}
	return c, nil
}
