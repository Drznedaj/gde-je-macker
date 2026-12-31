-- +goose Up
-- Anonymous site statistics (ADR 0010, story 078): daily totals only. One row per day, event and
-- one dimension (device, language, source, kind, city, ...). No row per visit or visitor, no IP,
-- no user agent, no post id, no coordinates, no time finer than a day. The unique-visitor set lives
-- in server memory only; just its size is added to the 'visitors' row.
CREATE TABLE site_stats (
  day   date   NOT NULL,
  event text   NOT NULL CHECK (event ~ '^[a-z_]{1,40}$'),
  dim   text   NOT NULL DEFAULT '' CHECK (dim ~ '^[A-Za-z0-9_-]{0,40}$'),
  n     bigint NOT NULL CHECK (n >= 0),
  PRIMARY KEY (day, event, dim)
);

-- Days on which the server restarted after counting visitors: the in-memory set was emptied, so
-- some people may be counted twice that day. The admin page marks these days.
CREATE TABLE site_stats_restart_days (
  day date PRIMARY KEY
);

-- Every migration that adds a table must GRANT to macker_app (see 0001).
GRANT SELECT, INSERT, UPDATE, DELETE ON site_stats, site_stats_restart_days TO macker_app;

-- +goose Down
DROP TABLE IF EXISTS site_stats_restart_days, site_stats;
