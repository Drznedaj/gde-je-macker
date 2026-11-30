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
make test         # go vet + go test against your database
```
Connection string (main checkout): `postgres://macker:macker@127.0.0.1:5432/macker?sslmode=disable` (local only).

### Parallel worktrees
All checkouts share one Postgres container (compose project `gde-je-macker`) but each uses its own logical database: `macker` in the main checkout, `macker_wt_NNN` in a folder named `wt-NNN` (override with `make DB_NAME=... <target>`). `make db-reset` drops only that database. Housekeeping:
- `make db-list` lists the `macker_wt_*` databases; `make db-drop-stale` drops those whose `../wt-NNN` folder is gone.
- `make db-nuke` runs `compose down -v` and wipes every checkout's data. Use with care.
- Older per-folder volumes (`wt-001_pgdata`, `wt-011_pgdata`, `wt-016_pgdata`, `lost-pets-wt-021_pgdata`) are leftovers; remove them with `docker volume rm <name>`.
