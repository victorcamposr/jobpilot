package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/login"
	"github.com/victorcamposr/jobpilot/internal/store"
)

func loginNames() string {
	var n []string
	for _, s := range login.Sites() {
		n = append(n, s.Name)
	}
	return strings.Join(n, ", ")
}

// pickSites reads "<site>" or "--all" for login and signup.
func pickSites(all bool, pos []string, allowed func(login.Site) bool) ([]login.Site, error) {
	if all == (len(pos) > 0) {
		return nil, fmt.Errorf("give one site or --all (%s): %w", loginNames(), errUsage)
	}
	if all {
		var out []login.Site
		for _, s := range login.Sites() {
			if allowed == nil || allowed(s) {
				out = append(out, s)
			}
		}
		return out, nil
	}
	var out []login.Site
	for _, name := range pos {
		s, ok := login.Get(name)
		if !ok || (allowed != nil && !allowed(s)) {
			return nil, fmt.Errorf("unknown site %q: %s", name, loginNames())
		}
		out = append(out, s)
	}
	return out, nil
}

// splitArgs separates flags from positional arguments.
func splitArgs(args []string) (flags, pos []string) {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			pos = append(pos, a)
		}
	}
	return flags, pos
}

func cmdLogin(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("login")
	all := fs.Bool("all", false, "every site, Outlook first")
	verbose := fs.Bool("v", false, "print each step")
	browserMode := browserFlags(fs)
	flags, pos := splitArgs(args)
	if err := fs.Parse(flags); err != nil {
		return err
	}
	sites, err := pickSites(*all, pos, nil)
	if err != nil {
		return err
	}
	m, err := browserMode()
	if err != nil {
		return err
	}
	dir, err := home()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, dbPath(dir))
	if err != nil {
		return err
	}
	defer st.Close()
	settings, err := guard.LoadSettings(settingsPath(dir))
	if err != nil {
		return err
	}
	secrets := secretStore()

	// Sites without a credential need no browser.
	var results []login.Result
	var todo []login.Site
	for _, s := range sites {
		if _, err := secrets.Get(s.SecretName()); err != nil {
			results = append(results, login.Result{Site: s.Name, Status: login.StatusNoCredentials,
				Detail: "jobpilot secret set " + s.SecretName() + " --user <login>"})
			continue
		}
		todo = append(todo, s)
	}
	const row = "%-13s %-18s %s\n"
	fmt.Fprintf(out, row, "SITE", "STATUS", "DETAIL")
	for _, r := range results {
		fmt.Fprintf(out, row, r.Site, r.Status, r.Detail)
	}
	if len(todo) == 0 {
		return nil
	}

	b, err := browser.Launch(ctx, browser.Options{Home: dir, Mode: m})
	if err != nil {
		return err
	}
	defer b.Close()
	env := &login.Env{
		Browser: b, Secrets: secrets, Guard: &guard.Guard{Settings: settings, Store: st},
		Pacer: guard.NewPacer(settings.Pacing), ShotDir: filepath.Join(dir, "out", "login"),
		Mail: &login.Mailbox{Browser: b},
	}
	if c, err := secrets.Get("outlook"); err == nil {
		env.Mail.Account = c.User
	}
	if *verbose {
		env.Log = func(format string, a ...any) { fmt.Fprintf(out, "  "+format+"\n", a...) }
	}
	failed := 0
	for _, s := range todo {
		r := login.Run(ctx, env, s)
		fmt.Fprintf(out, row, r.Site, r.Status, r.Detail)
		if r.Screenshot != "" {
			fmt.Fprintf(out, "%-13s %-18s screenshot: %s\n", "", "", r.Screenshot)
		}
		if r.Status == login.StatusFailed {
			failed++
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return ctx.Err()
		}
	}
	if failed > 0 && len(todo) == 1 {
		return fmt.Errorf("%s: sign-in failed", todo[0].Name)
	}
	return nil
}

// cmdUnpause lifts the pause of a platform (after the owner solved what
// stopped it).
func cmdUnpause(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("unpause <platform>: %w", errUsage)
	}
	dir, err := home()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, dbPath(dir))
	if err != nil {
		return err
	}
	defer st.Close()
	p, on, err := st.ActivePause(ctx, args[0])
	if err != nil {
		return err
	}
	if !on {
		fmt.Fprintf(out, "%s is not paused\n", args[0])
		return nil
	}
	if err := st.ClearPause(ctx, args[0]); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s unpaused (was: %s)\n", args[0], p.Reason)
	return nil
}
