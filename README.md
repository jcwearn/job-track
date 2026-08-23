# job-track

A self-hosted job search tracker. One Go binary: a pipeline board, a filterable
lead table, and a per-lead page with an append-only timeline and next actions.

Built because a job search run out of an inbox and a text file loses things —
an assessment with a deadline nobody is tracking, a recruiter you meant to reply
to before their sequence closed.

## What it does

- **Board** — leads grouped by pipeline status, and a panel of what is due next.
  Overdue is the only colour on the page.
- **Leads** — filter by status, work mode, source, grade, or free text across
  company, role, notes and tech stack. Every view is a URL.
- **Lead page** — the facts, an append-only timeline of what actually happened,
  and the tasks hanging off it.
- **Criteria** — a comp floor, preferred cities and companies, title exclusions
  and a preferred stack, edited in the UI and stored in the database. Nothing
  personal is compiled into the binary or committed to a manifest.
- **Grading** — every lead scored against those criteria, on the way in and
  again whenever the criteria change. Each grade carries the reasons that
  produced it.
- **Config file** — declare criteria and import a backlog of leads from one
  JSON file, so a setup can be reproduced rather than retyped. Applying it
  again is safe. See [`config.example.json`](config.example.json).

## Design notes

**Company is the only required field.** Most recruiter mail names a company and
very little else. A tracker that demands a salary band before it will record a
lead is one you route around with a text file.

**Salaries are nullable.** "They did not say" is the common case, and storing
zero for it would make every sort and filter lie.

**Contacts collapse on a lowercased email.** Recruiters run sequences, so the
same person arrives repeatedly; a later, thinner message never blanks out
details an earlier one carried.

**The timeline is append-only.** Nothing updates or deletes an activity row.
"Did I already reply to this person" is a real question three months in, and a
record you can quietly revise is not an answer.

**No authentication.** This is meant to run somewhere already private — a
tailnet, a VPN, localhost. Do not put it on a public hostname without an auth
layer in front.

## Running it

```bash
make dev     # Postgres, migrations, and the app with live reload
```

Then open **http://localhost:7331** — the templ proxy, which injects the reload
script and forwards to the app on :8080. Open :8080 directly and everything
works except the reloading. Edit a `.templ` or `.go` file and the browser
follows along; there is no separate reloader to install.

Both ports are configurable, for a machine where something else already has
them:

```bash
make dev PORT=8090 PROXY_PORT=7341
```

Other targets: `make run` (no reload), `make db` / `make db-down` (Postgres
only), `make test` (unit tests), `make test-all` (also the store tests, which
need a real Postgres because everything worth testing in that package is the
SQL).

If you keep a real config alongside this checkout, `make scrub-check` fails if
any tracked file matches `private/denylist.txt` — a gitignored list of terms
that must not reach a public repository. Run it before committing.

> The store tests truncate every table before each test, so they run against a
> separate `jobtrack_test` database that `make db` creates alongside the
> development one. They refuse to run against a database whose name does not
> end in `_test` — otherwise a test run deletes whatever you were working on.

### Your setup in a file

Copy the example, fill it in, and apply it:

```bash
cp config.example.json config.json      # config*.json is gitignored
make config CONFIG=config.json
```

The two halves behave differently on purpose:

- **Criteria are declared.** Applying the file sets them. There is one row and
  the file is the statement of intent.
- **Leads and tasks are imported.** Anything already tracked is left exactly as
  it is, so re-applying never undoes an edit or duplicates a row.

A file with no `criteria` block leaves the configured criteria alone rather
than resetting them, which is what makes it safe to keep a leads-only file
around.

`JOBTRACK_CONFIG_FILE` is the environment-variable spelling of `-config`, for
deployments that mount the file instead of passing a flag.

### Configuration

| Variable | Default | Notes |
|---|---|---|
| `JOBTRACK_DATABASE_URL` | — | Full DSN. Takes precedence over the parts below. |
| `JOBTRACK_DB_HOST` / `_PORT` / `_USER` / `_PASSWORD` / `_NAME` | — | Assembled into a DSN. For operators that hand over credentials as separate secret keys. |
| `JOBTRACK_DB_SSLMODE` | `prefer` | |
| `JOBTRACK_ADDR` | `:8080` | |
| `JOBTRACK_LOG_LEVEL` | `info` | |
| `TZ` | container default | Set it. Due dates are human dates, and under UTC "due Friday" renders as Thursday all evening. |
| `JOBTRACK_CONFIG_FILE` | — | Apply this config file and exit. Same as `-config`. |

Flags: `-migrate` applies migrations and exits; `-config <file>` applies a
config file and exits; `-ingest <file>` reads recruiter mail and exits.

### Reading a mailbox

`-ingest` takes a `.eml` file — either a single message, or a wrapper carrying
many as attachments, which is what forwarding a selection out of a mail client
produces.

```bash
make db
JOBTRACK_DATABASE_URL=... job-track -ingest mail.eml
```

It reads four shapes: job-board match emails, saved-search digests (**one
message, many listings**), platform InMail, and ordinary mail from a person.
Marketing and connection invitations are recognised and skipped.

Running it twice is a no-op — messages are keyed on their RFC-822 Message-ID.
Leads are matched on the sending platform's own posting identifier first, then
on company and title; a message that names a company but no role attaches to
what is already tracked there rather than opening a second lead. Messages are
read oldest first, so a follow-up lands on the lead its own earlier message
created.

A lead whose company had to be guessed is flagged `needs_review` rather than
presented as fact.

### Grading

Leads are graded on the way in and regraded whenever the criteria are saved.
Two rules shape the rubric more than the arithmetic does:

**Silence is not evidence.** Most recruiter mail states no salary, no location
and no stack. An unstated band neither helps nor hurts; only a stated one below
the floor costs anything. A rubric that reads silence as a negative rules out
most of an inbox on a fact nobody asserted.

**Every grade explains itself.** A letter you cannot interrogate is one you stop
trusting the first time it disagrees with you — and then the board is sorted on
a basis nobody checked. The reasons are stored beside the grade and shown on the
lead.

Exclusions are separate from low scores: a Lead-titled role is not a weak match,
it is the wrong job, so it short-circuits everything else. A req written as an
alternation — "Senior / Lead / Principal Software Engineer" — is one req open at
three levels and is kept, because excluding it loses an opportunity rather than
filtering a wrong one.

`preferred_companies` is the only criterion about you rather than the role. It
is worth more than anything a posting states, because the strongest signal in a
search is usually not written in the mail: a former employer, a team you know,
somewhere a referral is available. Those arrive as bare job-alert listings with
no salary and no detail, and without it they score like every other bare
listing.

## Deploying

`ghcr.io/jcwearn/job-track`. The image is the whole installation — every asset
and every SQL migration is embedded in the binary, so there is no volume to
mount and no assets directory to forget.

Run `-migrate` from an init container rather than at startup, so raising
`replicas` later cannot have two processes race through the same migration.
`/healthz` is liveness and deliberately does not touch the database; `/readyz`
is readiness and does.

## License

MIT. See [LICENSE](LICENSE).

## Built with

Go, [templ](https://templ.guide), [htmx](https://htmx.org) (vendored, not from a
CDN), [pgx](https://github.com/jackc/pgx), [goose](https://github.com/pressly/goose),
and Postgres. No JavaScript build step.
