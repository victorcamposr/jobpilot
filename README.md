# jobpilot

A personal job-search pipeline in Go. It finds remote Go jobs on public job boards and applicant tracking systems,
filters and scores them against a profile of verified facts, tells you which skills the jobs ask for that you
do not have yet, renders a resume tailored to each job from those facts only, applies through a real browser, and
runs on a schedule with a daily report (see [docs/PLAN.md](docs/PLAN.md)).

**Status: phase 5 of 5.** Sources, matching, resume tailoring, applying (Greenhouse, Lever, Ashby, Gupy, LinkedIn Easy
Apply and a few careers pages of their own), the scheduled run and the daily report work. Gupy is signed in through
its "sign in with LinkedIn" button (its own e-mail form shows a Cloudflare Turnstile only a person solves).

## Principles

1. **Truth only.** Everything jobpilot says about you comes from `profile.yaml`, a list of facts with ids. The
   tailoring step may select, reorder and rephrase facts, never add a claim: a validator checks every generated
   sentence against the facts it cites. Skills you are still learning are marked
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
jobpilot show 42          # verdict, language evidence, score breakdown, gaps, description
jobpilot gaps             # skills the matched jobs ask for that your profile lacks
jobpilot rescore          # after editing profile.yaml
jobpilot tailor 42        # First-Last-CV-company.{html,pdf,docx} and report.md in out/42/
jobpilot tailor --top 3   # the three best jobs not applied to yet
```

`GITHUB_TOKEN` (optional) raises the GitHub API limit for the backend-br source.

## Sources

| Source | Endpoint | Notes |
|---|---|---|
| Greenhouse | `boards-api.greenhouse.io/v1/boards/{co}/jobs?content=true` | companies from `companies.yaml` |
| Lever | `api.lever.co/v0/postings/{co}?mode=json` | companies from `companies.yaml` |
| Ashby | `api.ashbyhq.com/posting-api/job-board/{co}?includeCompensation=true` | companies from `companies.yaml` |
| Workable | `apply.workable.com/api/v1/widget/accounts/{co}?details=true` | throttles clients that ask for missing accounts |
| inhire.app | `api.inhire.app/job-posts/public/pages` (header `X-Tenant: {co}`), then one call per job for its description | tenants from `companies.yaml`; only remote jobs with a technical title |
| Gupy career pages | `{co}.gupy.io` (server-rendered list), then `{co}.gupy.io/jobs/{id}` | pages from `companies.yaml`; only remote jobs with a technical title |
| backend-br/vagas | GitHub Issues API, open issues labeled `Go` (and `Node.js` when `languages` has `node`) | labels give modality, contract and level |
| Himalayas | `himalayas.app/jobs/api/search?q=golang` | do not redistribute the listings |
| RemoteOK | `remoteok.com/api?tag=golang` | link back to the posting |
| We Work Remotely | back-end programming RSS feed | link back to the posting |
| Remotive | `remotive.com/api/remote-jobs?search=golang` | at most four calls a day, enforced from the call log |
| Gupy | `portal.gupy.io/job-search/term=<term>&workplaceTypes[]=remote` (server-rendered page) | terms in `gupy.terms` of `settings.yaml` (default: Go terms, plus Node.js terms when `languages` has `node`); first page per term |
| Remotar | `api.remotar.com.br/jobs?search=golang` (and `nodejs`, `node.js` with `node`) | Brazilian remote board; the apply link is the employer's page |
| Jobicy | `jobicy.com/api/v2/remote-jobs?tag=golang` (and `node.js` with `node`) | link back to the posting |
| LinkedIn | signed-in search in the jobpilot browser (`jobs/search`, remote, Brazil then Latin America, last week) | queries and pages in `settings.yaml` |

Gupy has no usable public API, but its search page carries the result list in its `__NEXT_DATA__` script, so a plain
GET reads it (no browser, no sign-in); the apply link is the job page, `https://<company>.gupy.io/jobs/<id>`. A
company's own Gupy page (`<company>.gupy.io`) and inhire.app page list every open job the same way, without a sign-in;
their lists carry titles only, so those sources open just the remote jobs with a technical title (English, Portuguese
or Spanish) for the description. Most Brazilian employers post there rather than on Greenhouse or Lever. Remotar links
every posting to the employer's page; a Gupy share link becomes the `/jobs/<id>` page. When a
job board that links only to its own page (Himalayas, We Work Remotely, RemoteOK, Remotive, Jobicy) and another source list the
same job, the stored apply link becomes the employer's form. Before applying to a job that still has only the board's
link, `apply` reads the board page for a link to a Greenhouse, Lever, Ashby, Gupy or Workable job and, when there is
none, asks the public Greenhouse, Lever, Ashby and inhire.app boards named after the company for a job with exactly the
same title; the employer page found replaces the board link. A board that refuses plain HTTP (Himalayas answers 403) is
then opened in the jobpilot browser, which reads its apply button; a human check there pauses the board like any other
platform. `run` does the same before it picks jobs, so a board job with an employer page is not skipped.

