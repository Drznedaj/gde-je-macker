# Deploying to one VM

Everything lives in `deploy/`. It does not depend on a hosting provider. Prepare the VM with `deploy/host-setup.md` first.

Stack (`deploy/compose.yml`): `caddy` (automatic TLS, serves `web/`, proxies `/api/*` and `/healthz`) -> `server` (Go, distroless, non-root) -> `db` (PostGIS 16). Only Caddy publishes ports (80, 443). `server` and `db` have no published ports; `db` is on an internal network with no outbound route. The server is on a second network that has outbound access, because it must reach the object store and push services.

All commands below run on the VM as the `deploy` user, in `/opt/gde-je-macker`.

## Pinned images

Base images in `deploy/compose.yml` and `server/Dockerfile` are pinned to the multi-arch index digest (`image:tag@sha256:...`); the tag stays in a `# tag:` comment above each line. To bump one (security updates, deliberately, never by floating tags):

```
docker buildx imagetools inspect caddy:2.11.9-alpine
docker buildx imagetools inspect postgres:16-bookworm
docker buildx imagetools inspect golang:1.26-alpine
docker buildx imagetools inspect gcr.io/distroless/static-debian12:nonroot
```

Copy the top-level `Digest:` line (the one under `MediaType: ...index...`, not a per-platform manifest) over the old digest (for `postgres:16-bookworm` it lives in `deploy/db/Dockerfile`), run the dry run below, and commit.

### Architectures: CX (x86) and CAX (ARM)

Both Hetzner CX (x86) and CAX (ARM) work, and so does the dev DB on Apple Silicon. Every image is multi-arch, and the db and server images are built on the host by compose, so each machine builds natively. The database is our own image, `deploy/db/Dockerfile`: the official `postgres:16-bookworm` plus PostGIS from the PGDG apt repository (`postgresql-16-postgis-3` and `-scripts`, pinned to the minor line `3.7.*`, identical for amd64 and arm64). PGDG no longer lists 3.4 for PG16 and Debian bookworm only ships PostGIS for PG15, hence 3.7. The upstream `postgis/postgis` image is amd64-only and is no longer used.

Why `3.7.*` and not one exact build: PGDG removes old builds from its repository, and an exact pin (`3.7.0+dfsg-2.pgdg12+1`) then breaks every rebuild. The apt glob `3.7.*` keeps matching whatever 3.7 build PGDG still carries, and it cannot match 3.8 or 4.x, so a rebuild never jumps a PostGIS minor or major version. It does pick up 3.7 patch builds; after one of those, run `ALTER EXTENSION postgis UPDATE;` once in the production database.

Bump to a new PostGIS minor on purpose: find the available versions and set `ARG POSTGIS_VERSION` in `deploy/db/Dockerfile` (a glob that matches nothing fails the build):

```
docker compose -f deploy/compose.yml build db   # fails with the apt error if nothing matches
docker run --rm postgres:16-bookworm sh -c 'apt-get update -qq && apt-cache madison postgresql-16-postgis-3'
```

After a minor bump, run `ALTER EXTENSION postgis UPDATE;` once in each existing database (a fresh database needs nothing). Check that both architectures still build with `make deploy-build-arch` (buildx, creates a `gdm-multiarch` builder on first use, pushes and loads nothing). Both compose files set `pull_policy: build` on `db`, so an image named `gdm-db` is never pulled from a registry.

Dev DB: rebuilding is the normal path now. `make db-rebuild` deletes the dev container and volume, rebuilds the image for your architecture, migrates your database and loads the fake seed (`migrations/dev/seed.sql`); see "Dev database" in the README.

## The live DB cannot be wiped by accident

Layers, from the outside in:

