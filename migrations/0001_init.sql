-- +goose Up
CREATE EXTENSION IF NOT EXISTS postgis;

CREATE TYPE post_kind AS ENUM ('lost', 'found');
CREATE TYPE species AS ENUM ('dog', 'cat');
CREATE TYPE pet_sex AS ENUM ('male', 'female', 'unknown');
CREATE TYPE tri_state AS ENUM ('yes', 'no', 'unknown');
CREATE TYPE post_status AS ENUM ('active', 'reunited', 'expired', 'removed');
-- held = flagged by AI for human review; hidden from public listings like rejected.
CREATE TYPE moderation_state AS ENUM ('pending', 'approved', 'held', 'rejected');
CREATE TYPE moderation_stage AS ENUM ('deterministic', 'llm', 'human');
CREATE TYPE alert_stage AS ENUM ('none', 'initial', 'widened');
CREATE TYPE density_class AS ENUM ('urban', 'suburban', 'rural');
CREATE TYPE outcome_kind AS ENUM ('reunited', 'expired', 'removed');

CREATE TABLE posts (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  kind            post_kind,                         -- NULL only for a kept reunited post (ADR 0005)
  species         species,
  sex             pet_sex NOT NULL DEFAULT 'unknown',
  neutered        tri_state NOT NULL DEFAULT 'unknown',
  goes_outside    tri_state NOT NULL DEFAULT 'unknown',
  name            text CHECK (char_length(name) <= 80),
  description     text NOT NULL DEFAULT '' CHECK (char_length(description) <= 2000),
  last_seen_point geography(Point, 4326),           -- exact; the public API serves it rounded (see ADR 0002)
  last_seen_at    timestamptz,
  contact         text CHECK (contact IS NULL OR char_length(contact) BETWEEN 3 AND 200), -- optional, poster-provided, public (ADR 0003)
  density         density_class,
  radius_m        integer CHECK (radius_m > 0),     -- computed from config/radius.yaml
  status          post_status NOT NULL DEFAULT 'active',
  moderation      moderation_state NOT NULL DEFAULT 'pending',
  moderation_attempts smallint NOT NULL DEFAULT 0,  -- failed AI checks in a row; picks the retry delay (ADR 0008)
  moderation_next_at  timestamptz,                  -- NULL = check now; else not before this time (retry or worker lease)
  alert_stage     alert_stage NOT NULL DEFAULT 'none',
  alert_due_at    timestamptz,                      -- NULL = no alert work; else the alerts worker claims the post at or after this time (ADR 0009)
  manage_token_hash bytea NOT NULL,                 -- hash only; token lives in the owner's secret link
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  reunited_at     timestamptz,                      -- kept posts: first day of the reunited month only
  expires_at      timestamptz NOT NULL,
  keep_after_reunion boolean NOT NULL DEFAULT false, -- poster opt-in, ADR 0005
  chipped         text NOT NULL DEFAULT 'unknown' CHECK (chipped IN ('yes', 'no', 'unknown')), -- public
  chip_hmac       bytea,                            -- HMAC-SHA256(CHIP_HMAC_KEY, 15 digits); never public, never in a response, cleared on reunite (ADR 0006)
  CHECK (chip_hmac IS NULL OR char_length(encode(chip_hmac, 'hex')) = 64),
  CHECK (expires_at > created_at),
  -- A kept reunited post is stripped to name + cover photo (ADR 0005); every other post is complete.
  CHECK (
    (status = 'reunited' AND keep_after_reunion AND kind IS NULL AND species IS NULL
       AND last_seen_point IS NULL AND last_seen_at IS NULL AND contact IS NULL AND description = ''
       AND chip_hmac IS NULL)
    OR (kind IS NOT NULL AND species IS NOT NULL AND last_seen_point IS NOT NULL AND last_seen_at IS NOT NULL)
  )
);
-- Public listings and map: only active posts that are pending or approved (not held/rejected).
-- Queries MUST repeat this predicate to use these partial indexes.
CREATE INDEX posts_public_point_gix ON posts USING gist (last_seen_point)
  WHERE status = 'active' AND moderation IN ('pending', 'approved');
CREATE INDEX posts_public_recent_idx ON posts (created_at DESC)
  WHERE status = 'active' AND moderation IN ('pending', 'approved');
CREATE INDEX posts_expiry_idx ON posts (expires_at) WHERE status = 'active';
CREATE INDEX posts_cleanup_idx ON posts (expires_at) WHERE status <> 'active';  -- retention sweep
CREATE INDEX posts_pending_idx ON posts (created_at) WHERE moderation = 'pending';
CREATE INDEX posts_alert_due_idx ON posts (alert_due_at) WHERE alert_due_at IS NOT NULL;  -- alerts worker queue
CREATE INDEX posts_chip_idx ON posts (chip_hmac) WHERE chip_hmac IS NOT NULL AND status = 'active';  -- lost/found chip matching
CREATE INDEX posts_kept_idx ON posts (reunited_at DESC, id DESC) WHERE status = 'reunited' AND keep_after_reunion;  -- gallery

