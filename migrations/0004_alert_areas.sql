-- +goose Up
-- Story 094 (ADR 0014): a device has 1 to 5 alert places. Each is one precision-6 geohash cell plus
-- a radius of 2, 5 or 10 km chosen by the person. No exact pin, no label, no coordinates: the pin
-- and its name stay on the device. The cell is the same coarse cell the device sent before.
CREATE TABLE push_subscription_areas (
  subscription_id uuid NOT NULL REFERENCES push_subscriptions(id) ON DELETE CASCADE,
  cell            text NOT NULL CHECK (cell ~ '^[0-9b-hjkmnp-z]{6}$'),
  radius_m        integer NOT NULL CHECK (radius_m IN (2000, 5000, 10000)),
  PRIMARY KEY (subscription_id, cell)
);
-- The match query looks up (radius, cells covered by that radius); the cell index serves the per-cell cap.
CREATE INDEX push_areas_match_idx ON push_subscription_areas (radius_m, cell, subscription_id);
CREATE INDEX push_areas_cell_idx ON push_subscription_areas (cell);

-- At most 5 places per subscription, also under concurrency: every insert first locks the parent row,
-- so two parallel inserts for one device run one after the other and the second one sees the first.
-- +goose StatementBegin
CREATE FUNCTION push_areas_limit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM 1 FROM push_subscriptions WHERE id = NEW.subscription_id FOR UPDATE;
  IF (SELECT count(*) FROM push_subscription_areas WHERE subscription_id = NEW.subscription_id) >= 5 THEN
    RAISE EXCEPTION 'at most 5 alert places per subscription' USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER push_areas_limit BEFORE INSERT ON push_subscription_areas
  FOR EACH ROW EXECUTE FUNCTION push_areas_limit();

-- Every existing registration becomes one place of 2 km (the old cell). Rows whose cell is not a
-- valid precision-6 geohash could never be alerted before and get no place.
INSERT INTO push_subscription_areas (subscription_id, cell, radius_m)
SELECT id, cells[1], 2000 FROM push_subscriptions WHERE cells[1] ~ '^[0-9b-hjkmnp-z]{6}$';

-- The places table replaces push_subscriptions.cells. The column stays (old data, easy rollback)
-- but is no longer written or read, so it may be empty; its index is not needed any more.
DROP INDEX push_cells_gin;
ALTER TABLE push_subscriptions DROP CONSTRAINT push_subscriptions_cells_check;
ALTER TABLE push_subscriptions ALTER COLUMN cells DROP NOT NULL;

-- The second alert stage (24 h widening) is gone: posts still waiting for it are never alerted again.
UPDATE posts SET alert_due_at = NULL WHERE alert_stage = 'initial' AND alert_due_at IS NOT NULL;

-- Every migration that adds a table must GRANT to macker_app (see 0001).
GRANT SELECT, INSERT, UPDATE, DELETE ON push_subscription_areas TO macker_app;

-- +goose Down
-- Puts the first place back into cells (a device with no place keeps its old cells value).
UPDATE push_subscriptions s SET cells = ARRAY[a.cell]
FROM (SELECT DISTINCT ON (subscription_id) subscription_id, cell FROM push_subscription_areas ORDER BY subscription_id, radius_m, cell) a
WHERE a.subscription_id = s.id;
DELETE FROM push_subscriptions WHERE cells IS NULL;
ALTER TABLE push_subscriptions ALTER COLUMN cells SET NOT NULL;
ALTER TABLE push_subscriptions ADD CONSTRAINT push_subscriptions_cells_check CHECK (cardinality(cells) BETWEEN 1 AND 200);
CREATE INDEX push_cells_gin ON push_subscriptions USING gin (cells);
DROP TRIGGER push_areas_limit ON push_subscription_areas;
DROP FUNCTION push_areas_limit();
DROP TABLE push_subscription_areas;