**LinkedIn** runs in the jobpilot browser, signed in (`jobpilot login linkedin` once). For each query of the
`linkedin:` block of `settings.yaml` it opens the remote, Brazil, last-week search, scrolls the list and opens every
card it has not stored yet, 3 to 8 seconds apart, at most `max_pages` pages of 25. With `easy_apply_pass: true` it
searches every query and place again with the Easy Apply filter (`f_AL=true`), which LinkedIn ranks differently, reading
`easy_apply_pages` pages (default 1) of the queries in `easy_apply_queries` (default: all); `fetch` prints the total time of the search. The signed-in search is an AI
search: it ignores `AND` / `OR` / `NOT`, so one boolean query cannot stand in for several, and near-duplicate queries
("golang developer", "go engineer") mostly return cards already stored. Broad queries ("backend", "software engineer")
cost the most time and bring mostly postings the matcher drops; keep a few specific ones. It keeps the title, company, place,
workplace type, posted date, applicant count and the apply channel: Easy Apply, or the company's own apply URL (read
from the button's redirect link, never clicked). Each posting keeps the search that found it, and `fetch`
prints, per query, the cards of this run and what the query has given so far: postings read, passing the filter, passing
with at least `run.min_score`, applied to. Drop the queries that read a lot and give nothing. It also prints the Easy
Apply and external split and the external hosts with the adapter that will take them. A checkpoint, captcha or "unusual activity" page stops
the search and pauses LinkedIn. `--no-browser` skips it.

`sources_off` in `settings.yaml` leaves sources out of `fetch` and `run`; `fetch --source <name>` still runs one.
Greenhouse boards list every opening of a company, so only their remote jobs are stored.

The same job seen twice is stored once: the key is the canonical apply URL (no tracking parameters, no `/apply`),
and a hash of the normalized company and title merges the same opening posted on two boards.

## Matching

- **Filter.** Remote only. Brazil-friendly unless `international: true` in `answers.yaml`: Brazil, Latin America as
  a whole, "anywhere" and companies from `companies.yaml` pass; a location limited to other countries (one Latin
  American country such as Mexico or Chile included, in the location or the title), or a description
  that says "US only" or asks for US work authorization, fails. One of the `languages` of `settings.yaml` (`go`,
  `node`; default `[go]`) must be asked for, else the reason is "no Go" (or "no Go or Node.js"): in
  the title, a tag, the requirements or a sentence about the work. Named only as a nice-to-have or in passing, the
  reason is "no Go in the requirements". Go: "Golang", or a
  capitalized "Go" next to tech words, after "with" or "em", or on a skills list; "Go-to-market" and "go above and
  beyond" do not count. Node.js: "Node.js", "NodeJS", "Node JS" or "NestJS", or a capitalized "Node" next to
  JavaScript or back-end words, after "with" or "em", or on a skills list; a "Node" near "cluster", "Kubernetes",
  "pool" or "graph" does not count. The level must be one of `levels` in `settings.yaml` (default `[mid, unspecified]`; add `senior` or
  `junior` to widen it, or `senior_without_years` for the senior jobs whose description asks for no more than two years of
  experience and no days at the office; a description under 500 characters or cut with "..." does not count), read from the title ("Pleno", "PL", "Mid-level", "Software Engineer II"; "Sênior", "Sr", "III";
  "Júnior", "Jr", "I"), else from the level tags; a job that says nothing is `unspecified`. Internships, staff,
  principal, lead and manager roles always fail. So does a title that reserves the opening for people with
  disabilities ("PcD", "Pessoas com Deficiência"); edit `reservedRe` in `internal/match/filter.go` if that is you.
  Paid tasks and AI-training gigs ("Coding Expert, AI Trainer", "Expert | $25/hr") fail too (`gigRe`, same file).
- **English.** With `english: basic` in `settings.yaml` (default `any`: no filter) a job fails with "asks for
  English" when a foreign company wrote its description in English (70% or more of its common function words are English; the
  title is not read, since many Brazilian jobs have an English title; the companies of `companies.yaml` and of
  `local_companies` in `settings.yaml` are Brazilian or Latin American, often interview in the local language and are
  spared this check only) or when, outside a nice-to-have, it asks for
  fluent, advanced, intermediate or spoken English: "inglês avançado", "fluência em inglês", "conversação em
  inglês", "inglês (B2)", "advanced English", "fluent in English", "English (C1)". "Inglês técnico", English for
  reading documentation and "inglês é um diferencial" pass. `show` notes the sentence that failed it. The patterns
  are `englishAskRe` and its neighbors in `internal/match/filter.go`.
