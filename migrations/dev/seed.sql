-- DEV ONLY seed: fake data for a local database. Never apply to production (the Makefile guard
-- refuses on a production host). Loaded by `make db-seed` / `make db-rebuild`; this folder is not
-- picked up by `db-migrate` (it reads migrations/*.sql only).
--
-- Safe to run repeatedly: every row has a fixed id and is skipped if it already exists.
-- Everything is invented: no real people, phone numbers only in the reserved fake range 064 000 0xxx.
-- No photos: the dev server serves photos only from its own storage, not from web/fixtures.
--
-- Manage tokens (for the pages that need a secret link): a valid token is 43 characters of
-- [A-Za-z0-9_-]. Post N (01..10) has the token  devtokenNN  followed by 33 "x" characters, e.g.
--   post 01:  devtoken01xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
--   post 08:  devtoken08xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
-- Use it as header  X-Manage-Token: <token>  or in the manage link of the web app.
-- Post ids are 00000000-0000-4000-8000-0000000000NN (same NN).
--
-- Mix: 10 posts around Beograd, Novi Sad and Nis: lost and found, dogs and cats; 08 is a kept
-- reunited post, 09 is held for moderation, 10 is still pending.

INSERT INTO posts (id, kind, species, sex, neutered, goes_outside, name, description,
                   last_seen_point, last_seen_at, contact, density, radius_m, status, moderation,
                   alert_stage, manage_token_hash, created_at, updated_at, expires_at, chipped)
SELECT ('00000000-0000-4000-8000-0000000000' || lpad(v.n::text, 2, '0'))::uuid,
       v.kind::post_kind, v.species::species, v.sex::pet_sex, 'unknown', v.outside::tri_state,
       v.name, v.descr,
       ST_SetSRID(ST_MakePoint(v.lon, v.lat), 4326)::geography,
       now() - make_interval(hours => v.hours_ago),
       v.contact, v.density::density_class, v.radius, 'active', v.moderation::moderation_state,
       CASE WHEN v.moderation = 'approved' THEN 'initial' ELSE 'none' END::alert_stage,
       sha256(convert_to('devtoken' || lpad(v.n::text, 2, '0') || repeat('x', 33), 'UTF8')),
       now() - make_interval(hours => v.hours_ago),
       now() - make_interval(hours => v.hours_ago),
       now() - make_interval(hours => v.hours_ago) + interval '30 days',
       v.chipped
FROM (VALUES
  --  n  kind     species sex       outside name      descr                                                    lat      lon      hours contact         density     radius moderation chipped
  (1,  'lost',  'dog', 'male',    'yes',  'Reks',   'Test post. Sivi pas, crna njuska, nosi crvenu ogrlicu.',  44.8125, 20.4612, 20,  '064 000 0001', 'urban',    1500,  'approved', 'yes'),
  (2,  'lost',  'cat', 'female',  'yes',  'Cica',   'Test post. Siva macka sa belim sapama, plasljiva.',       44.7866, 20.4489, 50,  '064 000 0002', 'urban',    1000,  'approved', 'unknown'),
  (3,  'found', 'dog', 'unknown', 'unknown', NULL,  'Test post. Pronadjen mali beli pas kod parka, bez ogrlice.', 44.8206, 20.4622, 6, NULL,           'urban',    1500,  'approved', 'no'),
  (4,  'found', 'cat', 'male',    'unknown', NULL,  'Test post. Narandzasti macor, umiljat, nadjen u dvoristu.', 45.2551, 19.8452, 30, '064 000 0004', 'urban',   1000,  'approved', 'unknown'),
  (5,  'lost',  'dog', 'female',  'yes',  'Luna',   'Test post. Zlatni retriver, ima cip, odaziva se na ime.', 45.2671, 19.8335, 70,  '064 000 0005', 'urban',    1500,  'approved', 'yes'),
  (6,  'lost',  'cat', 'male',    'yes',  'Mica',   'Test post. Crna macka, bela mrlja na grudima.',           43.3209, 21.8958, 12,  '064 000 0006', 'urban',    1000,  'approved', 'no'),
  (7,  'found', 'dog', 'male',    'unknown', NULL,  'Test post. Smedji pas srednje velicine, lutao pored reke.', 43.3247, 21.9031, 100, '064 000 0007', 'suburban', 2500, 'approved', 'unknown'),
  (9,  'lost',  'cat', 'unknown', 'unknown', 'Tom',  'Test post held for moderation: flagged by the AI check.', 44.7722, 20.4800, 3,   '064 000 0009', 'suburban', 2000,  'held',     'unknown'),
  (10, 'found', 'dog', 'female',  'unknown', NULL,  'Test post still pending: waiting for the moderation check.', 45.2400, 19.8100, 1,  '064 000 0010', 'urban',    1500,  'pending',  'unknown')
) AS v(n, kind, species, sex, outside, name, descr, lat, lon, hours_ago, contact, density, radius, moderation, chipped)
ON CONFLICT (id) DO NOTHING;

-- Post 08: a kept reunited post (ADR 0005): only the name (and a cover photo, none here) remains.
INSERT INTO posts (id, kind, species, sex, neutered, goes_outside, name, description,
                   last_seen_point, last_seen_at, contact, density, radius_m, status, moderation,
                   alert_stage, manage_token_hash, created_at, updated_at, reunited_at, expires_at,
                   keep_after_reunion, chipped)
VALUES ('00000000-0000-4000-8000-000000000008', NULL, NULL, 'unknown', 'unknown', 'unknown', 'Bela',
        '', NULL, NULL, NULL, NULL, NULL, 'reunited', 'approved', 'none',
        sha256(convert_to('devtoken08' || repeat('x', 33), 'UTF8')),
        now() - interval '10 days', now() - interval '2 days',
        date_trunc('month', now()), now() + interval '90 days', true, 'unknown')
ON CONFLICT (id) DO NOTHING;