CREATE TABLE post_photos (
  id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  post_id  uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  path     text NOT NULL CHECK (char_length(path) <= 300),
  width    integer NOT NULL CHECK (width > 0),
  height   integer NOT NULL CHECK (height > 0),
  position smallint NOT NULL CHECK (position BETWEEN 0 AND 9),  -- max 10 photos per post
  UNIQUE (post_id, position)                                    -- also serves as the post_id index
);

CREATE TABLE reports (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  post_id    uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  reason     text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500),
  -- HMAC-SHA256(daily in-memory key, client IP): never the IP, and not linkable across days (ADR 0008).
  reporter_hash bytea NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  handled_at timestamptz,
  UNIQUE (post_id, reporter_hash)                   -- the same reporter twice = one report
);
CREATE INDEX reports_post_idx ON reports (post_id);
CREATE INDEX reports_unhandled_idx ON reports (created_at) WHERE handled_at IS NULL;

-- Cascades with the post on purpose: no moderation history outlives a deleted post (ADR 0002).
CREATE TABLE moderation_log (
  id         bigserial PRIMARY KEY,
  post_id    uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  stage      moderation_stage NOT NULL,
  verdict    moderation_state NOT NULL,
  reason     text CHECK (char_length(reason) <= 1000),
  model      text CHECK (char_length(model) <= 100),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX moderation_log_post_idx ON moderation_log (post_id, created_at);

-- Push endpoints/tokens plus coarse geohash cells only. No exact location, no identity.
CREATE TABLE push_subscriptions (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  transport  text NOT NULL CHECK (transport IN ('fcm', 'webpush')),
  endpoint   text NOT NULL UNIQUE CHECK (char_length(endpoint) <= 2048),  -- FCM token or Web Push endpoint
  p256dh     text,
  auth       text,
  cells      text[] NOT NULL CHECK (cardinality(cells) BETWEEN 1 AND 200), -- geohash, precision 5 or 6
  lang       text NOT NULL DEFAULT 'sr-Latn' CHECK (lang IN ('sr-Latn', 'sr-Cyrl', 'en')),
  species_filter species[],                 -- NULL = all species
  created_at timestamptz NOT NULL DEFAULT now(),
  last_seen  timestamptz NOT NULL DEFAULT now(),
  CHECK (transport <> 'webpush' OR (p256dh IS NOT NULL AND auth IS NOT NULL))
);

-- Remembers which lost/found chip pairs the lost owner was already pushed about, so a
-- repeated edit does not push again (ADR 0006). Post ids only; gone with either post.
CREATE TABLE chip_match_notified (
  lost_id  uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  found_id uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  PRIMARY KEY (lost_id, found_id)
);
CREATE INDEX chip_match_notified_found_idx ON chip_match_notified (found_id);
CREATE INDEX push_cells_gin ON push_subscriptions USING gin (cells);

-- Which alert went to which subscription: enforces the 24 h noise cap and one alert per post and device
-- (ADR 0009). Ids and a timestamp only. Gone with the post or the subscription; swept after 2 days.
CREATE TABLE alert_sends (
  subscription_id uuid NOT NULL REFERENCES push_subscriptions(id) ON DELETE CASCADE,
  post_id         uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  sent_at         timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (subscription_id, post_id)
);
CREATE INDEX alert_sends_cap_idx ON alert_sends (subscription_id, sent_at);
CREATE INDEX alert_sends_post_idx ON alert_sends (post_id);
CREATE INDEX alert_sends_sweep_idx ON alert_sends (sent_at);

-- Calibration data: distance and class only, never the point and no link to a post.
CREATE TABLE reunion_distances (
  id             bigserial PRIMARY KEY,
  kind           post_kind NOT NULL,
  species        species NOT NULL,
  goes_outside   tri_state NOT NULL,
  sex            pet_sex NOT NULL,
  neutered       tri_state NOT NULL,
  density        density_class,
  meters         integer NOT NULL CHECK (meters BETWEEN 0 AND 500000),
  days_to_reunion integer CHECK (days_to_reunion >= 0),
  created_at     timestamptz NOT NULL DEFAULT now()
);

-- Anonymous statistics (ADR 0005): one row per closed post, written when the post leaves the
-- database or is marked reunited. No post id, no device, no exact point, month not day,
-- bucketed duration. Never deleted with the post.
CREATE TABLE post_outcomes (
  id            bigserial PRIMARY KEY,
  kind          post_kind NOT NULL,
  species       species NOT NULL,
  outcome       outcome_kind NOT NULL,
  area          text NOT NULL CHECK (char_length(area) = 5),         -- geohash precision 5, about 5 km
  posted_month  date NOT NULL CHECK (posted_month = date_trunc('month', posted_month)::date),
  days_bucket   text NOT NULL CHECK (days_bucket IN ('0-1', '2-3', '4-7', '8-14', '15-30', '31+')),
  photo_count   smallint NOT NULL CHECK (photo_count BETWEEN 0 AND 10),
  contact_given boolean NOT NULL,
  radius_class  density_class                                         -- the density class that set the alert radius
);

-- Planned for later (sightings feature): table exists, no API or UI in the MVP.
CREATE TABLE sightings (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  post_id    uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  point      geography(Point, 4326) NOT NULL,
  seen_at    timestamptz NOT NULL,
  note       text NOT NULL DEFAULT '' CHECK (char_length(note) <= 500),
  photo_path text CHECK (char_length(photo_path) <= 300),
  moderation moderation_state NOT NULL DEFAULT 'pending',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sightings_post_idx ON sightings (post_id, seen_at DESC);

-- Private message box (ADR 0003): readable only with the manage token. No sender data of any kind.
-- pending = passed the automated text check; held = flagged, hidden until a human approves.
CREATE TABLE post_messages (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  post_id    uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  body       text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 500),
  moderation moderation_state NOT NULL DEFAULT 'pending',
  created_at timestamptz NOT NULL DEFAULT now(),
  read_at    timestamptz,
  chip_verified boolean NOT NULL DEFAULT false      -- sender gave the post's chip number; the number itself is never stored (ADR 0006)
);
CREATE INDEX post_messages_post_idx ON post_messages (post_id, created_at DESC);

-- One optional push endpoint per post so the owner hears about new messages. Holds no message text.
CREATE TABLE post_owner_push (
  post_id    uuid PRIMARY KEY REFERENCES posts(id) ON DELETE CASCADE,
  transport  text NOT NULL CHECK (transport IN ('fcm', 'webpush')),
  endpoint   text NOT NULL CHECK (char_length(endpoint) <= 2048),
  p256dh     text,
  auth       text,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (transport <> 'webpush' OR (p256dh IS NOT NULL AND auth IS NOT NULL))
);

-- Role the server connects as (audit A4-M1): data access only, so a bug in the server cannot become
-- COPY ... TO PROGRAM, CREATE/DROP TABLE or DROP DATABASE. The owner role (macker) stays for migrate,
-- backup and restore. Roles are cluster-wide, hence "if not exists". It is created WITHOUT a password
-- (nobody can log in as it yet); deploy/migrate.sh sets POSTGRES_APP_PASSWORD, `make db-migrate` a dev one.
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'macker_app') THEN
    CREATE ROLE macker_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
  END IF;