1. **External volume.** `deploy/compose.yml` declares the db volume `external: true`, named `gdm_pgdata`, created once by hand (`docker volume create gdm_pgdata`, host-setup.md step 6). `docker compose -f deploy/compose.yml down -v` leaves it alone. The local dry run (`compose.dev.yml`, project `gdm-dry`) turns it into an ordinary volume `gdm-dry_db_data`, so `down -v` still cleans a dry run.
2. **Host marker.** host-setup.md creates `/etc/gde-je-macker/production` (root-owned). The destructive dev targets `db-nuke`, `db-rebuild`, `db-reset`, `db-drop-stale` and `db-seed` refuse to run when that file exists, when `ENV=production`, when `deploy/.env` exists in the checkout, or when `DOCKER_HOST` or the current Docker context is not a local socket. The marker path and the `deploy/.env` path are fixed in the Makefile with `override`: no environment variable and no `make VAR=...` argument can change or skip them. `COMPOSE` must be exactly `docker compose` or `docker-compose` (anything else, such as `docker --context prod compose`, `docker -H ssh://vm compose` or `echo x; docker compose`, is refused; the guard and the recipe expand the same value), and `DC`, `PSQL` and `PSQL_ADMIN` are `override`, so a `make DC=...` argument or `DC` in the environment cannot replace the checked command. The selftest marker lives under `/tmp`, outside the repo. The compose project name is checked against an allow-list, case-insensitively: only `gde-je-macker` or a throwaway project matching `gdm-t*` / `gdm-qa*` is accepted, so `gdm` (production), `gdm-dry` and any other name are refused. The guard also runs inline: every destructive recipe is one shell line that starts with the guard and chains the destructive command with `&&`, so `make -i`, `-k`, `-o db-guard`, `-W` and `MAKEFLAGS=...` cannot skip it. A project name with any character outside `a-z 0-9 _ -` (space, quote, `;`) is refused before the allow-list and is shell-quoted in the compose command. Limit: a `unix://` socket that is SSH-tunneled to the production Docker looks local, so on such a setup only the host marker protects production; never forward the production socket to a dev machine. `make db-guard-selftest` proves each refusal against the throwaway project `gdm-t-guardselftest` with `COMPOSE=false` (the selftest also accepts exactly `echo SENTINEL`; no docker command runs, the dev project and volume are never named); it is part of `make deploy-selftest`.
3. **Script guards.** `deploy/migrate.sh` only creates the schema in an empty database and never drops anything. `deploy/restore-test.sh` may drop only databases matching `^restore_test_[0-9]+$` (it checks the name before the DROP). `make deploy-selftest` greps `deploy/*.sh` and `deploy/systemd/*` (and fails if one of the expected files is missing) for `down -v`, `volume rm`, `DROP DATABASE` (other than that one line), `TRUNCATE` and similar.
4. **Backups.** Nightly encrypted `pg_dump` off the VM, with a monthly restore test (see Backups).

The one deliberate way to delete the live database, if it is ever needed: take a fresh backup and run a restore test, stop the stack (`docker compose -f deploy/compose.yml down`), then remove the volume by hand with `docker volume rm gdm_pgdata`, typing the name yourself on the VM. No script or make target does this.

## Local dry run

Run this before renting a VM. Never run it against the shared dev database container. Needs Docker Compose 2.24 or newer (`compose.dev.yml` uses `!override`); check with `docker compose version`.

Artifacts: the throwaway `deploy/.env` is gitignored (`.env`). Put everything else in a temp dir (`D=$(mktemp -d)`; use `$D/root.crt` and `$D/key.txt` below) and delete it at the end. `*.key`, `key.txt` and `root.crt` in the repo root are gitignored as a safety net.

