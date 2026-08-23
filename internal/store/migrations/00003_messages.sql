-- +goose Up

-- Every message that has been read, so reading a mailbox twice is a no-op.
--
-- Keyed on the RFC-822 Message-ID rather than on anything derived: it is the
-- one identifier the sender guarantees, it survives a mailbox being re-synced,
-- and it is what makes "have I already processed this" answerable without
-- re-parsing anything.
CREATE TABLE email_message (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    message_id   text        NOT NULL UNIQUE CHECK (message_id <> ''),
    in_reply_to  text        NOT NULL DEFAULT '',
    from_name    text        NOT NULL DEFAULT '',
    from_email   text        NOT NULL DEFAULT '',
    subject      text        NOT NULL DEFAULT '',
    kind         text        NOT NULL DEFAULT '',
    received_at  timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX email_message_received_idx ON email_message (received_at DESC);

-- A sender's own identifier for a posting, when it gives one. It is a better
-- dedupe key than company and title, because the same posting arrives through
-- several digests over a week and the wording drifts between them.
ALTER TABLE lead ADD COLUMN external_id text;
CREATE UNIQUE INDEX lead_external_id_key ON lead (external_id) WHERE external_id IS NOT NULL;

-- Marks a lead whose company had to be guessed, so the board can say so rather
-- than presenting a guess as a fact.
ALTER TABLE lead ADD COLUMN needs_review boolean NOT NULL DEFAULT false;

-- Which messages produced which leads. Many-to-many in both directions: one
-- digest carries six listings, and one lead is pitched by three recruiters.
CREATE TABLE lead_message (
    lead_id          uuid NOT NULL REFERENCES lead (id) ON DELETE CASCADE,
    email_message_id uuid NOT NULL REFERENCES email_message (id) ON DELETE CASCADE,
    PRIMARY KEY (lead_id, email_message_id)
);

CREATE INDEX lead_message_message_idx ON lead_message (email_message_id);

-- +goose Down
DROP TABLE lead_message;
DROP INDEX lead_external_id_key;
ALTER TABLE lead DROP COLUMN needs_review;
ALTER TABLE lead DROP COLUMN external_id;
DROP TABLE email_message;
