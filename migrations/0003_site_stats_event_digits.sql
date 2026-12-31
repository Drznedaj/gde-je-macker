-- +goose Up
-- Story 087: the fixed event list has post_step2 and post_step3, but 0002 allowed only a-z and _ in
-- site_stats.event, so every save of statistics failed. The check now also allows digits.
-- Widening a check cannot fail on existing rows; the table is tiny (daily totals), so the lock is short.
ALTER TABLE site_stats DROP CONSTRAINT site_stats_event_check;
ALTER TABLE site_stats ADD CONSTRAINT site_stats_event_check CHECK (event ~ '^[a-z0-9_]{1,40}$');

-- +goose Down
-- Restores the 0002 check as NOT VALID: it applies to new and changed rows only, so the Down does not
-- fail (and deletes nothing) when rows such as post_step2 already exist.
ALTER TABLE site_stats DROP CONSTRAINT site_stats_event_check;
ALTER TABLE site_stats ADD CONSTRAINT site_stats_event_check CHECK (event ~ '^[a-z_]{1,40}$') NOT VALID;
