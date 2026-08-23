-- +goose Up

-- Status, work mode, and source are TEXT with CHECK constraints rather than
-- Postgres enum types. A search grows new vocabulary as it runs, and widening a
-- CHECK is an ordinary migration where ALTER TYPE ... ADD VALUE cannot run
-- inside a transaction and cannot be undone.

CREATE TABLE contact (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name          text        NOT NULL,
    email         text        NOT NULL DEFAULT '',
    org           text        NOT NULL DEFAULT '',
    role_title    text        NOT NULL DEFAULT '',
    phone         text        NOT NULL DEFAULT '',
    linkedin_url  text        NOT NULL DEFAULT '',
    is_agency     boolean     NOT NULL DEFAULT false,
    notes         text        NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

-- One contact per email address. Recruiters run sequences, so the same person
-- arrives repeatedly, sometimes with details that differ between sends.
CREATE UNIQUE INDEX contact_email_key ON contact (lower(email)) WHERE email <> '';

CREATE TABLE lead (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    company        text        NOT NULL CHECK (company <> ''),
    title          text        NOT NULL DEFAULT '',
    status         text        NOT NULL DEFAULT 'new'
                   CHECK (status IN ('new','triaged','interested','applied','screening',
                                     'interview','offer','rejected','declined','archived')),
    work_mode      text        NOT NULL DEFAULT 'unknown'
                   CHECK (work_mode IN ('unknown','remote','hybrid','onsite')),
    city           text        NOT NULL DEFAULT '',

    -- Annual base, in whole units of the currency in `settings`. Nullable
    -- because most recruiter mail never states a band, and storing 0 for
    -- "not stated" would make every sort and filter lie.
    comp_min       integer     CHECK (comp_min IS NULL OR comp_min >= 0),
    comp_max       integer     CHECK (comp_max IS NULL OR comp_max >= 0),
    CONSTRAINT lead_comp_band CHECK (comp_min IS NULL OR comp_max IS NULL OR comp_min <= comp_max),

    tech_stack     text[]      NOT NULL DEFAULT '{}',
    source         text        NOT NULL DEFAULT 'manual'
                   CHECK (source IN ('inhouse_recruiter','agency_recruiter','referral',
                                     'job_board','digest','outbound','manual')),
    source_detail  text        NOT NULL DEFAULT '',
    url            text        NOT NULL DEFAULT '',
    notes          text        NOT NULL DEFAULT '',

    -- The scorer writes both. The reasons are stored rather than recomputed on
    -- read so that a grade in the UI always explains the run that produced it,
    -- even after the rubric changes.
    grade          text        NOT NULL DEFAULT '',
    grade_reasons  text[]      NOT NULL DEFAULT '{}',

    contact_id     uuid        REFERENCES contact (id) ON DELETE SET NULL,
    received_at    timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

-- The board reads by status, and the lead list sorts by recency within it.
CREATE INDEX lead_status_idx ON lead (status, coalesce(received_at, created_at) DESC);
CREATE INDEX lead_contact_idx ON lead (contact_id);

-- Ingestion dedupes on this. Two recruiters pitching the same role at the same
-- company is one lead, not two.
CREATE UNIQUE INDEX lead_company_title_key
    ON lead (lower(company), lower(title));

CREATE TABLE activity (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    lead_id      uuid        NOT NULL REFERENCES lead (id) ON DELETE CASCADE,
    kind         text        NOT NULL
                 CHECK (kind IN ('note','email_received','email_sent','status_change',
                                 'call','assessment','application')),
    body         text        NOT NULL DEFAULT '',
    occurred_at  timestamptz NOT NULL DEFAULT now(),
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX activity_lead_idx ON activity (lead_id, occurred_at DESC);

CREATE TABLE task (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Nullable on purpose: plenty of the work in a search belongs to no lead
    -- at all, like fixing a job-board profile.
    lead_id     uuid        REFERENCES lead (id) ON DELETE CASCADE,
    title       text        NOT NULL CHECK (title <> ''),
    due_on      date,
    done_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- The "what's due" panel reads open tasks by due date, nulls last.
CREATE INDEX task_open_idx ON task (due_on NULLS LAST) WHERE done_at IS NULL;
CREATE INDEX task_lead_idx ON task (lead_id);

-- +goose Down
DROP TABLE task;
DROP TABLE activity;
DROP TABLE lead;
DROP TABLE contact;