- **Score (0-100).** Each technology the job names counts by where it appears (title and requirements 1.0, tags
  0.8, other text 0.6, nice-to-have 0.4) and earns credit by how you used it (work 1.0, project 0.7, studying
  0.25). Sections are found by their headings in Portuguese, English and Spanish. The score is the weighted share
  of the job's technologies you cover, damped when the job names few of them: one or two recognized terms top out
  at 63 and 70, six or more count in full. Then the title aims it: a job that names your language there goes 35% of
  the way to 100; one of another trade (SAP, ADVPL, SRE, QA, security, architecture, front-end without back-end) keeps
  45%, below the default cut; one that names another main language ("Java Developer") keeps 75%. The lists are in
  `internal/match/target.go`; edit them if one of those trades is yours.
- **Gaps.** Technologies from a curated dictionary ([techdict.go](internal/match/techdict.go)) that the job names
  and your profile lacks. `jobpilot gaps` counts them over all matched jobs: a study list.

## Resume

`jobpilot tailor` ranks your facts by the weight of the job's technologies they cover and builds a one-page resume
in the job's language (`--lang pt|en` to force it). Each bullet keeps the ids of the facts it came from. Everything
below stays inside what the profile supports:

- **Headline** is your profile's `headline` (`headline_en` on an English resume), plus at most one technology
  the job asks for that you used at work and that a fact lists in its `skills`, when the headline does not name it
  yet, an acronym alone ("AWS", the long form stays in the skills section). A project or `studying` skill, or a
  concept (a skill with a label, "Logs e métricas"), never reaches it: the title is yours, not the job's keyword
  list. When the resume is in a language your headline is not in and there is no `headline_en`, it is built from
  the job: back-end, the language the job asks for spelled the job's way (Go, Node.js, or both: "Back-end
  Developer (Go and Node.js)") and the level of your current title, nothing above it. The LLM does not write it.
- **Pinned facts.** A fact with `pin: true` in `profile.yaml` is on every resume, whatever technologies the job
  names: use it for impact that carries no skill ("Merged 40 cron jobs into 6 keeping the same throughput").
  It takes its role's bullet budget first (all pinned facts stay, even past the budget), keeps its place in the
  relevance order, still goes through the validator, and is the last bullet the one-page fit cuts. A pinned project
  fact is kept whenever its project is shown.
