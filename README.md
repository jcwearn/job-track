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
- **Criteria** — a comp floor, preferred cities, title exclusions and a
  preferred stack, edited in the UI and stored in the database. Nothing personal
  is compiled into the binary or committed to a manifest.
- **Seeding** — import a backlog from JSON rather than retyping it. Idempotent,
  so re-applying after a schema change does not duplicate anything. See
  [`seed/example.json`](seed/example.json).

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
make db      # Postgres on :5433 via docker compose
make seed    # migrate, then import seed/example.json
make run     # http://localhost:8080
```

`make test` runs the unit tests; `make test-all` also runs the store tests,
which need a real Postgres because everything worth testing in that package is
the SQL.

### Configuration

| Variable | Default | Notes |
|---|---|---|
| `JOBTRACK_DATABASE_URL` | — | Full DSN. Takes precedence over the parts below. |
| `JOBTRACK_DB_HOST` / `_PORT` / `_USER` / `_PASSWORD` / `_NAME` | — | Assembled into a DSN. For operators that hand over credentials as separate secret keys. |
| `JOBTRACK_DB_SSLMODE` | `prefer` | |
| `JOBTRACK_ADDR` | `:8080` | |
| `JOBTRACK_LOG_LEVEL` | `info` | |
| `TZ` | container default | Set it. Due dates are human dates, and under UTC "due Friday" renders as Thursday all evening. |

Flags: `-migrate` applies migrations and exits; `-seed <file>` imports and exits.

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
