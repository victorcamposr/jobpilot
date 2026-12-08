package main

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/store"
)

// cmdSkip marks a job as skipped with the reason: `run` and `apply --top`
// pick only new and tailored jobs, so it is never tried again.
func cmdSkip(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("skip")
	reason := fs.String("reason", "", "why the job is not a fit (kept in the job's note)")
	var idArg string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		idArg, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if idArg == "" && fs.NArg() > 0 {
		idArg = fs.Arg(0)
	}
	id, err := strconv.ParseInt(idArg, 10, 64)
	if err != nil {
		return fmt.Errorf("skip <id> --reason text: %w", errUsage)
	}
	if strings.TrimSpace(*reason) == "" {
		return fmt.Errorf("skip %d: give --reason: %w", id, errUsage)
	}
	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()
	job, err := e.store.Job(ctx, id)
	if err != nil {
		return err
	}
	if err := e.store.SetStatus(ctx, id, store.StatusSkipped, store.NotAFitPrefix+strings.TrimSpace(*reason)); err != nil {
		return err
	}
	fmt.Fprintf(out, "job %d (%s: %s) skipped: %s\n", id, job.Company, job.Title, strings.TrimSpace(*reason))
	return nil
}