- **Summary** opens with a noun phrase of your function as the headline words it, the languages the job leads
  with and the main required terms you cover, split between professional experience and personal projects
  ("Desenvolvedor back-end em Golang, com experiência profissional em logs e métricas; em projetos próprios,
  Kubernetes."), then your achievement, then your most relevant summary facts. The achievement is the first
  pinned fact with a digit of the most recent role (or of the next one when that role has none); the LLM rephrases it
  like any other sentence and the validator checks its numbers against the fact. When no sentence restates it with
  its number, one more request asks for that sentence alone; when that fails too, the fact's own text goes in
  (without a leading "I"), or stays out of the summary (only its bullet) when a first-person pronoun remains. The
  summary speaks like the bullets: no verb in the third person ("Consolidou", "Atua", "Builds"), and a sentence
  that needs a verb uses the first person as facts are written ("Consolidei"), with no pronoun. The validator
  refuses a model sentence that breaks this, a summary that opens with a verb gets the function sentence first,
  and the lint flags both. It stays within 70 words: past that, sentences go from the end, never the opening one nor the
  achievement. The summary names only that one pinned fact with a number: a sentence
  that repeats a number of another pinned fact is refused. A summary sentence that repeats a bullet (60% of its words
  in one bullet) is dropped, except the achievement, which keeps its bullet too. Every bullet opens with a capital
  and ends with a period. Bullets open with an action verb, in Portuguese in the first person as facts are written
  ("Consolidei"); a model bullet that opens with the noun made from it ("Consolidação de") is refused.
- **Skills**, one line per category, the job's skills first in the order the job names them, written the way the
  job writes them when that spelling is one of your skill's names ("Golang", "RESTful"), acronyms spelled out once
  ("Amazon Web Services (AWS)"); then the rest of your work and project skills, work first and the ones more facts
  list first. A skill is listed only while a printed bullet (of the experience or of a shown project) restates a
  fact that lists or names it, counted again after the one-page fit cuts bullets or projects. A line never lists a
  lone skill: it takes the category's other work and project skills from the profile up to two, or, when the
  category has no other, lone lines fuse into one "Outros" ("Other") line (a single one joins the line before it). `studying` skills the job asks for (the
  first five, in job order) are listed at the end of their category's line with no label, so an ATS finds the word;
  they never reach the headline, the summary or a bullet (the validator refuses them there and the lint flags them),
  report.md lists them as studying with no bullet behind them, and the ATS lint never counts them as covered. Recruiters' boolean
  search in Greenhouse or Lever is literal, so Go reads "Go (Golang)", or "Golang (Go)" when the job writes Golang,
  and Node.js reads "Node.js (NodeJS)" when the job writes NodeJS; the headline and the bullets keep one spelling.
- **Language.** A skill may carry `label_pt` and `label_en` (they also count as aliases): a concept reads in the
  resume's language ("Mensageria", "Message queues"), followed by the job's own word in parentheses when that is
  another word ("Arquitetura orientada a eventos (event-driven)"); technology names stay as they are. `course_en`,
  `status_en`, a language's `name_en` and `level_en`, a role's `title_en` and a project's `name_en` are used on English resumes. Every
  list item opens with a capital.
- **Experience and projects**: every role with its best facts, plus the projects that match, plus one fact for each
  required term the chosen facts would otherwise miss. Projects that use the language the job leads with come first,
  then the ones whose facts and stack name more of the job's terms (each term once); profile order breaks ties.
- **Headings** are the standard ones: Resumo Profissional, Competências Técnicas, Experiência Profissional, Projetos,
  Formação Acadêmica, Idiomas; Professional Summary, Technical Skills, Professional Experience, Projects, Education,
  Languages.

- **LLM mode (default).** The selected facts, your skills and the job text (nothing else) go to the
  [Claude Code CLI](https://docs.anthropic.com/en/docs/claude-code) in print mode, with no tools and your existing
  login; jobpilot reads no API key. The model rephrases and translates the facts to echo the job's wording and
  answers JSON with the fact ids of every sentence. When the bullets name less than 90% of the required terms your
  facts back, a second pass asks for the missing ones and the better pass is kept. Model and timeout live in
  `settings.yaml` ([example](examples/settings.yaml)); `--model` overrides them.
- **Deterministic mode (`--no-llm`).** Original fact texts, selected and reordered; nothing is translated.
- **Validator.** A generated sentence is refused, and its facts fall back to their original text, when it cites no
  valid fact or a fact of another role, names a technology or a number its facts do not have (spelling included:
  a fact about Kubernetes does not back "EKS"), uses a seniority or
  credential word they do not back (senior, lead, specialist, certified, expert), claims a `studying` skill in
  the summary or a bullet, or restates a project fact in the summary without saying it was a personal project. `report.md` lists every refusal.
- **Outputs.** `First-Last-CV-company` as HTML (one column, MM/YYYY dates next to each role, contact in the body as
  plain text, no tables, icons or images), PDF printed by headless Chrome or Edge (`JOBPILOT_BROWSER` to pick one)
  with your name as Title and Author metadata, and a plain DOCX for the ATSs that parse Word better. Typographic
  characters (dashes, curly quotes, ligatures, bullet glyphs) become plain ones. When the PDF spills past one page,
  the command takes one skills line at a time off the least relevant categories (never a skill the job names),
  then bullets (older roles and the second project before the current role), and prints again. The bullet cut first is the one whose job terms other printed bullets still cover,
  so a bullet that alone backs a term the job asks for (tests, code review) outlives one that repeats Go.
- **ATS lint.** The PDF text (read back with [ledongthuc/pdf](https://github.com/ledongthuc/pdf)) and the DOCX text
  must contain your name, email, every heading in order, every title with its dates, and fit in two pages. A failed
  lint fails the command and leaves the job's status alone; a passing one marks it `tailored`.
- **ATS self-score.** `report.md` gives the share of the job's required terms you cover that the Skills section and
  the bullets name, the ones still missing, the gaps (required terms you lack, never inserted) and every validator
  refusal.

## Applying

Requires Microsoft Edge or Google Chrome. jobpilot runs the real browser on its own profile in
`$JOBPILOT_HOME/browser`, with its window placed off the screen: nothing shows up on the desktop, every page opens in
its own inactive window (so it never takes the keyboard focus), and the sites see the same browser a person would use.
Add `--visible` to any browser command to watch it, or `--headless` to run headless (Indeed, Catho and Glassdoor block
the headless browser).

```sh
cp examples/settings.yaml ~/.jobpilot/     # caps, live switches, pacing, default resume
jobpilot secret set linkedin --user you@example.com   # password from stdin, kept in the Windows Credential Manager
jobpilot login --all                       # sign the jobpilot browser in (Outlook first, for e-mail codes)
jobpilot browser check                     # which boards the jobpilot browser is signed in to
jobpilot apply 42 --dry-run                # fill the form, screenshot it, never submit
```

**Signing in.** Copying the sessions of your own Edge does not work any more (Edge encrypts its cookies with a key bound
to the Edge app, so a copied profile is signed out), so jobpilot signs in by itself. `jobpilot secret set <site> --user
<login>` stores a sign-in in the Windows Credential Manager under `jobpilot/<site>` (the password is read from stdin and
never printed; `secret list` shows sites and users only). On other systems, or in CI, set `JOBPILOT_SECRET_<SITE>_USER`
and `JOBPILOT_SECRET_<SITE>_PASS`. `jobpilot login <site>` or `--all` fills the user and the password with human
pacing, answers "stay signed in", and when a site e-mails a verification code it reads the code from Outlook web in the
same browser (so sign in to `outlook` first). A captcha, a "verify you are human" page, an SMS code or an app approval
stops that site with `needs_owner`, a screenshot in `out/login/` and a pause; solve it once with `--visible` and run
`jobpilot unpause <site>`. A password is typed once: a refused one is reported (`bad_credentials`, `no_account`) and
not retried. A site with a "sign in with <provider>" button (Gupy and Programathor, with LinkedIn) is signed in through it: the site's
own form is never filled, the provider's password (its own stored sign-in) is typed only on the provider's page when
it asks for it again, and the consent page is accepted only for the site's own domain. When the site says the provider
sign-in failed on its side ("Invalid credentials" from its OAuth callback), the button is tried again, twice at most. When
the provider accepts the password, shows the consent and then loses the request, the sign-in starts again from the site
once, typing the provider's password a second and last time. Passkey requests fail inside the browser (no Windows Hello dialog on your screen).

`apply` picks the adapter from the apply URL (Greenhouse, Lever, Ashby, Gupy, LinkedIn Easy Apply, and a few careers pages of
their own listed in `apply.Sites`: CloudWalk, Jobbol, and every company page on inhire.app; a careers page with `?gh_jid=` or
`?ashby_jid=` is followed to the embedded board; a `?gh_jid=` page that draws its own form or has no iframe falls back
to the form Greenhouse hosts for that job), uploads `out/<id>/resume.pdf` or
`resume.docx` when they exist (else `resume_default_pdf` from `settings.yaml`), and answers each question from
`profile.yaml` and `answers.yaml`. It prints what it filled (documents, contacts, pay and personal traits show as
`[masked, n chars]`, so a saved log holds none of them; the real values stay in the local store), what it left empty on
purpose and what it could not answer; the screenshot goes to `out/<id>/apply-<adapter>.png`. A job with a required question it cannot answer is
marked `needs_input`: add the answer to `custom` in `answers.yaml` and run it again.

Some boards ask, after submit, for a code they e-mail to you (Greenhouse's 8-character security code, or any "enter
the verification code we sent to your e-mail" page). `apply` reads it from Outlook web in the same browser, types it and
submits again. When Outlook is not signed in or the code does not come, the job is marked `needs_owner` with the note
(`email code: outlook not logged in`) and a screenshot `out/<id>/apply-<adapter>-email-code.png`; the run moves on.

Some questions are answered by policy: required consents (privacy notice, LGPD data processing, interview recording,
terms) are accepted; marketing opt-ins (talent pool, future jobs, newsletters) stay unchecked; self-identification
questions (gender, race, disability, LGBTQIA+, veteran) get "prefer not to say" when the form offers it and stay empty
when optional (a `custom` answer, such as a PcD answer, wins). Open text questions ("why do you want to join", "tell us
about yourself", a cover letter box) go to the LLM with only the profile facts and the job text: at most 120 words,
first person, in the question's language, and the resume fact validator must accept it (no technology, number or
seniority word the cited facts do not back). Motivation questions ("why do you want to join us?", "qual motivo te fez
querer se juntar ao time?") get at most 90 words about the company's product or domain from the job text, tied to your
work only through cited facts; one may cite no fact, and then it may name no technology, number or seniority at all.
When the motivation question has fixed options, the LLM picks up to three that fit the job and your facts, never one
that claims something about you (knowing people there, a referral). A refused answer leaves the question for you;
`--no-llm` skips the LLM.
CPF comes from `cpf` in `answers.yaml` and the phone from `phone` in `profile.yaml`. "Do you have experience with/as X?" and "years
of experience with/as X" answer from the profile skills: years count the work months whose facts cite the skill,
rounded to the nearest year (six months make one), projects never count, and `years_go` / `years_backend` in
`answers.yaml` are the answer for Go and for back-end or software work in general; when X is not a skill and no word of it appears anywhere in
the profile, the answer is "No" / 0 (a role counts only when every word of it is in the profile, a developer title
backing "software engineer"); when the profile may back it, or X is a work context ("startup environment"), the
question goes on to the LLM. "Can you work as a contractor and issue invoices?" follows the `pj` contract of
`answers.yaml`. Hosted forms also save the filled form as `out/<id>/apply-<adapter>.html`.

**LinkedIn.** A LinkedIn job with Easy Apply goes to the `linkedin` adapter; one whose button leads to the company's
site is applied to on that site by the Greenhouse, Lever or Ashby adapter, and any other host is `needs_adapter`. A
short apply link (grnh.se, lnkd.in, bit.ly) is resolved first by reading its redirect, without opening the target,
and the job keeps the real URL. The Easy Apply adapter walks the dialog step by step: the profile e-mail (or the
account's one when the profile's is not on the list), the +55 country code and the phone without it; the city typed
into the place search and picked from its suggestions; the job's resume (live, the tailored PDF is uploaded, or picked
when LinkedIn already has a file with that name; a dry run uploads nothing and selects the newest resume jobpilot made,
or the default one, since every upload stays in the account's list); then every question with the same rules as the
other forms. A required upload box other than the resume, or a salary asked in a currency `answers.yaml` does not use,
is left for you. It unchecks "follow the company", saves `out/<id>/apply-linkedin-stepN.png` (and the dialog's HTML)
for each step and stops at the submit button in dry run. After submit it waits for LinkedIn's confirmation (the
"application sent" dialog, the "Application status" card or the "Applied" button) and records the job as applied. A
cancelled dialog is discarded, never saved as a draft; a job applied to before is marked applied without opening the
dialog.

**Gupy.** A `<company>.gupy.io/jobs/<id>` job goes to the `gupy` adapter. Gupy's session cookie ends with the
browser, so each apply signs in first (through LinkedIn, as `jobpilot login gupy`), then opens
`/candidates/jobs/<id>/apply` and walks the pages: "continue your application", "Dados adicionais" (referral and
current-employee radios), the company's questions and the "Apresente-se!" dialog, where the optional cover note is
skipped and "Finalizar candidatura" is the submit. Every company question is a text box, so a yes / no question there
gets the short answer ("Não", "Sim") before any free-text rule, and "have you worked at <this company>?" is yes only
when a company of your experience is named in it. Gupy keeps each saved page, so a run that stops continues where it
stopped. The news prompt, the cookie banner and the "update your data" dialog are closed ("Me lembrar depois"; the
account's e-mail and phone are never touched). A dry run stops before saving the company's questions (Gupy says their
answers cannot be edited later) or before the final button; a test page is `needs_owner`. The confirmation is
"Candidatura finalizada!", saved as `out/<id>/apply-gupy-submitted.png`. Gupy sends the resume of the Gupy profile:
there is no upload on the way.

**Sólides.** A `<company>.vagas.solides.com.br/vaga/<id>` job goes to the `solides` adapter, which prepares and never
sends. Sólides keeps one resume for every company and checks it against each job: the adapter signs in through LinkedIn
(`jobpilot login solides`; it needs only the stored `linkedin` sign-in), reads the required fields the site says are
empty, takes a picture of the review page and marks the job `needs_owner` with the link to send it by hand and what the
posting asks beyond the resume (a language level, elimination questions). It saves nothing on the site, live or not, and
does not click the posting's apply button, which on some postings alone sends an application.

A salary question gets the middle of the range the posting gives (never below `floor`), else your default range for the
contract. `salary.junior` in `answers.yaml` (optional) holds other ranges for jobs open to juniors, by title, by tag or
by a "Senioridade: Júnior" line. A question that asks for an hourly rate gets the monthly amount over 168 hours, from the
PJ range unless the job or the question says CLT.

A text box with a `maxlength` (or a "0/20" counter under it) takes no answer longer than that: a salary range becomes
a single number, a longer custom answer is skipped for the next one that fits. When several `custom` entries match a
question, the first whose answer fits the field (one of its options, its length) wins.

List pickers built from divs (inhire.app's country and city) are opened, searched and picked in order, since the
city list appears only once the country is chosen. inhire.app's "2. Diversidade" tab gets the same treatment on each
step: its checkbox group ("Você pertence a um dos grupos abaixo?") and its list pickers (PcD, gender, race) are answered
from `answers.yaml` (`pcd`) or with the "Prefiro não responder" option, never with a guess. A phone input that keeps the country code (`+55`) gets the number
without it, and a field that formats what you type (a phone mask, a money mask showing `R$ 9.000,00`) counts as filled
when it holds the same digits. A form whose submit button stays disabled after filling is `needs_input`. A location search box that finds nothing for
the city (Ashby's Location lists countries) is given the city with the country, then the country alone, and takes only
a result that is that place.

Some inhire.app jobs add a questionnaire: "Continuar inscrição" then opens the questions in an iframe (one per
screen, after "Iniciar"), and the answers are sent when the last one is confirmed. That click already registers the
application (the company e-mails a confirmation for each one), so a dry run stops before it and never sees the questions.
The adapter asks the public API whether the job has a questionnaire and, live only, walks it through the same answer rules. The questions screen goes to `out/<id>/apply-inhire-questions.png`.
A work format question ("formato de trabalho") gets its remote option; the current salary is never guessed from the
expectation.

**Unanswered questions** land in `$JOBPILOT_HOME/questions.yaml` with a ready `match` regex and the jobs that asked
them: write the answer, move the entry to `custom` in `answers.yaml`, and the next run uses it. Each run drops the
questions of jobs that no longer wait for an answer.

**`jobpilot run`** fetches every source (or `--source linkedin`), rescores, takes the `top` best jobs scoring at least
`min_score` (the `run:` block of `settings.yaml`, 3 and 45 by default) that were not applied to, tailors each and
applies, and prints a table with the job, score, channel, result and screenshot. `--dry-run`
forces dry run everywhere, `--plan` prints that table and stops before the first form, `--no-fetch` uses the stored
jobs, and the daily caps and pauses hold as for `apply`.
The applications go one by one in score order while `tailor_workers` (3 by default) tailor the next jobs, at most
that many ahead, so the LLM call of the next resume runs during the current form.
A resume already in `out/<id>/` is reused, unless `profile.yaml` changed after it was made: then it is tailored again,
and if that fails the default resume goes instead of the old one.
Applying to many jobs of one company looks bad, so `run` applies to `per_company` jobs of a company (1 by default, 0
for no limit): a company already applied to gets no other, and among its pending jobs the one with Go in the title
stays, else the best score. The others wait: each run decides again, so when that job closes, fails the filter or is
given up, the next one takes its place.
Company names compare lowercased, letters and digits only, `&` read as "and" and the legal suffix dropped ("PO&K" is
"Poandk"); on a job board that posts for many employers under its own name (Jobgether, Jobbol) only the same title counts
as the same employer.
A job you decided is not a fit (a role you have no time in, a work authorization you lack) is marked with
`jobpilot skip <id> --reason "..."`: `run` never tries a skipped job again, and the reason stays in its note.
A posting that is gone is skipped the same way, with the note `not a fit: closed posting`: Greenhouse and Ashby
postings are checked on the board's public API (`boards-api.greenhouse.io`, Ashby's `posting-api/job-board`) before
the browser opens and again when the form does not render, an inhire.app page by its own "link is not valid" page.
A job whose last `max_failures` live attempts (3 by default, 0 for no limit) failed the same way gets the status
`failed` with that reason and leaves the runs, so it takes no other job's turn; `jobpilot apply <id>` still tries it.
A loaded page has `render_timeout_s` (15 by default) to show its form; the run prints how long each one took.

An adapter submits only when `live.<adapter>` is true in `settings.yaml` and `--dry-run` is not given. The daily
cap of a platform counts the live attempts that worked on its form: a submission, or a run that filled fields and
then stopped (a question without an answer). Dry runs, pages where the form never rendered and postings without a
form do not count. A captcha, checkpoint, block page or login wall pauses the platform for `pause_hours`.
`pacing.between_applications_s` spaces two applications on one account (LinkedIn, Gupy) or on one company's board;
the careers sites of two companies never see each other, so the next one starts at once (`--no-wait` skips every pause).

`jobpilot run` takes `run.lock` in the data dir (a second run started while one is going on stops with an error) and
appends everything it prints to `logs/run-YYYY-MM-DD.log`.

## Company replies

```sh
jobpilot inbox             # the last 3 days
jobpilot inbox --days 7 --visible
```

reads Outlook web in the jobpilot browser (signed in with `jobpilot login outlook`): the inbox (both tabs when the
Focused inbox is on) and junk. Messages that look like a reply about an application (a hiring platform sender, a
company you applied to, or an application word in the subject; job alerts are left out) are opened, linked to the
application by the sender's domain or name, the subject and the job title, and classified as a confirmation, a
rejection or a next step (form, test, schedule, document, other). Regular expressions in Portuguese and English decide
first; the LLM sees only the subject and text of the messages they cannot decide (`--no-llm` turns it off). A rule
reads a next step only with a hiring context in the e-mail (an application, a selection process, a recruiter, a next
step of a process, the job title, a hiring platform as sender or link, a test tool); without it, a call or a meeting
offered by the company's marketing is `other`. In a newsletter (an unsubscribe link, a mailing subdomain such as
`mail.`), "job", "role" or "interview" alone are not enough.

- a rejection keeps the application `applied`, with a "rejected by email" note;
- a next step moves it to `needs_owner`, with what is asked, the link and the deadline in the note;
- a confirmation settles an attempt whose outcome was unknown (`needs_owner` or `failed`) as `applied`.

Each message is stored once (table `inbox_messages`), and one that turns out to be about no application is remembered by
key only (`inbox_seen`), so a second run opens nothing, asks the LLM nothing and changes nothing. An interview tool that
writes for a company is linked by the job title in its subject; an e-mail stored without an application is linked by a
later run once there is one. `--alert` prints one line per test, interview or deadline that just arrived and exits with
status 3 when there is none, so a scheduler can wake somebody only for those.

The run writes
`out/inbox-YYYY-MM-DD.md` (next steps first, then rejections and confirmations, with the count per kind) and the daily
report quotes it. It never answers an e-mail, and without `--act` it opens no link. Opening a message in Outlook marks
it read, so an unread message is marked unread again right after; the report says how many could not be.

### Acting on them

```sh
jobpilot inbox --act    # what the scheduled run does
```

Every new next step gets an action, decided by rules on the subject, the text and the link hosts (Portuguese, English
and Spanish; the LLM plays no part, so the same e-mail always gets the same action):

| Action | When | What happens |
|---|---|---|
| `confirm` | "confirme seu e-mail", "verify your email", "ative sua conta", "confirma tu correo", "confirm your application", with a link that says it confirms, on a known hiring platform (Gupy, Greenhouse, Lever, Ashby, InHire, Workable, ...) or, for an e-mail linked to an application, on the sender's own domain | with `--act`, the link opens in the jobpilot browser, off the screen (`--act` refuses `--visible`); a screenshot goes to `out/inbox-actions/`, the result to the e-mail's row and an `inbox_action` event to the job |
| `owner` | interviews (an AI or video interview included), tests (technical, culture or personality, logic), forms asking for information, salary questions, calls, documents, a confirmation link on an unknown site (a click tracker, another domain), and any next step no other rule decides | the link is never opened (some AI interviews start when it is); the job moves to `needs_owner` and the report lists it first |
| `ignore` | gigs and hourly or AI-training offers (the same signals as the gig filter of the matcher), newsletters, and generic "complete your profile" nudges that name no job, carry no deadline and link to no test or scheduling tool | listed in one line of the report with the reason; the application keeps its status |

On a confirmation page jobpilot types nothing and clicks at most one button: the only button of a page with no field
to fill, when it says confirm or verify. A page that then shows a form, a sign-in, a challenge, an expired link or a
confirm button among others goes back to you with the screenshot. Each link is opened once (five per run at most), and a
password reset or a sign-in code is never treated as a confirmation.

## Daily report

```sh
jobpilot report                    # today
jobpilot report --date 2026-12-07  # another day
```

writes `out/report-YYYY-MM-DD.md` in the data dir:

- **Needs you** first, from the e-mails read or acted on that day: one line per `owner` item (company, job, what is
  asked, the deadline, the link), and the confirmation links jobpilot could not settle (not opened without `--act`,
  or the page asked for more, with its screenshot);
- **Done by itself**: the confirmation links opened, what the page said and the screenshot; then one line with the
  e-mails ignored and why;
- the applications sent that day: job, company, platform, score, link and the resume file uploaded;
- the other attempts of the day (dry runs, failures), one line per job and result;
- what is blocked: jobs waiting for an answer (`needs_input`, with the required questions), jobs waiting for you
  (`needs_owner`, with what to do), and paused platforms with the date they come back;
- every good job no adapter takes, by site with the most jobs first, to apply to by hand (`run` prints the same list);
- the company e-mails read that day (`jobpilot inbox`), with the next steps spelled out;
- the top study gaps (`gaps` in the `report:` block, 10 by default) and the totals since the first job.

The report is written in English, or in Portuguese with `report: {lang: pt}` in `settings.yaml`.

## Schedule

```sh
jobpilot schedule install   # Windows Task Scheduler task "jobpilot-run"
jobpilot schedule status    # state, next and last run, last result
jobpilot schedule remove
```

The task runs `jobpilot scheduled` (a run, `inbox --act`, then the report, all into the day's log) every day at the times in
`schedule.times` (`09:30` and `15:30` by default, local time). It runs only while you are logged on, with your own
session and no stored password, through `conhost --headless` so no console window shows, and a start while the
previous one still runs is skipped. A run missed while the computer was off starts when it is back. `install` takes
the binary that runs it (`--exe` to pick another; `go install` one first rather than scheduling a temporary build)
and passes `JOBPILOT_HOME` along when it is set. On other systems, call `jobpilot scheduled` from cron.

## Layout

```
cmd/jobpilot/       CLI
internal/profile/   profile.yaml and answers.yaml: schema, loader, validation
internal/source/    Source interface, HTTP client, one file per board
internal/store/     SQLite schema and migrations: jobs, scores, applications, events, source_calls, pauses, apply runs, inbox
internal/match/     filter, Go detection, score, gaps, tech dictionary
internal/llm/       Provider interface, Claude Code CLI provider, fake for tests
internal/resume/    tailoring, fact validator, HTML/PDF/DOCX rendering, ATS lint, report

internal/guard/     settings.yaml, daily caps, pacing, challenge detection, platform pause
internal/browser/   Edge/Chrome launcher (go-rod, off-screen window), session import, one-browser lock
internal/secret/    site sign-ins: Windows Credential Manager, environment fallback, password generator
internal/login/     sign-in engine, one file per site, verification codes read from Outlook web
internal/inbox/     company replies read from Outlook web: link to the application, classify, move the status, decide the action, open confirmation links (--act)
internal/apply/     form engine, Greenhouse/Lever/Ashby/Gupy/LinkedIn adapters, generic careers pages (generic.go); apply/answer maps questions to answers,
                    apply/llmanswer writes open text answers from the facts
examples/           fake profile, answers, settings and a starter company list
```

## License

MIT
