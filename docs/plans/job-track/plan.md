# Plan: job-track

## Context

A job search run out of an inbox loses things. Recruiter mail arrives faster
than it can be triaged, the signal is maybe one message in eight, and the
opportunities with actual deadlines are buried among job-board blasts and
outplacement marketing.

This is the tool: track what is in flight, then stop hand-triaging the inbox.

The search criteria themselves are deliberately **not** in this repository. They
are personal, they change, and a comp floor in a Git history is a comp floor
someone else can read. They live in the `settings` table and are edited in the
UI — see Phase 1.

## Phases

### Phase 1: Core tracker — complete

- Go binary, templ + HTMX, hand-written pgx over Postgres.
- Board, filterable lead table, per-lead page with timeline and tasks.
- Criteria as runtime configuration: `settings` table, edited on `/settings`,
  read by the Phase 3 scorer.
- Idempotent JSON seed importer.
- `cmd/job-track/`, `internal/{track,store,ui,web,config,seed}/`, `static/`.

### Phase 2: Gmail ingestion

- OAuth desktop client, `gmail.readonly`. A label, polled with a `historyId`
  watermark. Support more than one address — recruiter mail tends to arrive at
  a personal address and a job-search alias both.
- The parser has to handle the shapes that actually turn up: job-board match
  blasts, saved-search digests (**one message → N leads**), platform InMail,
  and plain human mail. Read the `text/plain` MIME part and ignore the HTML.
- Dedupe on `(company, title)` plus `Message-ID` / `In-Reply-To`. Recruiters
  re-send; agencies pitch the same role twice through different people.
- Ship as a CronJob sharing the Deployment's image, with RBAC letting the web
  pod trigger a run on demand.
- Acceptance: labelling a historical inbox reproduces a triage done by hand.

### Phase 3: Scoring

- `internal/score`, reading `track.Criteria` from the database. Title exclusions,
  comp floor against the top of a posted band, location acceptability, stack
  bonus, and a source-quality weight (in-house > agency > job board > digest).
- Emit a grade **and its reasons**. The schema already stores both, because an
  opaque letter is not something anyone would triage on.
- Acceptance: a golden-file test over a real labelled corpus.

### Phase 4: Draft-and-approve outreach

- Generate a tailored CV variant and a drafted reply for high-scoring leads.
- Queue them for one-click approval. Nothing sends without a click, and every
  send writes an activity row.
- Explicitly out of scope: unattended submission to ATS portals. It defeats its
  own purpose and generally breaches site terms.