1. Create a throwaway `deploy/.env` (gitignored; delete it afterwards): `ENV=dryrun` (the scripts accept `COMPOSE_OVERRIDE` only when `ENV=dryrun` is set explicitly; `compose.dev.yml` still runs the server in production mode), `SITE_DOMAIN=localhost`, `POSTGRES_PASSWORD`, `POSTGRES_APP_PASSWORD` (letters and digits, 16+), `CHIP_HMAC_KEY` and `PUSH_TOPIC_KEY` (`openssl rand -hex 32` each), a real VAPID pair (`cd server && go run ./cmd/vapid-keygen`; the server will not start without it), dummy `S3_*` values, and `COMPOSE_OVERRIDE=deploy/compose.dev.yml` (makes the scripts use the dev override too).
2. `deploy/compose.dev.yml` is a dev-only override: it renames the project to `gdm-dry` (so volumes never collide), makes the db volume an ordinary throwaway one (production's `gdm_pgdata` is external and needs no creating here) and publishes ports on 127.0.0.1 from `DEV_HTTP_PORT`/`DEV_HTTPS_PORT` (default 8080/8443; set 80/443 if free, because Caddy's http->https redirect assumes the standard ports). Start: `docker compose -f deploy/compose.yml -f deploy/compose.dev.yml up -d --build`, then `make deploy-migrate`. A second `make deploy-migrate` must fail with "schema already exists" and change nothing.
3. Copy Caddy's local root: `docker compose -f deploy/compose.yml -f deploy/compose.dev.yml cp caddy:/data/caddy/pki/authorities/local/root.crt "$D/root.crt"`, then `make deploy-verify URL=https://localhost CACERT="$D/root.crt" SKIP_PORT_CHECKS=1`.
4. Backup and restore: create an age pair (`age-keygen -o "$D/key.txt"`), put the public key in `BACKUP_AGE_RECIPIENT`, point `BACKUP_S3_*` at a local S3 (MinIO, or any stand-in; set `AWS_BIN`/`AGE_BIN` if `aws`/`age` are not on PATH), then `make deploy-backup` and `make deploy-restore-test AGE_IDENTITY="$D/key.txt"`.
5. Check the logs of the dry-run stack hold no client IPs: `docker compose -f deploy/compose.yml -f deploy/compose.dev.yml logs --no-log-prefix caddy | bash deploy/count-log-ips.sh` must print 0 (the project is `gdm-dry` through `compose.dev.yml`; the plain `-f deploy/compose.yml` would read a different, empty project). First run `make deploy-selftest` once: it feeds IPv4 and IPv6 samples (`fe80::1`, `::1`, `2001:db8::5`) to the same pattern and must print OK, so a 0 is not a vacuous pass. The script also exits 1 with a warning when it reads no lines at all (for example when `docker compose logs` failed), so an empty result is never a pass. Then clean up: `docker compose -f deploy/compose.yml -f deploy/compose.dev.yml down -v`, delete `deploy/.env` and `rm -rf "$D"`.

6. Upload one real photo (story 066; `verify.sh` does not cover it). Use a JPEG with GPS EXIF and `PHOTO_STORAGE=disk` with a throwaway tmpfs for `PHOTO_DIR` in an extra override file (do NOT add a `/tmp` there: the server service must bring its own, or the bug is hidden). Send `POST /api/v1/photos` (multipart, field per `docs/api/openapi.yaml`) through `https://localhost`, expect 201 (not 503 `uploads_unavailable`), attach the photo to a post, fetch it back and check it holds no EXIF (`exiftool` shows no GPS). The server log must not contain "upload spool directory refused"; in production mode the server refuses to start when the spool folder is unusable, so a missing `/tmp` tmpfs shows up as a crash loop.

Only the real VM (from another machine) can check: a certificate from a public CA, the closed-port checks (5432 and 8080 are skipped locally because a dev Postgres may listen on the host), the firewall, and the pmtiles Range check (skipped until `web/tiles/serbia.pmtiles` is copied there).

## Secrets (`deploy/.env`)

```
cp .env.example deploy/.env
chmod 600 deploy/.env
```

Owner: the `deploy` user (it runs compose and the backup timer). The file is gitignored. Fill in:

