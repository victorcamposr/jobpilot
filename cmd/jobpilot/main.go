// Command jobpilot finds remote Go jobs, scores them against a profile of
// verified facts and keeps them in a local SQLite database.
//
// Usage:
//
//	jobpilot fetch [--source name]
//	jobpilot list [--min-score N] [--status s] [--all]
//	jobpilot show <id> [--full]
//	jobpilot gaps [--top N]
//	jobpilot rescore
//	jobpilot tailor <id> [--no-llm] [--lang pt|en] [--model m]
//	jobpilot tailor --top N [--no-llm] [--lang pt|en] [--model m]
//	jobpilot apply <id> [--dry-run] [--visible]
//	jobpilot browser import --from edge|chrome [--profile Default]
//	jobpilot browser check [--site name] [--visible]
//	jobpilot secret set|list|delete|generate <site> [--user u]
//	jobpilot login <site>|--all [--visible|--headless] [-v]
//	jobpilot unpause <platform>
//	jobpilot skip <id> --reason text
//	jobpilot report [--date YYYY-MM-DD]
//	jobpilot schedule install|remove|status
//
// Data lives in JOBPILOT_HOME (default ~/.jobpilot): profile.yaml,
// answers.yaml, companies.yaml, settings.yaml (optional), jobpilot.db, and
// out/<job-id>/ with the tailored resumes.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
)

const usage = `jobpilot finds remote Go jobs and scores them against your profile.

Usage:
  jobpilot fetch [--source name]                    fetch every source (or one) and score the jobs
  jobpilot list [--min-score N] [--status s] [--all] list scored jobs, best first
  jobpilot show <id> [--full]                       one job: verdict, score breakdown and gaps
  jobpilot gaps [--top N]                           skills matched jobs ask for that you lack
  jobpilot rescore                                  score every stored job again (after editing the profile)
  jobpilot tailor <id> [--no-llm] [--lang pt|en]    tailored resume (HTML, PDF, DOCX) and report in out/<id>/
  jobpilot tailor --top N [--no-llm] [--lang pt|en] the same for the N best jobs not applied to yet
                                                    (--model m overrides the LLM model of settings.yaml)
  jobpilot apply <id> [--dry-run] [--visible]       fill the application form (dry run unless live in settings.yaml)
  jobpilot run [--dry-run] [--top N] [--source s]   fetch, rescore, then tailor and apply to the N best jobs
               [--min-score N] [--no-fetch]         (run: min_score and top in settings.yaml; caps apply)
               [--plan]                             (--plan: print the jobs it would apply to and stop)
  jobpilot browser import --from edge|chrome        copy your browser sessions into jobpilot's profile
  jobpilot browser check [--site name]              which job sites the jobpilot browser is signed in to
  jobpilot secret set <site> --user u               store a site sign-in (password read from stdin, never shown)
  jobpilot secret list | delete <site>              stored sign-ins (site and user only) / forget one
  jobpilot secret generate <site> --user u          store a new random password for an account jobpilot creates
  jobpilot login <site>|--all [-v]                  sign the jobpilot browser in with the stored sign-ins
  jobpilot unpause <platform>                       lift a pause after you solved what stopped the platform
  jobpilot skip <id> --reason text                  mark a job as not a fit; run never tries it again
  jobpilot report [--date YYYY-MM-DD]               the day's report in out/report-<date>.md (report: lang in settings.yaml)
  jobpilot inbox [--days N] [--visible] [--no-llm] [--act] [--alert]
                                                    read company replies in Outlook web, link them to applications,
                                                    flag next steps; writes out/inbox-<date>.md; --act opens the
                                                    e-mail confirmation links of hiring platforms, off the screen;
                                                    --alert exits 3 unless a test, an interview or a deadline came
  jobpilot schedule install|remove|status           run, inbox --act, then report, at the schedule: times (Windows Task Scheduler)

Data dir: JOBPILOT_HOME, default ~/.jobpilot. Start by copying examples/*.yaml there.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		if errors.Is(err, errNoAlert) {
			os.Exit(3)
		}
		fmt.Fprintln(os.Stderr, "jobpilot:", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("see jobpilot help")

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(out, usage)
		return nil
	case "fetch":
		return cmdFetch(ctx, rest, out)
	case "list":
		return cmdList(ctx, rest, out)
	case "show":
		return cmdShow(ctx, rest, out)
	case "gaps":
		return cmdGaps(ctx, rest, out)
	case "rescore":
		return cmdRescore(ctx, rest, out)
	case "tailor":
		return cmdTailor(ctx, rest, out)
	case "run":
		return cmdRun(ctx, rest, out)
	case "apply":
		return cmdApply(ctx, rest, out)
	case "browser":
		return cmdBrowser(ctx, rest, out)
	case "secret":
		return cmdSecret(ctx, rest, out)
	case "login":
		return cmdLogin(ctx, rest, out)
	case "unpause":
		return cmdUnpause(ctx, rest, out)
	case "skip":
		return cmdSkip(ctx, rest, out)
	case "report":
		return cmdReport(ctx, rest, out)
	case "inbox":
		return cmdInbox(ctx, rest, out)
	case "schedule":
		return cmdSchedule(ctx, rest, out)
	case "scheduled":
		return cmdScheduled(ctx, rest, out)
	}
	fmt.Fprint(os.Stderr, usage)
	return fmt.Errorf("unknown command %q", cmd)
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	return fs
}

// home returns the data dir, creating it if needed.
func home() (string, error) {
	dir, err := profileHome()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func dbPath(dir string) string { return filepath.Join(dir, "jobpilot.db") }
