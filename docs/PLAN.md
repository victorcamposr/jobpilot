# jobpilot: plan

A personal job-search pipeline in Go: find remote Go jobs, score them against a
profile of verified facts, render a tailored ATS-friendly resume per job and
submit the application through a real browser.

## Principles

1. **Truth only.** The resume is assembled from `profile.yaml`, a list of facts
   with ids. The tailoring step may select, reorder and rephrase facts and pick
   which keywords to surface; it may never add a claim. A validator rejects any
   bullet that does not cite a fact id and any skill that is not in the profile.
   Skills the candidate is still learning that the job asks for are listed in
   the skills section only, never in the summary or a bullet.
2. **Data stays out of Git.** Everything personal lives in the data dir
   (`JOBPILOT_HOME`, default `~/.jobpilot`): profile, answers, SQLite database,
   browser profile, generated PDFs, screenshots. The repo ships only
   `examples/` with fake data.
3. **Polite automation.** Per-platform daily caps, human-paced input, one
   browser at a time, and a hard stop when a platform shows a challenge
   (captcha, "unusual activity", login wall): the platform is paused for 72 h
   and the report says why. No fingerprint spoofing.
4. **Dry run first.** Every apply adapter has `--dry-run`: fill the form, take a
   screenshot, do not submit. An adapter is switched to live only after its dry
   runs look right.

## Layout

```
cmd/jobpilot/          CLI: fetch, list, show, tailor, apply, browser, run, report
internal/source/       Source interface + one file per board
internal/store/        SQLite (modernc.org/sqlite, no cgo): jobs, applications, events
internal/match/        normalize, filter, score, gaps
internal/profile/      profile.yaml + answers.yaml schema and loader
internal/resume/       html/template -> PDF (headless Chrome via rod), ATS lint
internal/llm/          Provider interface; Claude Code CLI (`claude -p`) by default
internal/browser/      Edge/Chrome launcher (go-rod, persistent profile), session import, lock
internal/secret/       site sign-ins (Windows Credential Manager, env fallback)
internal/login/        sign-in engine per site, e-mail codes from Outlook web
internal/apply/        form engine + adapters; apply/answer maps questions to answers
internal/guard/        caps, pacing, challenge detection, platform pause
internal/notify/       daily report
```

## Sources

| Source | Access | Notes |
|---|---|---|
| Greenhouse | `boards-api.greenhouse.io/v1/boards/{co}/jobs?content=true` | company list in `companies.yaml` |
| Lever | `api.lever.co/v0/postings/{co}?mode=json` | same |
| Ashby | `api.ashbyhq.com/posting-api/job-board/{co}` | same |
| Workable | `apply.workable.com/api/v1/widget/accounts/{co}` | same |
| inhire.app | `api.inhire.app/job-posts/public/pages` + one call per remote technical job | same |
| Gupy career pages | `{co}.gupy.io` list + `/jobs/{id}` page per remote technical job | same |
| Remotar | `api.remotar.com.br/jobs?search=` | employer link per posting |
| Jobicy | `jobicy.com/api/v2/remote-jobs?tag=golang` (`node.js` too with `languages: [.., node]`) | attribution |
| backend-br/vagas | GitHub Issues API, label `Go` (and `Node.js` with `node`) | token optional |
| Himalayas | `himalayas.app/jobs/api/search` | do not redistribute |
| RemoteOK | `remoteok.com/api` | attribution |
| We Work Remotely | RSS back-end category | attribution |
| Remotive | `remotive.com/api/remote-jobs?search=golang` | at most 4 calls/day |
| Gupy | no public API (old endpoint returns 404): the server-rendered search page (`__NEXT_DATA__`), plain GET | done: source and apply adapter |
| LinkedIn | guest API rate-limits (429): signed-in search in the jobpilot browser | done: Easy Apply or decoded external URL per card |

Every job is stored once, keyed by a canonical apply URL plus a hash of
company + title, so the same job seen on two boards is one row.

