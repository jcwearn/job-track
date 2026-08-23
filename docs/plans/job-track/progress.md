# Progress: job-track

## Current Status: In Progress

| Phase | Status | Updated | Notes |
|-------|--------|---------|-------|
| 1. Core tracker | Complete | 2026-08-23 | Board, leads, timeline, tasks, criteria, config importer |
| 2. Gmail ingestion | Not Started | — | Needs a Google Cloud project and an OAuth client first |
| 3. Scoring | Not Started | — | Reads `track.Criteria`; the domain helpers are already written and tested |
| 4. Draft-and-approve | Not Started | — | — |

## Handoff Notes

**Phase 1 is complete and deployed from `ghcr.io/jcwearn/job-track`.**

Decisions worth not relitigating:

- **stdlib `net/http`, not a router.** Go 1.22's ServeMux matches on method and
  parses path wildcards, which is all a router was wanted for.
- **Hand-written pgx, not sqlc.** A few dozen queries against five tables; a
  generator would add a build step and a codegen drift check to CI to save
  boilerplate pgx's helpers already remove most of.
- **Criteria live in the database, not in config or code.** They are personal
  and they change. `settings` holds exactly one row, created by the migration
  and never deleted.
- **gocritic `hugeParam` and `rangeValCopy` are disabled**, with reasons in
  `.golangci.yml`. `track.Lead` is passed by value deliberately: the store
  normalises enums before writing, and a pointer would mutate the caller.

Working on it:

- `make dev` is the loop — Postgres, migrations and the app with live reload,
  served through templ's proxy on :7331. Editing a `.templ` or `.go` file
  rebuilds and reloads the tab. Deploying to a cluster to check a change is not
  the feedback loop to use.
- `make config CONFIG=config.json` applies a setup. `config*.json` is
  gitignored apart from the example.

Gotchas:

- The store tests truncate every table before each test. They run against
  `jobtrack_test`, separate from the `jobtrack` database `make dev` serves, and
  refuse to start against a database not named `*_test`. That guard exists
  because it went wrong once: a test run deleted a real backlog and left the
  example fixtures behind.
- They still share that one test database, so two concurrent `go test` runs
  against the same DSN fail in ways that do not reproduce. No `t.Parallel()` in
  that package.
- `settings` is deliberately not truncated between tests — one row, created by
  the migration. It is reset to defaults instead.
- The committed `*_templ.go` files are what let the Dockerfile skip a codegen
  stage. `codegen.yml` fails the build if they go stale.

**Phase 2 starts** with a Google Cloud project and an OAuth desktop client.
