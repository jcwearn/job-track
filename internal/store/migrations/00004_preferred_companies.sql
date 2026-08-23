-- +goose Up

-- Companies worth a bonus regardless of what a posting says.
--
-- The rubric could otherwise only score what a message states, and the
-- strongest signal in a search is usually not stated anywhere: a former
-- employer, a team you know, somewhere a friend can refer you. Those leads
-- arrive as bare job-alert listings with no salary and no detail, and score
-- like every other bare listing -- which ranks the best opportunity available
-- alongside the worst.
ALTER TABLE settings ADD COLUMN preferred_companies text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE settings DROP COLUMN preferred_companies;