## Matching

- **Filter**: remote only (Brazil by default, `international: true` widens it),
  one of `languages` of settings.yaml present (Go by default, Node.js with
  `node`), level in `levels` (default mid and unspecified), never intern,
  staff or principal; with `english: basic`, no job written in English or
  asking for fluent or spoken English.
- **Score** (0-100): weighted keyword hits of the job against profile skills,
  where a skill used at work weighs more than a skill used in a project;
  required items weigh more than nice-to-have.
- **Gaps**: required items the profile lacks. They feed the study list in the
  report.

## Resume

One column, standard headings (Summary, Skills, Experience, Projects,
Education), dates as MM/YYYY next to each role, contact in the body (not in a
header or footer), no tables, no images, real text in the PDF. The lint step
extracts the PDF text and fails if the order or the contact line is lost.

Two outputs per job: PDF (headless Chrome) and DOCX (Gupy and some Brazilian
ATSs parse DOCX more reliably). The adapter uploads the format the platform
handles best.

## Applying

The engine drives Edge or Chrome (go-rod) on a private profile in
`$JOBPILOT_HOME/browser`, headed with its window off the screen (the
headless browser announces itself in the User-Agent and Indeed, Catho and
Glassdoor block it), with the browser's own User-Agent and no stealth tricks. `jobpilot browser import --from edge` copies the signed-in
sessions of the user's browser into it (the source browser must be closed),
and `jobpilot browser check` reports which boards are signed in. A board that
needs a manual sign-in gets one visible run (`--visible`); after that the
engine runs headless. One browser runs at a time (a lock file).

The guard (`settings.yaml`) caps applications per platform and day, keeps a
`live` switch per adapter (all off: dry run), paces keys, fields and
applications like a person, and pauses a platform for 72 hours when a page
shows a captcha, a checkpoint, a block or "unusual activity".

Adapters, in this order: Greenhouse, Lever, Ashby, Gupy, LinkedIn Easy Apply,
then the Brazilian and LatAm boards (Indeed, Glassdoor, Catho, InfoJobs,
Vagas.com, Programathor, GeekHunter, Trampos, Remotar, Revelo, BairesDev,
Wellfound), Workable, SmartRecruiters, Recruitee, Breezy, Teamtailor, Solides,
Pandapé and Kenoby-style hosted forms. A board that also lists jobs adds a
browser search source. A job whose apply button leads elsewhere is handed to the
adapter of the destination ATS. A form with no adapter falls back to a generic
filler that maps visible labels to answers; it runs in dry run until it proves
itself on that host. Done for hosts listed in `apply.Sites` (CloudWalk, Jobbol, inhire.app),
one platform each in `settings.yaml`, steps behind a "Next" button included.

Accounts: copying the user's browser profile no longer works (Edge binds its
cookie key to the app), so the engine signs in by itself with credentials kept
in the Windows Credential Manager (`jobpilot secret`, `jobpilot login`), and
reads e-mailed verification codes from Outlook web in the same browser.
A board without a session can have its account created by the engine with the
profile data; the verification email is read through the same browser session.
Each adapter maps the form fields to `answers.yaml` (name, contact, years of
Go, notice period, work authorization, salary). An unknown question goes to the
LLM with the profile facts only; if the answer is not grounded in a fact, the
application is parked as `needs_input` and listed in the report.

**Salary**: if the job shows a range, answer its midpoint, never below the
floor in `answers.yaml`; otherwise answer the default range for the contract
type (CLT or PJ).

## Phases

1. Sources, store, matching, `fetch`/`list`/`show`. Unit tests with recorded
   fixtures, CI.
2. Profile schema, tailoring with the fact validator, PDF render, ATS lint.
3. Browser engine, `browser import|check`, guard, question answerer,
   Greenhouse/Lever/Ashby adapters (dry run), `apply`.