END
$$;
-- Also for a role that already existed (roles are cluster-wide): never more than data access.
ALTER ROLE macker_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
-- No temporary tables for the app either. The database name is not hard-coded (dev uses several).
DO $$
BEGIN
  EXECUTE format('REVOKE TEMPORARY ON DATABASE %I FROM PUBLIC', current_database());
END
$$;
-- The app role may connect to the app database only: no CONNECT to the maintenance databases through PUBLIC.
-- The grant comes first because on CI the app database IS "postgres". Guarded: a database that does not exist
-- cannot be revoked on.
DO $$
DECLARE d text;
BEGIN
  EXECUTE format('GRANT CONNECT ON DATABASE %I TO macker_app', current_database());
  FOREACH d IN ARRAY ARRAY['postgres', 'template1'] LOOP
    IF EXISTS (SELECT 1 FROM pg_database WHERE datname = d) THEN
      EXECUTE format('REVOKE CONNECT ON DATABASE %I FROM PUBLIC', d);
    END IF;
  END LOOP;
END
$$;
-- After the first production deploy: every migration that adds a table or sequence must also
-- GRANT to macker_app (SELECT, INSERT, UPDATE, DELETE / USAGE), or the server cannot use it.
GRANT USAGE ON SCHEMA public TO macker_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON
  posts, post_photos, reports, moderation_log, push_subscriptions, chip_match_notified, alert_sends,
  reunion_distances, post_outcomes, sightings, post_messages, post_owner_push
  TO macker_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO macker_app;

-- +goose Down
DROP TABLE IF EXISTS alert_sends, chip_match_notified, post_outcomes, post_owner_push, post_messages, sightings, reunion_distances, push_subscriptions, moderation_log, reports, post_photos, posts;
DROP TYPE IF EXISTS outcome_kind, density_class, alert_stage, moderation_stage, moderation_state, post_status, tri_state, pet_sex, species, post_kind;
