-- One row per route. The prefix is the primary key, so saving the same
-- prefix twice updates the row instead of adding a second one.
CREATE TABLE IF NOT EXISTS routes (
    prefix     TEXT        PRIMARY KEY,
    upstream   TEXT        NOT NULL,
    cache_ttl  INTEGER     NOT NULL DEFAULT 0 CHECK (cache_ttl >= 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