- `ENV=production` (compose hard-codes `ENV: production` for the server, so this value cannot weaken it; the scripts read it), `SITE_DOMAIN`, `POSTGRES_PASSWORD` (`openssl rand -hex 24`, the owner role `macker`: db container, migrate, backup, restore) and `POSTGRES_APP_PASSWORD` (a different `openssl rand -hex 24`, letters and digits only, for the role `macker_app` the server connects as).
- `CHIP_HMAC_KEY` (`openssl rand -hex 32`, 64 characters; the server requires at least 32 bytes).
- `PUSH_TOPIC_KEY` (`openssl rand -hex 32`; at least 32 bytes; keys the opaque `Topic` header of alert pushes, ADR 0009).
- `S3_*` for photos (`PHOTO_STORAGE` defaults to `s3` in compose).
- `VAPID_PUBLIC_KEY`, `VAPID_PRIVATE_KEY`, `VAPID_SUBJECT` (generate with `cd server && go run ./cmd/vapid-keygen`, on your own machine; see `docs/push.md`).
- `ALERTS_OPT_IN` (default `true`, needs the VAPID keys): shows the alerts bell in the web app and runs the alert fan-out (ADR 0009), which pushes an approved post to devices near it and, for a lost pet, once more to a wider ring after 24 h. Set `false` to switch both off; alert jobs that waited more than 12 hours are dropped, so turning it back on never sends old news. The radius table is built into the binary (a copy of `config/radius.yaml`).
- `ANTHROPIC_API_KEY` (moderation, ADR 0008; the server refuses to start in production without it). `MODERATION_CONFIG` is optional and normally left empty (the server uses the settings built into the binary).
- `ADMIN_TOKEN_HASH`, `ADMIN_BASIC_AUTH_HASH` and optionally `ADMIN_BASIC_AUTH_USER` (see Admin review page).
- `BACKUP_*` (see Backups).

What the server enforces when `ENV=production` (read from `server/internal/config` and `server/internal/storage`): it refuses to start without `DATABASE_URL` (compose builds it from `POSTGRES_APP_PASSWORD`), `CHIP_HMAC_KEY` and `PUSH_TOPIC_KEY` (each at least 32 bytes, and not the public dev key), and all three `VAPID_*` values, `ANTHROPIC_API_KEY` and `ADMIN_TOKEN_HASH` (64 hex characters; a malformed value is refused in every environment). It refuses incomplete S3 settings only when `PHOTO_STORAGE=s3` (all five `S3_*`), and refuses an `http://` `S3_ENDPOINT` unless `ENV` is explicitly `development` or `test` (https or a bare host name only; `backup.sh` and `restore-test.sh` apply the same rule to `BACKUP_S3_ENDPOINT`). It does NOT enforce that `PHOTO_STORAGE` is `s3` (default is disk, which would fail on the read-only container, so compose defaults it to `s3`), does not check that `SITE_DOMAIN` or `BACKUP_*` exist (compose and the scripts check those), and accepts any value for `POSTGRES_PASSWORD` (compose requires it to be non-empty).

## Admin review page

The owner approves or rejects held posts and held private messages at `https://<domain>/admin/`, from a phone. The page is not linked from the app, never indexed (`X-Robots-Tag: noindex`), never cached (`Cache-Control: no-store`) and cannot be framed. Two locks, both needed:

1. **Caddy password** (`basic_auth` on `/admin*` and `/api/v1/admin/*`). Make a bcrypt hash (the password never goes in a file):
   ```
   docker run --rm -it caddy:2.11.9-alpine caddy hash-password
   ```
   Put it in `deploy/.env` in SINGLE quotes, because it contains `$`: `ADMIN_BASIC_AUTH_HASH='$2a$14$...'`. Single quotes are literal: paste the hash exactly as printed, do not double the `$` (unquoted, compose would read `$14` and the rest as variables and cut the hash short; `$$` escaping is only for unquoted values). Check with `docker compose -f deploy/compose.yml config`: the caddy value is shown with `$` doubled, which is compose's own output escaping. Optional `ADMIN_BASIC_AUTH_USER` (default `admin`). compose and Caddy refuse to start without the hash.
