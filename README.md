# Gde je Mačker

Free, open-source map and alerts for lost and found pets in Serbia.

- Post a lost or found pet with photos and a last-seen pin on a map.
- Get an alert when a pet goes missing near you. The alert radius depends on species, whether the pet goes outside, sex and neutering, and urban vs rural (see `config/radius.yaml`).
- No accounts, no personal data stored beyond the posts. Your home point for alerts stays on your device.

Status: early planning and scaffolding. Not usable yet.

## Stack
Vanilla HTML/JS/CSS web app (MapLibre GL, self-hosted PMTiles) · Go API · Postgres + PostGIS · Capacitor shells for Android/iOS · Hetzner hosting.

## Layout
```
server/      Go API, background jobs, moderation pipeline
web/         vanilla JS frontend
mobile/      Capacitor shells (later)
data/        radius calibration and density lookup tooling
infra/       Hetzner, Caddy, backups, deploy
migrations/  SQL migrations
config/      radius.yaml (evidence-backed values)
docs/        API contract (OpenAPI), ADRs, story files
```

## Contributing
See `CONTRIBUTING.md`. Licensed under MIT.

"Gde je Mačker" is a name only; this project uses no third-party cartoon characters, artwork or media.

## Local development
```
make db-up        # Postgres 16 + PostGIS in Docker (127.0.0.1:5432, user/password: macker)
make db-migrate   # create your database if missing, apply migrations
make db-reset     # drop and re-create only your database, then migrate
make db-psql      # shell
make db-seed      # fake dev data (about 10 posts around Beograd, Novi Sad, Nis); safe to repeat
make db-rebuild   # wipe the whole dev DB (container + volume), rebuild, start, migrate, seed
make test         # go vet + go test against your database
```
`db-rebuild` deletes the shared `gde-je-macker` project and its `gde-je-macker_pgdata` volume, so every checkout loses its data; run `make db-migrate db-seed` in the other checkouts afterwards. `db-nuke` is the wipe step on its own. The destructive targets (`db-nuke`, `db-rebuild`, `db-reset`, `db-drop-stale`, `db-seed`) refuse to run on a production host or against a remote Docker (`make db-guard-selftest`). Seed manage tokens are listed at the top of `migrations/dev/seed.sql`.
Connection string (main checkout): `postgres://macker:macker@127.0.0.1:5432/macker?sslmode=disable` (local only).
