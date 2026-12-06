# jobpilot

[![ci](https://github.com/victorcamposr/jobpilot/actions/workflows/ci.yml/badge.svg)](https://github.com/victorcamposr/jobpilot/actions/workflows/ci.yml)

A personal job-search pipeline in Go. It finds remote Go jobs on public job boards and applicant tracking systems,
filters and scores them against a profile of verified facts, and tells you which skills the jobs ask for that you
do not have yet. Later phases render a tailored resume per job and apply through a real browser
(see [docs/PLAN.md](docs/PLAN.md)).

**Status: phase 1 of 5.** Sources, store, matching and the `fetch`, `list`, `show` and `gaps` commands work. Resume
tailoring, applying and scheduling are not built yet.

## Principles

1. **Truth only.** Everything jobpilot says about you comes from `profile.yaml`, a list of facts with ids. Later
   phases may select, reorder and rephrase facts, never add a claim. Skills you are still learning are marked
   `studying` and never count as experience.
2. **Data stays out of Git.** Profile, answers, database and anything generated live in the data dir
   (`JOBPILOT_HOME`, default `~/.jobpilot`). The repository ships only fake data in `examples/`.
3. **Polite automation.** A descriptive User-Agent, a delay between two calls to the same host, the call limits each
   board asks for (Remotive: four calls a day), and a hard stop on rate limits.
4. **Dry run first.** Every apply adapter (phase 3 onward) fills the form and takes a screenshot without submitting
   until its dry runs look right.

## Quick start

Requires Go 1.27. No cgo: SQLite is [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite).

```sh
go install github.com/victorcamposr/jobpilot/cmd/jobpilot@latest

mkdir -p ~/.jobpilot
cp examples/profile.yaml examples/answers.yaml examples/companies.yaml ~/.jobpilot/
# edit the three files: your facts, your answers, the companies you care about

jobpilot fetch            # every source; --source lever for one
jobpilot list             # jobs that pass the filter, best score first
jobpilot list --all       # rejected jobs too, with the reason
jobpilot show 42          # verdict, Go evidence, score breakdown, gaps, description
jobpilot gaps             # skills the matched jobs ask for that your profile lacks
jobpilot rescore          # after editing profile.yaml
```

`GITHUB_TOKEN` (optional) raises the GitHub API limit for the backend-br source.

## Sources

| Source | Endpoint | Notes |
|---|---|---|
| Greenhouse | `boards-api.greenhouse.io/v1/boards/{co}/jobs?content=true` | companies from `companies.yaml` |
| Lever | `api.lever.co/v0/postings/{co}?mode=json` | companies from `companies.yaml` |
| Ashby | `api.ashbyhq.com/posting-api/job-board/{co}?includeCompensation=true` | companies from `companies.yaml` |
| Workable | `apply.workable.com/api/v1/widget/accounts/{co}?details=true` | throttles clients that ask for missing accounts |
| backend-br/vagas | GitHub Issues API, open issues labeled `Go` | labels give modality, contract and level |
| Himalayas | `himalayas.app/jobs/api/search?q=golang` | do not redistribute the listings |
| RemoteOK | `remoteok.com/api?tag=golang` | link back to the posting |
| We Work Remotely | back-end programming RSS feed | link back to the posting |
| Remotive | `remotive.com/api/remote-jobs?search=golang` | at most four calls a day, enforced from the call log |

Gupy and LinkedIn have no usable public API; they come with the browser engine in phases 3 and 4.

The same job seen twice is stored once: the key is the canonical apply URL (no tracking parameters, no `/apply`),
and a hash of the normalized company and title merges the same opening posted on two boards.

## Matching

- **Filter.** Remote only. Brazil-friendly unless `international: true` in `answers.yaml`: Brazil, Latin America,
  "anywhere" and companies from `companies.yaml` pass; a location limited to other countries, or a description
  that says "US only" or asks for US work authorization, fails. Go must be asked for: "Golang", or a capitalized
  "Go" next to tech words, after "with" or "em", or on a skills list. "Go-to-market" and "go above and beyond" do
  not count. Internships, junior-only, staff, principal, lead and manager roles fail.
- **Score (0-100).** Each technology the job names counts by where it appears (title and requirements 1.0, tags
  0.8, other text 0.6, nice-to-have 0.4) and earns credit by how you used it (work 1.0, project 0.7, studying
  0.25). Sections are found by their headings in Portuguese, English and Spanish.
- **Gaps.** Technologies from a curated dictionary ([techdict.go](internal/match/techdict.go)) that the job names
  and your profile lacks. `jobpilot gaps` counts them over all matched jobs: a study list.

## Applying

Requires Microsoft Edge or Google Chrome. The browser runs headless on its own profile in `$JOBPILOT_HOME/browser`;
add `--visible` to any command to watch it.

```sh
cp examples/settings.yaml ~/.jobpilot/     # caps, live switches, pacing, default resume
jobpilot browser import --from edge        # copy your sessions (close Edge first); --from chrome, --profile "Profile 1"
jobpilot browser check                     # which boards the jobpilot browser is signed in to
jobpilot apply 42 --dry-run                # fill the form, screenshot it, never submit
```

`apply` picks the adapter from the apply URL (Greenhouse, Lever and Ashby for now), uploads `out/<id>/resume.pdf` or
`resume.docx` when they exist (else `resume_default_pdf` from `settings.yaml`), and answers each question from
`profile.yaml` and `answers.yaml`. It prints what it filled, what it left empty on purpose and what it could not
answer; the screenshot goes to `out/<id>/apply-<adapter>.png`. A job with a required question it cannot answer is
marked `needs_input`: add the answer to `custom` in `answers.yaml` and run it again.

An adapter submits only when `live.<adapter>` is true in `settings.yaml` and `--dry-run` is not given. Every
attempt, dry runs included, counts toward the daily cap of its platform, and a captcha, checkpoint, block page or
login wall pauses the platform for `pause_hours`.

## Layout

```
cmd/jobpilot/       CLI
internal/profile/   profile.yaml and answers.yaml: schema, loader, validation
internal/source/    Source interface, HTTP client, one file per board
internal/store/     SQLite schema and migrations: jobs, scores, applications, events, source_calls, pauses, apply runs
internal/match/     filter, Go detection, score, gaps, tech dictionary
internal/guard/     settings.yaml, daily caps, pacing, challenge detection, platform pause
internal/browser/   Edge/Chrome launcher (go-rod), session import, one-browser lock
internal/apply/     form engine, Greenhouse/Lever/Ashby adapters; apply/answer maps questions to answers
examples/           fake profile, answers, settings and a starter company list
```

## License

MIT