2. **Admin token** (checked by the Go server, header `X-Admin-Token`). Make a long random token, keep it in your password manager, and put only its SHA-256 in `deploy/.env`:
   ```
   T=$(openssl rand -hex 24); echo "$T"; printf %s "$T" | shasum -a 256
   ```
   `ADMIN_TOKEN_HASH=<the 64 hex characters>`. The server refuses to start in production if it is not exactly 64 hex characters or is the hash of an obvious token (empty, `admin`, `password`, `token`, `changeme`). A hash cannot show how strong the token is, so make it only with the command above (`openssl rand -hex 24`) and never pick one yourself. The page asks for the token once and keeps it in `sessionStorage` (gone when the tab closes).

The server limits admin routes to 30 requests per minute per client, and blocks a client for 15 minutes after 5 wrong tokens within 15 minutes (counters live in memory, keyed by a salted hash of the address; no address is stored or logged). Logs carry only the action and the verdict, never post or message ids, post text or notes.

To rotate either secret, change the value in `deploy/.env` and run `docker compose -f deploy/compose.yml up -d` (the token needs a server restart; the password a Caddy restart; compose does both when the values changed). Locally (`ENV=development`) leave `ADMIN_TOKEN_HASH` empty to switch the admin API off, or set it to try the page against the local server.

## First deploy

1. DNS: point an A/AAAA record for `SITE_DOMAIN` at the VM. Ports 80 and 443 must be open (certificate issuance uses them).
2. Basemap: the map needs `web/tiles/serbia.pmtiles` (not in git). Build it with `make tiles` on your machine and copy it to `/opt/gde-je-macker/web/tiles/` on the VM (for example with `scp`). Without it the map shows its "tiles not built" message; everything else works.
3. Create the database volume, once (the compose file declares it `external`, so `up` fails with "volume gdm_pgdata declared as external, but could not be found" without this; host-setup.md step 6 already does it): `docker volume create gdm_pgdata`. Then build and start the database first:
   ```
   docker compose -f deploy/compose.yml build server
   docker compose -f deploy/compose.yml up -d db
   ```
4. Create the schema (once):
   ```
   bash deploy/migrate.sh
   ```
   (`make deploy-migrate` does the same.) It applies `migrations/0001_init.sql` in one transaction. That file also creates the role `macker_app` (LOGIN, no superuser, no CREATEDB/CREATEROLE) with only SELECT/INSERT/UPDATE/DELETE on the app tables and USAGE on their sequences, and revokes CREATE on the `public` schema from everyone. The file cannot know the password, so the role starts without one (nobody can log in), and `migrate.sh` then sets `POSTGRES_APP_PASSWORD` on it (sent on stdin, never on a command line). Why not a Postgres init script: those run only when the data directory is empty, would need the app password inside the db container, and would leave the role out of the one schema file the tests and CI use. After the first deploy, every new migration that adds a table or sequence must include its own `GRANT SELECT, INSERT, UPDATE, DELETE` (tables) or `GRANT USAGE` (sequences) to `macker_app`; nothing is granted automatically, and the server fails on the new table without it. The migration also revokes TEMPORARY on the database from PUBLIC. The script refuses a missing, non-alphanumeric or shorter-than-16 password before changing anything. If the role ever has to be created in a fresh cluster by hand (disaster restore): run the "macker_app" block of the migration, then `ALTER ROLE macker_app PASSWORD '...'`. It is safe to re-run: if the table `posts` already exists it stops with an error and changes nothing. It never drops anything. Until the first production deploy there is one migration file; after it, every schema change is a new `000N_*.sql` file and applying it needs its own command (add it to this script when the first one exists).
5. Start everything: `docker compose -f deploy/compose.yml up -d`
6. Verify from ANOTHER machine (so the closed-port checks mean something): `make deploy-verify URL=https://<domain>`.
7. Install the backup timer (see Backups) and run one backup and one restore test.

## Update deploy

