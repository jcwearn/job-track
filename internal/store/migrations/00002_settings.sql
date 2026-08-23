-- +goose Up

-- Search criteria as data, not as constants.
--
-- What counts as a good lead is personal: a comp floor, the cities that work,
-- the titles to rule out, the languages worth a bonus. Baking any of that into
-- the binary would make this tool one person's tool, and putting it in the
-- deployment manifests would put a salary target in a Git repository. It lives
-- in the database, editable in the UI, and the scorer reads it from here.
--
-- One row, enforced by the primary key. There is one person using this.
CREATE TABLE settings (
    id                 boolean PRIMARY KEY DEFAULT true CHECK (id),

    -- Base salary floor, annual, in whole units of the currency below. NULL
    -- means no floor is being applied rather than a floor of zero.
    comp_floor         integer CHECK (comp_floor IS NULL OR comp_floor >= 0),
    currency           text    NOT NULL DEFAULT 'USD',

    -- Cities worth a bonus, and whether fully remote is acceptable at all.
    preferred_cities   text[]  NOT NULL DEFAULT '{}',
    remote_ok          boolean NOT NULL DEFAULT true,
    -- Onsite roles outside preferred_cities are excluded when this is set.
    exclude_distant_onsite boolean NOT NULL DEFAULT true,

    -- Case-insensitive substrings that disqualify a role on its title alone.
    exclude_titles     text[]  NOT NULL DEFAULT '{}',
    -- Languages and technologies worth a bonus.
    preferred_stack    text[]  NOT NULL DEFAULT '{}',

    updated_at         timestamptz NOT NULL DEFAULT now()
);

-- Seeded empty rather than opinionated. An empty criteria set scores nothing
-- out, which is the honest default before anyone has said what they want.
INSERT INTO settings (id) VALUES (true);

-- +goose Down
DROP TABLE settings;