4. Gupy and LinkedIn adapters (dry run), then live. Done: LinkedIn search
   source, Easy Apply adapter (dry run), external apply URLs handed to the
   ATS adapters, `questions.yaml` for unanswered questions, and a minimal
   `run` (fetch, rescore, tailor and apply the top N above `min_score`).
   Gupy: search source and apply adapter done. The Gupy e-mail sign-in shows
   a Cloudflare Turnstile, so jobpilot signs in through "Entrar com LinkedIn"
   (`login.SSO`: the provider's password only on the provider's page, the
   consent only for the site's domain), once per apply since the Gupy session
   ends with the browser. The adapter walks the saved pages ("Dados
   adicionais", the company's questions, the "Apresente-se!" dialog) and
   submits with "Finalizar candidatura"; dry run stops before the questions
   are saved (their answers cannot be edited later).
5. `run` on a schedule and the daily report. Done: `jobpilot report` (the
   day's applications, blocked jobs, pauses, study gaps and totals, in
   English or Portuguese), `jobpilot schedule install|remove|status` (a
   Task Scheduler task at 09:30 and 15:30, only while logged on, with no
   window), a lock so two runs never overlap and a daily run log. Also an
   inhire.app adapter (list pickers built from divs, masked inputs).
6. Live applications and their fixes. Done: Greenhouse e-mail codes read
   from the whole page, Portuguese confirmations, character limits
   (`maxlength` and counters), the first custom answer that fits the field,
   sign-in through a provider's button (Gupy via LinkedIn).
7. Gupy apply adapter, live (see phase 4), short answers for the yes / no
   questions Gupy asks in text boxes, "have you worked at <this company>?"
   from the profile's experience, and `jobpilot skip <id> --reason` for
   jobs the owner decided are not a fit.
8. More platforms. Done: Programathor signed in with LinkedIn (retry when
   its OAuth callback fails), board links resolved in the browser when the
   board refuses HTTP, inhire.app career pages in the employer finder,
   Sólides prepared up to the review page for the owner to send.
   Blocked on the owner: Indeed search, Himalayas and Glassdoor show a
   Cloudflare checkbox to the jobpilot browser; Catho has no LinkedIn
   button and refused the stored password; GeekHunter has no LinkedIn
   button and a Turnstile on its form. The browser stays without stealth
   (see Principles), so these need a person or a decision.
9. More applications from sources that need no one. Done: inhire.app and
   Gupy career pages as full sources (only remote jobs with a technical
   title are opened), Remotar and Jobicy, a LinkedIn pass with the Easy
   Apply filter so broad queries can run, and titles reserved for people
   with disabilities rejected by the matcher. Checked and left out:
   Working Nomads (tiny feed), Arbeitnow (European on-site jobs), Trampos
   (ignores the search), devjobsscanner (429 and a challenge), Vagas.com
   and Coodesh (no job list in plain HTML), Wellfound (needs an account).
10. Faster search, second steps. Done: the inhire.app questionnaire that
   follows "Continuar inscrição" (an iframe, one question per screen,
   sent with the application), the remote option of a work format
   question, and a narrower LinkedIn search. The signed-in LinkedIn job
   search is an AI search that ignores AND / OR / NOT ("golang AND
   <nonsense>" still returns results), so boolean queries cannot replace
   several plain ones; the generic queries (backend, software engineer)
   were dropped instead, since what they added did not fit the profile.
11. Why applications died before the submit, and a faster run. Done: the
   daily cap counts only attempts that worked on the form; Greenhouse
   careers pages without an iframe go to the hosted form; a posting gone
   from the Greenhouse or Ashby public API (checked before the browser
   opens) or an inhire.app "link is not valid" page is skipped for good;
   the inhire.app diversity tab; Easy Apply radios without a role; an
   Ashby location search that falls back to the country. The run tailors
   the next jobs while one is applied to (`run.tailor_workers`), pauses
   between applications only on one account (LinkedIn, Gupy) or one
   company's board, waits `render_timeout_s` for a form, and applies to
   one job per company (`run.per_company`), the Go one first.