```
cd /opt/gde-je-macker
git fetch origin && git checkout <release-commit-or-main> && git pull --ff-only
export SERVER_TAG=$(git rev-parse --short HEAD)
echo "SERVER_TAG=$SERVER_TAG" >> deploy/.env     # or edit the existing line
docker compose -f deploy/compose.yml build server
docker compose -f deploy/compose.yml up -d
docker compose -f deploy/compose.yml up -d --force-recreate caddy   # when deploy/Caddyfile changed
make deploy-verify URL=https://<domain>
```

`deploy/Caddyfile` is mounted into caddy as a single file. A `git pull` that replaces the file (new inode) may not reach the running container, and `up -d` does not recreate caddy because the compose file did not change. So when `git diff <old-commit> HEAD -- deploy/Caddyfile` is not empty, run the `--force-recreate caddy` line above (certificates survive: they live in the `caddy_data` volume). Not checked in a dry run yet; the extra recreate is harmless.

Take a backup first when the update changes the schema (`bash deploy/backup.sh`). Migrations: the schema is created by `bash deploy/migrate.sh` only on an empty database. After the first deploy, new migration files must be applied by hand with `psql` inside the `db` container before `up -d`, and the story that adds one updates this page. Static files in `web/` are served straight from the checkout, so `git pull` is the web deploy (the `no-cache` headers make browsers revalidate).

## Rollback

Images are tagged with the commit (`gdm-server:<SERVER_TAG>`). To go back:

```
git checkout <previous-commit>
# set SERVER_TAG in deploy/.env to the previous tag, if that image still exists locally, else rebuild
docker compose -f deploy/compose.yml build server
docker compose -f deploy/compose.yml up -d
make deploy-verify URL=https://<domain>
```

A rollback never reverses a schema change. If a bad migration ran, restore the last backup instead (below) into a fresh database.

## Backups

`bash deploy/backup.sh` runs nightly (02:30 UTC) from a systemd timer: `pg_dump -Fc`, encrypted with `age` to the public key in `BACKUP_AGE_RECIPIENT`, uploaded to `backups/daily/` (and `backups/weekly/`, the first successful backup of each week, so a missed night does not lose the week). It keeps 14 daily and 8 weekly copies. No plaintext dump is written to disk. Use a separate bucket and credentials from the photo bucket. **Required host-setup step:** turn on object lock (or versioning with a lifecycle rule that keeps non-current versions) on the backups bucket, with a retention of at least 8 weeks. Without it the VM's own backup key can delete every backup, so a compromised VM could wipe them. Check it is on before the first production backup (`deploy/host-setup.md`). `backup.sh` refuses an `http://` `BACKUP_S3_ENDPOINT`.

Failure and silence alerts (no paid service):
- A failed run starts `gdm-backup-failed.service` (`OnFailure=`), which writes a `BACKUP FAILED` line at priority `crit` to the journal: `journalctl -t gdm-backup-failed`.
- A dead-man check catches what `OnFailure=` cannot (timer stopped, VM down): create a free check at healthchecks.io (period 1 day, grace a few hours), put its https ping URL in `BACKUP_HEALTHCHECK_URL` (optional). `backup.sh` pings it only after a fully successful run, and healthchecks.io emails you when the pings stop.

Set up (once):

```
# on your own machine, keep the private key offline (password manager, USB stick):
age-keygen -o gdm-backup-key.txt      # prints the public key "age1..."; put that in BACKUP_AGE_RECIPIENT
# on the VM:
sudo cp deploy/systemd/gdm-backup.service deploy/systemd/gdm-backup-failed.service deploy/systemd/gdm-backup.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now gdm-backup.timer
systemctl list-timers gdm-backup.timer
sudo systemctl start gdm-backup.service    # run one now
journalctl -u gdm-backup.service -n 20
```

The unit files assume user `deploy` and path `/opt/gde-je-macker`; edit them if yours differ.

Restore test (do it monthly, and once before launch). The private key is not on the VM. Best: run the test from your own machine (it needs a checkout, Docker and SSH access to the VM's Docker, or a local copy of the stack). Otherwise copy the key to the VM only for this run and delete it right after (`shred -u`); never leave it there:

```
AGE_IDENTITY=/path/to/gdm-backup-key.txt bash deploy/restore-test.sh
```

It downloads the latest daily backup, decrypts it straight into `pg_restore` (no plaintext on disk), restores it into a throwaway database (`restore_test_<pid>`, dropped at the end), prints row counts, and fails if tables are missing. The live database is untouched.

Real disaster restore: stop `server`, create an empty database, `pg_restore --no-owner -d macker` into it from the decrypted dump, start `server`, run `make deploy-verify`.

## Logs

- Caddy logs go to stdout as JSON with the client IP, port and all request headers deleted, for both the access log and the global default logger (which carries the `http.log.error` entries). No line Caddy writes has a client IP, so there is nothing to expire. Check after deploy: `docker compose -f deploy/compose.yml logs --no-log-prefix caddy | bash deploy/count-log-ips.sh` must print 0 (it catches raw IPv4 and IPv6 addresses, including short forms like `::1`, not only the `remote_ip` field; the pattern lives only in that script). The query string is dropped too (the path only is logged): after "near me" the map bbox is centred on the device, so a logged bbox would be a device location.
- `backup.sh` and `restore-test.sh` read only the values they need from `deploy/.env` (the `BACKUP_*` ones and a few optional settings), not the whole file, so the database, admin and API secrets never reach `aws`, `age` or `docker` as environment variables.
- Production serves only what the app needs from `web/`: `fixtures/`, `tests/`, `tools/`, `README.md` and the vendor checksum file answer 404 (Caddyfile `@devonly`), so `?mock=1` has no data to load.

## Accepted risks

- Caddy runs as root inside its container (A4-L7): it needs to own `/data` and bind 80/443; every capability except `NET_BIND_SERVICE` is dropped, the filesystem is read-only and `no-new-privileges` is set. A non-root Caddy would add little on top of that.
- No throttle on the admin `basic_auth` at the edge (A4-L9): the password is a bcrypt hash, and the server's own lockout (5 wrong admin tokens in 15 minutes blocks the client for 15 minutes) covers the second lock.
- The Go server logs without bodies, query strings, paths or client addresses.
- Docker rotates container logs: `json-file`, 10 MB x 3 files per container. Read them with `docker compose -f deploy/compose.yml logs --tail 100 server`.

## Content Security Policy

`default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; worker-src 'self' blob:; child-src 'self' blob:; manifest-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; upgrade-insecure-requests`

The web app has no inline scripts or styles and no external origins, so no `unsafe-inline` is needed. `blob:` is needed for MapLibre's tile worker (`worker-src`) and for photo previews (`img-src`); `data:` for the inline favicon. If you add a new feature that needs another origin, change `deploy/Caddyfile` in the same PR. If the map or a form misbehaves after deploy, open the browser console first: a blocked request names the directive.

## Key rotation

- `VAPID_*`: see `docs/push.md`. Rotating them invalidates existing push subscriptions (devices must re-subscribe).
- `CHIP_HMAC_KEY`: it cannot be rotated without losing chip matches. Stored microchip hashes were computed with the old key, and the original numbers are not kept, so they cannot be re-hashed. Treat it as permanent; back it up in a password manager.
- `POSTGRES_PASSWORD`: change it with `ALTER USER macker PASSWORD '...'` inside the `db` container, then update `deploy/.env` and `docker compose -f deploy/compose.yml up -d`. Changing only the env var does not change an existing database.
- `POSTGRES_APP_PASSWORD`: same way, with `ALTER ROLE macker_app PASSWORD '...'` (letters and digits only), then update `deploy/.env` and run `up -d` so the server restarts with the new URL.
- S3 and backup keys: create new keys at the provider, update `deploy/.env`, `up -d` (and nothing to do for the timer, it reads the file on each run), then revoke the old keys.
- Age backup key: generate a new pair, put the new public key in `BACKUP_AGE_RECIPIENT`; keep the old private key until the old backups age out (8 weeks).
