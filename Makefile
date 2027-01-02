# Local database helpers. Needs Docker with either the compose plugin ("docker compose")
# or the standalone "docker-compose". Override with: make COMPOSE="docker-compose" db-up
COMPOSE ?= $(shell docker compose version >/dev/null 2>&1 && echo "docker compose" || echo "docker-compose")

# One shared Postgres (compose project "gde-je-macker"), one logical database per checkout:
# "macker" in the main checkout, "macker_wt_NNN" in a folder named wt-NNN.
# Override with: make DB_NAME=my_db db-reset
WT_NUM := $(patsubst wt-%,%,$(filter wt-%,$(notdir $(CURDIR))))
DB_NAME ?= $(if $(WT_NUM),macker_wt_$(WT_NUM),macker)
# Dev compose project and host port. Override both to try db-rebuild in a throwaway project
# without touching the shared one, e.g.:  make DB_PROJECT=gdm-throwaway DB_PORT=55432 db-rebuild
DB_PROJECT ?= gde-je-macker
DB_PORT ?= 5432
DB_URL = postgres://macker:macker@127.0.0.1:$(DB_PORT)/$(DB_NAME)?sslmode=disable
# Explicit -f and -p: COMPOSE_FILE or COMPOSE_PROJECT_NAME in the environment cannot redirect these targets.
# DB_PROJECT is shell-quoted (a single quote inside it becomes '\''), so it can never add compose arguments.
DB_PROJECT_Q = '$(subst ','\'',$(DB_PROJECT))'
# COMPOSE is shell-quoted the same way for the guard, which accepts only exact allow-listed values.
COMPOSE_Q = '$(subst ','\'',$(COMPOSE))'
# DC, PSQL, PSQL_ADMIN are "override": neither the environment nor a make argument can replace them.
override DC = $(COMPOSE) -f docker-compose.yml -p $(DB_PROJECT_Q)
override PSQL = $(DC) exec -T db psql -U macker -d $(DB_NAME) -v ON_ERROR_STOP=1 -q
# Maintenance connection (never a checkout database) for CREATE/DROP DATABASE.
override PSQL_ADMIN = $(DC) exec -T db psql -U macker -d postgres -v ON_ERROR_STOP=1 -q -t -A
export DB_PORT

# Guard for every destructive dev target (stories 054, 055). These paths are fixed with "override":
# no environment variable and no make argument (GUARD_MARKER=..., GUARD_ENV_FILE=...) can change or skip them.
# The second marker is a test-only file that db-guard-selftest creates (and removes) under /tmp, outside the repo tree.
override GUARD_MARKER := /etc/gde-je-macker/production
override GUARD_TEST_MARKER := /tmp/gde-je-macker-guard-selftest-$(notdir $(CURDIR))
override GUARD_ENV_FILE := deploy/.env

# The guard must finish before a destructive recipe starts, also under make -j.
.NOTPARALLEL:
.PHONY: run build test e2e smoke-live e2e-cleanup-test db-up db-down db-create db-migrate db-reset db-psql db-list db-drop-stale db-nuke db-rebuild db-seed db-guard db-guard-selftest tiles kosovo-data vendor test-web deploy-config deploy-volumes deploy-migrate deploy-verify deploy-plan deploy-release deploy-forced-selftest deploy-ipv6-check deploy-backup deploy-restore-test deploy-selftest deploy-build-arch

# Project rule (allow-list, case-insensitive; compose lower-cases names too): only "gde-je-macker" or a throwaway
# project matching gdm-t* / gdm-qa*. Everything else is refused, so "gdm" (production), "gdm-dry" and any other
# name starting with gdm are blocked.
# The guard is ONE shell group, and every destructive recipe starts its (single, joined) line with
# "$(GUARD) && <destructive command>". So make -i (error ignored), -o db-guard (prerequisite skipped),
# -W, -k or MAKEFLAGS=... cannot get past it: when the group fails, the destructive part of the same line never runs.
# The user-supplied project name only reaches the shell single-quoted, as $$raw.
# COMPOSE is checked first against an exact allow-list ("false" and "echo SENTINEL" exist only for the selftest and never reach docker).
# The recipe expands the same $(COMPOSE) text, so guard and command see one value.
# The project is checked next, then the host marker, ENV, Docker host and deploy/.env (the selftest relies on this order).
override GUARD = { fail() { echo "REFUSED: $$1" >&2; echo "  This target deletes data and only runs on a local dev machine." >&2; exit 1; }; \
	comp=$(COMPOSE_Q); \
	case "$$comp" in "docker compose"|"docker-compose"|"false"|"echo SENTINEL") ;; \
	  *) fail "COMPOSE='$$comp' is not allowed: only 'docker compose' or 'docker-compose' (compose rule)";; esac; \
	raw=$(DB_PROJECT_Q); \
	proj=$$(printf '%s' "$$raw" | tr '[:upper:]' '[:lower:]'); \
	case "$$proj" in \
	  "") fail "DB_PROJECT is empty (project rule)";; \
	  *[!a-z0-9_-]*) fail "DB_PROJECT='$$raw' has a character outside a-z 0-9 _ - (project rule)";; \
	  gde-je-macker) ;; \
	  gdm) fail "DB_PROJECT=$$raw is the production compose project (project rule)";; \
	  gdm-t|gdm-t[a-z0-9_-]*|gdm-qa|gdm-qa[a-z0-9_-]*) ;; \
	  *) fail "DB_PROJECT=$$raw is not allowed: only gde-je-macker, gdm-t*, gdm-qa* (project rule)";; \
	esac; \
	[ ! -e "$(GUARD_MARKER)" ] || fail "host marker $(GUARD_MARKER) exists (this is a production host)"; \
	[ ! -e "$(GUARD_TEST_MARKER)" ] || fail "test marker $(GUARD_TEST_MARKER) exists"; \
	[ "$${ENV:-}" != "production" ] || fail "ENV=production"; \
	host="$${DOCKER_HOST:-}"; \
	if [ -z "$$host" ]; then host=$$(docker context inspect --format '{{.Endpoints.docker.Host}}' 2>/dev/null) || host=""; fi; \
	case "$$host" in \
	  unix://*|npipe://*) ;; \
	  *) fail "Docker does not point at a local socket (DOCKER_HOST or context: '$$host')";; \
	esac; \
	[ ! -e "$(GUARD_ENV_FILE)" ] || fail "$(GUARD_ENV_FILE) exists in this checkout (production settings)"; }

db-guard:     ## refuse on a production host, a remote Docker or a non-dev compose project (also runs inline in every destructive target)
	@$(GUARD)

# Runs only against the throwaway project gdm-t-guardselftest with COMPOSE=false, so even a guard that
# wrongly lets a target through cannot run a docker command. Never touches gde-je-macker or its volume.
db-guard-selftest: ## prove every guard refusal fires (no docker command runs, no real dev project is named)
	@set -e; t=gdm-t-guardselftest; tm="$(GUARD_TEST_MARKER)"; made_env=0; have_env=0; \
	cleanup() { rm -f "$$tm"; if [ "$$made_env" = 1 ]; then rm -f "$(GUARD_ENV_FILE)"; fi; }; trap cleanup EXIT; \
	refuses() { n=$$1; pat=$$2; shift; shift; if out=$$("$$@" 2>&1); then echo "FAIL: $$n was not refused" >&2; exit 1; fi; \
	  echo "$$out" | grep -q '^REFUSED' || { echo "FAIL: $$n failed without a REFUSED message: $$out" >&2; exit 1; }; \
	  echo "$$out" | grep -qF -- "$$pat" || { echo "FAIL: $$n was refused for another reason (want '$$pat'): $$out" >&2; exit 1; }; echo "ok: $$n refused"; }; \
	passes() { n=$$1; shift; if [ "$$have_env" = 1 ]; then echo "skip: $$n passes (deploy/.env exists, the guard rightly refuses)"; return 0; fi; \
	  "$$@" >/dev/null 2>&1 || { echo "FAIL: $$n was refused" >&2; exit 1; }; echo "ok: $$n passes"; }; \
	noleak() { n=$$1; shift; out=$$("$$@" 2>&1) || true; \
	  rest=$$(echo "$$out" | grep -v '^REFUSED' || true); \
	  case "$$rest" in *SENTINEL*) echo "FAIL: $$n reached the destructive command: $$out" >&2; exit 1;; esac; \
	  echo "$$out" | grep -q '^REFUSED' || { echo "FAIL: $$n was not refused: $$out" >&2; exit 1; }; echo "ok: $$n refused, destructive command not reached"; }; \
	g="$(MAKE) -s db-guard COMPOSE=false DB_PROJECT=$$t"; \
	[ ! -e "$$tm" ] || { echo "FAIL: stale $$tm exists" >&2; exit 1; }; \
	[ ! -e "$(GUARD_MARKER)" ] || { echo "SKIP: this is a production host (marker exists); the guard is already refusing here" >&2; exit 0; }; \
	if [ -e "$(GUARD_ENV_FILE)" ]; then have_env=1; echo "note: $(GUARD_ENV_FILE) exists, so the checks that expect a pass are skipped"; fi; \
	passes "clean local setup" env -u ENV -u DOCKER_HOST $$g; \
	passes "project gde-je-macker" env -u ENV -u DOCKER_HOST $(MAKE) -s db-guard COMPOSE=false DB_PROJECT=gde-je-macker; \
	passes "project gdm-qa1" env -u ENV -u DOCKER_HOST $(MAKE) -s db-guard COMPOSE=false DB_PROJECT=gdm-qa1; \
	for p in gdm GDM Gdm gdm-dry GDM-DRY gdm-prod gdmx other; do \
	  refuses "project $$p" "(project rule)" $(MAKE) -s db-guard COMPOSE=false DB_PROJECT=$$p; \
	done; \
	refuses "project with a space (gdm-t1 -p gdm)" "(project rule)" $(MAKE) -s db-guard COMPOSE=false "DB_PROJECT=gdm-t1 -p gdm"; \
	refuses "project with a double quote" "(project rule)" $(MAKE) -s db-guard COMPOSE=false 'DB_PROJECT=gdm-t1"x'; \
	refuses "project with a single quote" "(project rule)" $(MAKE) -s db-guard COMPOSE=false "DB_PROJECT=gdm-t1'x"; \
	refuses "project with a semicolon" "(project rule)" $(MAKE) -s db-guard COMPOSE=false 'DB_PROJECT=gdm-t1;touch x'; \
	refuses "ENV=production" "ENV=production" env ENV=production $$g; \
	refuses "DOCKER_HOST ssh://" "local socket" env DOCKER_HOST=ssh://prod.example.test $$g; \
	refuses "DOCKER_HOST tcp://" "local socket" env DOCKER_HOST=tcp://10.0.0.1:2375 $$g; \
	if [ ! -e "$(GUARD_ENV_FILE)" ]; then touch "$(GUARD_ENV_FILE)"; made_env=1; fi; \
	refuses "deploy/.env present" "deploy/.env" env -u ENV -u DOCKER_HOST $$g; \
	refuses "GUARD_ENV_FILE=/nonexistent cannot skip deploy/.env (argument)" "deploy/.env" env -u ENV -u DOCKER_HOST $(MAKE) -s db-guard COMPOSE=false DB_PROJECT=$$t GUARD_ENV_FILE=/nonexistent; \
	refuses "GUARD_ENV_FILE=/nonexistent cannot skip deploy/.env (env)" "deploy/.env" env -u ENV -u DOCKER_HOST GUARD_ENV_FILE=/nonexistent $$g; \
	if [ "$$made_env" = 1 ]; then rm -f "$(GUARD_ENV_FILE)"; made_env=0; fi; \
	touch "$$tm"; \
	refuses "marker present" "test marker" $$g; \
	refuses "GUARD_MARKER=/nonexistent cannot skip the marker (env)" "test marker" env GUARD_MARKER=/nonexistent $$g; \
	refuses "GUARD_MARKER=/nonexistent cannot skip the marker (argument)" "test marker" $(MAKE) -s db-guard COMPOSE=false DB_PROJECT=$$t GUARD_MARKER=/nonexistent; \
	for tg in db-nuke db-rebuild db-reset db-drop-stale db-seed; do \
	  refuses "$$tg on a marked host (env)" "test marker" env GUARD_MARKER=/nonexistent $(MAKE) -s $$tg COMPOSE=false DB_PROJECT=$$t; \
	  refuses "$$tg on a marked host (argument)" "test marker" $(MAKE) -s $$tg COMPOSE=false DB_PROJECT=$$t GUARD_MARKER=/nonexistent; \
	  noleak "make -i $$tg" $(MAKE) -s -i $$tg COMPOSE='echo SENTINEL' DB_PROJECT=$$t; \
	  noleak "make -k $$tg" $(MAKE) -s -k $$tg COMPOSE='echo SENTINEL' DB_PROJECT=$$t; \
	  noleak "make -o db-guard $$tg" $(MAKE) -s -o db-guard $$tg COMPOSE='echo SENTINEL' DB_PROJECT=$$t; \
	  noleak "make -W db-guard $$tg" $(MAKE) -s -W db-guard $$tg COMPOSE='echo SENTINEL' DB_PROJECT=$$t; \
	  noleak "MAKEFLAGS=-i $$tg" env MAKEFLAGS=-i $(MAKE) -s $$tg COMPOSE='echo SENTINEL' DB_PROJECT=$$t; \
	  noleak "MAKEFLAGS=-io db-guard $$tg" env 'MAKEFLAGS=-i -o db-guard' $(MAKE) -s $$tg COMPOSE='echo SENTINEL' DB_PROJECT=$$t; \
	done; \
	for c in 'docker --context x compose' 'docker -H ssh://vm compose' 'echo SENTINEL; docker compose' 'docker compose -p gdm'; do \
	  refuses "COMPOSE='$$c' (argument)" "(compose rule)" $(MAKE) -s db-guard "COMPOSE=$$c" DB_PROJECT=$$t; \
	  refuses "COMPOSE='$$c' (env)" "(compose rule)" env "COMPOSE=$$c" $(MAKE) -s db-guard DB_PROJECT=$$t; \
	  for tg in db-nuke db-rebuild db-reset db-drop-stale db-seed; do \
	    noleak "COMPOSE='$$c' $$tg (argument)" $(MAKE) -s $$tg "COMPOSE=$$c" DB_PROJECT=$$t; \
	    noleak "COMPOSE='$$c' $$tg (env)" env "COMPOSE=$$c" $(MAKE) -s $$tg DB_PROJECT=$$t; \
	  done; \
	done; \
	for tg in db-nuke db-rebuild db-reset db-drop-stale db-seed; do \
	  for v in DC PSQL PSQL_ADMIN; do \
	    noleak "$$v override ignored by $$tg (argument)" $(MAKE) -s $$tg "$$v=echo SENTINEL -p gdm" COMPOSE='echo SENTINEL' DB_PROJECT=gdm; \
	    noleak "$$v override ignored by $$tg (env)" env "$$v=echo SENTINEL -p gdm" $(MAKE) -s $$tg COMPOSE='echo SENTINEL' DB_PROJECT=gdm; \
	  done; \
	done; \
	echo "OK: db guard selftest passed"

db-up:        ## start Postgres+PostGIS (builds deploy/db) and wait until it accepts connections
	$(DC) up -d --build
	@echo "waiting for Postgres..."
	@for i in $$(seq 1 40); do \
	  $(DC) exec -T db pg_isready -U macker -d macker >/dev/null 2>&1 && echo "ready" && exit 0; \
	  sleep 2; \
	done; echo "Postgres did not become ready" >&2; exit 1

db-down:      ## stop the database (data is kept)
	$(DC) down

db-create:    ## create $(DB_NAME) if it does not exist
	@test -n "$(DB_NAME)" || { echo "DB_NAME is empty" >&2; exit 1; }
	@$(PSQL_ADMIN) -c "SELECT 1 FROM pg_database WHERE datname = '$(DB_NAME)'" | grep -q 1 \
	  || { echo "creating database $(DB_NAME)"; $(PSQL_ADMIN) -c 'CREATE DATABASE "$(DB_NAME)"'; }

db-migrate: db-create  ## apply the "Up" section of every migration to $(DB_NAME), in order
	@for f in migrations/*.sql; do \
	  echo "applying $$f to $(DB_NAME)"; \
	  sed -n '/-- +goose Up/,/-- +goose Down/p' $$f | sed '/-- +goose/d' | $(PSQL) || exit 1; \
	done
	@# Dev only: the migration creates macker_app without a password; give it the fixed dev one (production: deploy/migrate.sh).
	@$(PSQL) -c "ALTER ROLE macker_app PASSWORD 'macker_app'"

db-seed: db-guard  ## load fake dev data (migrations/dev/seed.sql) into $(DB_NAME); safe to repeat
	@$(GUARD) && { test -n "$(DB_NAME)" || { echo "DB_NAME is empty" >&2; exit 1; }; } && \
	  echo "seeding $(DB_NAME) from migrations/dev/seed.sql" && \
	  $(PSQL) < migrations/dev/seed.sql

db-reset: db-guard  ## drop and re-create ONLY $(DB_NAME), then migrate
	@$(GUARD) && { test -n "$(DB_NAME)" || { echo "refusing to drop: DB_NAME is empty" >&2; exit 1; }; } && \
	  $(MAKE) db-up && \
	  echo "dropping database $(DB_NAME)" && \
	  $(PSQL_ADMIN) -c 'DROP DATABASE IF EXISTS "$(DB_NAME)" WITH (FORCE)' && \
	  $(MAKE) db-migrate

db-psql:      ## open a psql shell on $(DB_NAME)
	$(DC) exec db psql -U macker -d $(DB_NAME)

db-list:      ## list the per-worktree databases (macker_wt_*)
	@$(PSQL_ADMIN) -c "SELECT datname FROM pg_database WHERE datname LIKE 'macker\_wt\_%' ORDER BY 1"

db-drop-stale: db-guard ## drop macker_wt_NNN databases whose ../wt-NNN folder no longer exists
	@$(GUARD) && for d in $$($(PSQL_ADMIN) -c "SELECT datname FROM pg_database WHERE datname LIKE 'macker\_wt\_%'" | tr -d '\r'); do \
	  n=$${d#macker_wt_}; \
	  if [ -d "../wt-$$n" ]; then echo "keeping $$d (../wt-$$n exists)"; \
	  else echo "dropping $$d"; $(PSQL_ADMIN) -c "DROP DATABASE IF EXISTS \"$$d\" WITH (FORCE)" || exit 1; fi; \
	done

# Kept as the low-level step (db-rebuild calls it); run it alone to wipe without rebuilding.
db-nuke: db-guard  ## DANGER: delete the dev container AND volume of project $(DB_PROJECT), every checkout's data
	@$(GUARD) && \
	  echo "DELETING compose project $(DB_PROJECT_Q): its containers and its volume." >&2 && \
	  echo "Every checkout's database in that Postgres is lost." >&2 && \
	  $(DC) down -v --remove-orphans

db-rebuild: db-guard  ## wipe the dev DB (container + volume), rebuild the image, start, migrate $(DB_NAME), seed
	@$(GUARD) && \
	  echo "db-rebuild: removing project $(DB_PROJECT_Q) and its volume (host port $(DB_PORT))" && \
	  $(MAKE) db-nuke && \
	  $(MAKE) db-up && \
	  $(MAKE) db-migrate && \
	  $(MAKE) db-seed && \
	  echo "db-rebuild done: '$(DB_NAME)' is migrated and seeded. In other checkouts run: make db-migrate db-seed"

# nodynamic drops purego and the host-libwebp loader of gen2brain/webp (ADR 0004).
run:          ## run the API server locally against $(DB_NAME) (needs make db-up)
	cd server && ENV=development DATABASE_URL="$(DB_URL)" go run -tags nodynamic ./cmd/server

build:        ## build the static server binary into server/bin/server
	cd server && CGO_ENABLED=0 go build -tags nodynamic -o bin/server ./cmd/server

test:         ## go vet + go test against $(DB_NAME)
	cd server && TEST_DATABASE_URL="$(DB_URL)" DATABASE_URL="$(DB_URL)" go vet -tags nodynamic ./... && TEST_DATABASE_URL="$(DB_URL)" DATABASE_URL="$(DB_URL)" go test -tags nodynamic ./...

# --- Self-hosted basemap (story 010, see docs/map.md) ---
MAPLIBRE_VERSION ?= 4.7.1
PMTILES_JS_VERSION ?= 3.2.0
QRCODE_VERSION ?= 2.0.4
# Commit of protomaps/basemaps-assets (from git ls-remote, 30 Nov 2026).
ASSETS_REF ?= 028c18f713baecad011301ff7a69acc39bcc2ae7
ASSETS_URL = https://raw.githubusercontent.com/protomaps/basemaps-assets/$(ASSETS_REF)
# Font stacks used by web/assets/style/light.json (underscore instead of space in the loop below).
GLYPH_FONTS = Noto_Sans_Regular Noto_Sans_Medium Noto_Sans_Italic
GLYPH_RANGES = 0-255 256-511 512-767 1024-1279 1280-1535 7680-7935 8192-8447
# Pinned Protomaps daily build and the Serbia bbox (keep in sync with MAP.maxBounds in web/js/config.js).
PM_BUILD ?= 20261129
PM_URL ?= https://build.protomaps.com/$(PM_BUILD).pmtiles
TILES_BBOX ?= 18.5,42.1,23.1,46.3
TILES_MAXZOOM ?= 15

tiles:        ## extract Serbia from a pinned Protomaps build into web/tiles/serbia.pmtiles (needs the pmtiles CLI)
	@command -v pmtiles >/dev/null || { echo "pmtiles CLI not found: https://docs.protomaps.com/pmtiles/cli" >&2; exit 1; }
	@mkdir -p web/tiles
	pmtiles extract "$(PM_URL)" web/tiles/serbia.pmtiles --bbox=$(TILES_BBOX) --maxzoom=$(TILES_MAXZOOM)
	@ls -l web/tiles/serbia.pmtiles

kosovo-data:  ## rebuild web/data/kosovo-names.json, kosovo-area.js, disputed-borders.geojson from OpenStreetMap (one Overpass request, story 068)
	node web/tools/gen-kosovo.mjs

vendor:       ## download pinned MapLibre, pmtiles JS and glyphs; verify web/vendor/SHA256SUMS
	@# Download into a temp folder shaped like web/, verify there, and only then move the files into web/.
	@set -e; T=$$(mktemp -d); trap 'rm -rf "$$T"' EXIT; \
	mkdir -p "$$T/vendor/qrcode" "$$T/assets/fonts"; \
	curl -fsSL -o "$$T/vendor/maplibre-gl.js"  https://unpkg.com/maplibre-gl@$(MAPLIBRE_VERSION)/dist/maplibre-gl.js; \
	curl -fsSL -o "$$T/vendor/maplibre-gl.css" https://unpkg.com/maplibre-gl@$(MAPLIBRE_VERSION)/dist/maplibre-gl.css; \
	curl -fsSL -o "$$T/vendor/pmtiles.js"      https://unpkg.com/pmtiles@$(PMTILES_JS_VERSION)/dist/pmtiles.js; \
	curl -fsSL -o "$$T/vendor/qrcode/qrcode.mjs" https://unpkg.com/qrcode-generator@$(QRCODE_VERSION)/dist/qrcode.mjs; \
	for f in $(GLYPH_FONTS); do n=$$(echo $$f | tr _ ' '); u=$$(echo $$f | sed 's/_/%20/g'); mkdir -p "$$T/assets/fonts/$$n"; \
	  for r in $(GLYPH_RANGES); do \
	    curl -fsSL -o "$$T/assets/fonts/$$n/$$r.pbf" "$(ASSETS_URL)/fonts/$$u/$$r.pbf"; \
	  done; \
	done; \
	if [ -s web/vendor/SHA256SUMS ]; then \
	  cp web/vendor/SHA256SUMS "$$T/vendor/SHA256SUMS"; \
	  (cd "$$T" && shasum -a 256 -c vendor/SHA256SUMS); \
	else \
	  (cd "$$T" && { find vendor -type f ! -name SHA256SUMS; find assets -name '*.pbf'; } | LC_ALL=C sort | tr '\n' '\0' | xargs -0 shasum -a 256 > vendor/SHA256SUMS); \
	  echo "recorded vendor/SHA256SUMS (first run): review and commit it"; \
	fi; \
	mkdir -p web/vendor web/assets; \
	cp -R "$$T/vendor/." web/vendor/; \
	cp -R "$$T/assets/." web/assets/

test-web:     ## JS unit tests (node:test, no npm packages)
	node web/tools/run-tests.mjs

# --- Browser tests (story 092, ADR 0012, docs/testing.md) ---
# Starts a throwaway stack (compose project gdm-t-e2e-*, free ports), runs the tests in a real browser, removes the stack.
# Extra Playwright arguments: make e2e E2E_ARGS="--grep 088". Nothing here touches the dev database or production.
e2e:          ## browser tests on a throwaway stack (real Caddy + server + database, fake AI and push)
	cd e2e && npm ci --ignore-scripts && node run.mjs $(E2E_ARGS)

SMOKE_URL ?= https://gdejemacker.rs
smoke-live:    ## story 093: read-only look at the LIVE site in a real browser: make smoke-live [SMOKE_URL=https://host]
	cd e2e && npm ci --ignore-scripts && SMOKE_URL="$(SMOKE_URL)" node live/run.mjs $(SMOKE_ARGS)

e2e-cleanup-test: ## proves that a browser-test run leaves no container, network or volume (failing run, SIGTERM, old leftovers)
	cd e2e && npm ci --ignore-scripts && node --test selftest-cleanup.mjs

# --- Production deploy on one VM (story 044, see docs/deploy.md) ---
deploy-config: ## validate deploy/compose.yml (needs deploy/.env or the variables in the environment)
	docker compose -f deploy/compose.yml config --quiet

deploy-migrate: ## first deploy only: apply migrations/0001_init.sql to the empty production DB
	bash deploy/migrate.sh

deploy-verify: ## post-deploy checks: make deploy-verify URL=https://example.org
	@test -n "$(URL)" || { echo "usage: make deploy-verify URL=https://<domain>" >&2; exit 1; }
	bash deploy/verify.sh "$(URL)"

deploy-plan: ## on the VM: check a release without changing anything: make deploy-plan SHA=<40-hex commit on origin/main>
	@test -n "$(SHA)" || { echo "usage: make deploy-plan SHA=<full 40-character commit id>" >&2; exit 1; }
	bash deploy/deploy.sh --check-only "$(SHA)"

deploy-release: ## on the VM: manual deploy or rollback: make deploy-release SHA=<commit>  (older commit: add OLDER=1)
	@test -n "$(SHA)" || { echo "usage: make deploy-release SHA=<full 40-character commit id> [OLDER=1]" >&2; exit 1; }
	bash deploy/deploy.sh $(if $(OLDER),--allow-older) "$(SHA)"

deploy-forced-selftest: ## injection tests for the forced deploy command and the commit checks (bash + git only)
	bash deploy/deploy-selftest.sh

IPV6_COMPOSE_FILE ?= deploy/compose.yml
deploy-ipv6-check: ## story 103: visitors keep their own IPv4/IPv6 address behind caddy (throwaway docker:29-dind stand-in; needs Docker)
	IPV6_COMPOSE_FILE="$(IPV6_COMPOSE_FILE)" IPV6_SWITCH_FROM="$(IPV6_SWITCH_FROM)" bash deploy/ipv6-check.sh $(IPV6_CHECK_ARGS)

deploy-backup: ## encrypted pg_dump to the backup bucket (needs deploy/.env, age, aws)
	bash deploy/backup.sh

deploy-restore-test: ## restore the latest backup into a throwaway DB: make deploy-restore-test AGE_IDENTITY=/path/key.txt
	@test -n "$(AGE_IDENTITY)" || { echo "usage: make deploy-restore-test AGE_IDENTITY=/path/to/age-key.txt" >&2; exit 1; }
	bash deploy/restore-test.sh

# The default "docker" driver cannot build several platforms at once, so this uses (and creates once)
# a docker-container builder. Nothing is pushed or loaded; the build only has to succeed.
ARCH_BUILDER ?= gdm-multiarch
deploy-build-arch: ## check that deploy/db and server build for amd64 and arm64 (buildx, no push, no load)
	@docker buildx inspect $(ARCH_BUILDER) >/dev/null 2>&1 || docker buildx create --name $(ARCH_BUILDER) --driver docker-container
	docker buildx build --builder $(ARCH_BUILDER) --platform linux/amd64,linux/arm64 deploy/db
	docker buildx build --builder $(ARCH_BUILDER) --platform linux/amd64,linux/arm64 -f server/Dockerfile .

CADDY_IMAGE = $(shell sed -n 's/^ *image: *\(caddy:[^ ]*\).*/\1/p' deploy/compose.yml | head -n 1)

# Dummy values only, so `compose config` can render the file without a real deploy/.env.
DEPLOY_DUMMY_ENV = SITE_DOMAIN=example.test ADMIN_BASIC_AUTH_HASH=x POSTGRES_PASSWORD=x POSTGRES_APP_PASSWORD=x CHIP_HMAC_KEY=x PUSH_TOPIC_KEY=x ANTHROPIC_API_KEY=x ADMIN_TOKEN_HASH=x

deploy-volumes: ## show the rendered volumes of the production stack and of the gdm-dry dry run (dummy env)
	@echo "--- production (deploy/compose.yml)"; env $(DEPLOY_DUMMY_ENV) docker compose -f deploy/compose.yml config 2>&1 | sed -n '/^volumes:/,$$p'
	@echo "--- dry run (+ deploy/compose.dev.yml)"; env $(DEPLOY_DUMMY_ENV) docker compose -f deploy/compose.yml -f deploy/compose.dev.yml config 2>&1 | sed -n '/^volumes:/,$$p'

deploy-selftest: ## self-test the log IP detector, caddy config, DB-wipe protections (volume, scripts) and the db guard
	bash deploy/count-log-ips.sh --selftest
	@test -n "$(CADDY_IMAGE)" || { echo "caddy image not found in deploy/compose.yml" >&2; exit 1; }
	docker run --rm -v "$(CURDIR)/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" \
	  -e SITE_DOMAIN=example.test -e ADMIN_BASIC_AUTH_USER=admin \
	  -e 'ADMIN_BASIC_AUTH_HASH=$$2a$$14$$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyz01234' \
	  $(CADDY_IMAGE) caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
	@# Story 065: REDIRECT_DOMAINS unset, empty, with several hosts (space or comma separated, punycode, http://) and bad values.
	@# Compares the exact set of host names the adapted config answers for; the fixed name under .invalid needs no certificate.
	@set -u; fails=0; \
	hosts() { docker run --rm -v "$(CURDIR)/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" \
	  -e SITE_DOMAIN=example.test -e ADMIN_BASIC_AUTH_USER=admin \
	  -e 'ADMIN_BASIC_AUTH_HASH=$$2a$$14$$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyz01234' "$$@" \
	  $(CADDY_IMAGE) caddy adapt --config /etc/caddy/Caddyfile --adapter caddyfile 2>/dev/null \
	  | grep -o '"host":\[[^]]*\]' | grep -o '"[a-z0-9.-]*"' | grep -v '^"host"$$' | tr -d '"' | LC_ALL=C sort -u | tr '\n' ' '; }; \
	expect() { name=$$1; want=$$2; shift 2; got=$$(hosts "$$@"); \
	  if [ "$$got" = "$$want " ]; then echo "ok:   REDIRECT_DOMAINS $$name"; else echo "FAIL: REDIRECT_DOMAINS $$name: got '$$got', wanted '$$want'" >&2; fails=1; fi; }; \
	reject() { name=$$1; shift; if docker run --rm -v "$(CURDIR)/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" \
	  -e SITE_DOMAIN=example.test -e ADMIN_BASIC_AUTH_USER=admin \
	  -e 'ADMIN_BASIC_AUTH_HASH=$$2a$$14$$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyz01234' "$$@" \
	  $(CADDY_IMAGE) caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1; \
	  then echo "FAIL: REDIRECT_DOMAINS $$name was accepted" >&2; fails=1; else echo "ok:   REDIRECT_DOMAINS $$name is refused"; fi; }; \
	five='gdejemacker.com www.example.test www.gdejemacker.com www.xn--80afdeab8ao3b5d4j.xn--90a3ac xn--80afdeab8ao3b5d4j.xn--90a3ac'; \
	expect "unset" "example.test redirect-unused.invalid"; \
	rendered=$$(env $(DEPLOY_DUMMY_ENV) REDIRECT_DOMAINS= docker compose -f deploy/compose.yml config \
	  | sed -n 's/^ *REDIRECT_DOMAINS: *//p' | tr -d "'\""); \
	expect "empty, as rendered by compose" "example.test redirect-unused.invalid" -e "REDIRECT_DOMAINS=$$rendered"; \
	rendered=$$(env $(DEPLOY_DUMMY_ENV) REDIRECT_DOMAINS='a.example.org b.example.org' docker compose -f deploy/compose.yml config \
	  | sed -n 's/^ *REDIRECT_DOMAINS: *//p' | tr -d "'\""); \
	expect "set, as rendered by compose" "a.example.org b.example.org example.test" -e "REDIRECT_DOMAINS=$$rendered"; \
	reject "empty straight into Caddy (why compose has a default)" -e REDIRECT_DOMAINS=; \
	expect "spaces, punycode" "example.test $$five" -e "REDIRECT_DOMAINS=www.example.test gdejemacker.com www.gdejemacker.com xn--80afdeab8ao3b5d4j.xn--90a3ac www.xn--80afdeab8ao3b5d4j.xn--90a3ac"; \
	expect "one host" "example.test www.example.test" -e REDIRECT_DOMAINS=www.example.test; \
	expect "http:// host" "example.test old.example.org" -e REDIRECT_DOMAINS=http://old.example.org; \
	reject "duplicate of SITE_DOMAIN" -e REDIRECT_DOMAINS=example.test; \
	reject "stray brace" -e 'REDIRECT_DOMAINS=a.example.org {'; \
	test $$fails -eq 0
	@# Story 065: the redirect block must drop the Location header from its access log (it holds the query string).
	@sed -n '/^{\$$REDIRECT_DOMAINS/,/^{\$$SITE_DOMAIN}/p' deploy/Caddyfile | grep -q 'resp_headers>Location delete' \
	  || { echo "FAIL: the redirect block's log filter must delete resp_headers>Location" >&2; exit 1; }
	@echo "ok:   redirect block log filter drops the Location header"
	@# Live run: Caddy with a redirect host on http://localhost:8081, one request with a query string. The access
	@# log line must hold no '?', no query value and no client address (deploy/count-log-ips.sh must print 0).
	@out=$$(docker run --rm -v "$(CURDIR)/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" \
	  -e SITE_DOMAIN=example.test -e ADMIN_BASIC_AUTH_USER=admin -e REDIRECT_DOMAINS=http://localhost:8081 \
	  -e 'ADMIN_BASIC_AUTH_HASH=$$2a$$14$$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyz01234' \
	  $(CADDY_IMAGE) sh -c 'caddy run --config /etc/caddy/Caddyfile --adapter caddyfile >/tmp/caddy.log 2>&1 & pid=$$!; sleep 4; wget -q -O /dev/null "http://localhost:8081/x?secret=1" || true; sleep 1; kill $$pid; wait $$pid; cat /tmp/caddy.log'); \
	line=$$(printf '%s\n' "$$out" | grep 'http.log.access'); \
	[ -n "$$line" ] || { echo "FAIL: the live redirect host wrote no access log line" >&2; printf '%s\n' "$$out" >&2; exit 1; }; \
	printf '%s\n' "$$line" | grep -q '"status":308' || { echo "FAIL: the live redirect host did not answer 308" >&2; printf '%s\n' "$$line" >&2; exit 1; }; \
	if printf '%s\n' "$$line" | grep -qF -e '?' -e secret; then echo "FAIL: a redirect-host log line holds the query string" >&2; printf '%s\n' "$$line" >&2; exit 1; fi; \
	test "$$(printf '%s\n' "$$line" | bash deploy/count-log-ips.sh)" = 0 \
	  || { echo "FAIL: a redirect-host log line holds a client address" >&2; printf '%s\n' "$$line" >&2; exit 1; }; \
	echo "ok:   live redirect host answers 308; its access log line has no query and no client address"
	@# The production DB volume is external (down -v cannot delete it); the dry run overrides it with a throwaway one.
	@env $(DEPLOY_DUMMY_ENV) docker compose -f deploy/compose.yml config 2>&1 | grep -q 'external: true' \
	  || { echo "FAIL: deploy/compose.yml must declare the db volume external: true" >&2; exit 1; }
	@env $(DEPLOY_DUMMY_ENV) docker compose -f deploy/compose.yml config 2>&1 | grep -q 'name: gdm_pgdata' \
	  || { echo "FAIL: the production db volume must be named gdm_pgdata" >&2; exit 1; }
	@# The server must run in production mode whatever deploy/.env or the shell says, and connect as macker_app (not the owner).
	@env $(DEPLOY_DUMMY_ENV) ENV=development docker compose -f deploy/compose.yml config 2>&1 | grep -q 'ENV: production' \
	  || { echo "FAIL: deploy/compose.yml must hard-code ENV: production for the server" >&2; exit 1; }
	@env $(DEPLOY_DUMMY_ENV) docker compose -f deploy/compose.yml config 2>&1 | grep -q 'DATABASE_URL: postgres://macker_app:' \
	  || { echo "FAIL: the server must connect as macker_app" >&2; exit 1; }
	@# A read-only server needs a /tmp tmpfs for the upload spool folder (story 066); the rendered service must have both.
	@env $(DEPLOY_DUMMY_ENV) docker compose -f deploy/compose.yml config --format json 2>/dev/null \
	  | python3 -c 'import json,sys; s=json.load(sys.stdin)["services"]["server"]; t=[str(x).split(":")[0] for x in s.get("tmpfs",[])]+[v.get("target") for v in s.get("volumes",[]) if v.get("type")=="tmpfs"]; sys.exit(0 if (not s.get("read_only") or "/tmp" in t) else 1)' \
	  || { echo "FAIL: the read-only server service needs a tmpfs on /tmp (upload spool, story 066)" >&2; exit 1; }
	@if env $(DEPLOY_DUMMY_ENV) docker compose -f deploy/compose.yml -f deploy/compose.dev.yml config 2>&1 | grep -q 'external: true'; then \
	  echo "FAIL: the dry-run override must make the db volume a normal throwaway volume" >&2; exit 1; fi
	@# No deploy script may delete a database or volume, except restore-test.sh dropping restore_test_* names.
	@for f in deploy/deploy.sh deploy/deploy-selftest.sh deploy/backup.sh deploy/migrate.sh deploy/restore-test.sh deploy/verify.sh deploy/count-log-ips.sh deploy/systemd/gdm-backup.service deploy/systemd/gdm-backup-failed.service deploy/systemd/gdm-backup.timer; do \
	  [ -f "$$f" ] || { echo "FAIL: $$f is missing, the destructive-command check cannot cover it" >&2; exit 1; }; done
	@if grep -nsE 'down -v|down --volumes|volume (rm|prune)|system prune|DROP (DATABASE|SCHEMA|TABLE)|TRUNCATE' deploy/*.sh deploy/systemd/* | grep -v 'deploy/restore-test.sh:.*DROP DATABASE IF EXISTS'; then \
	  echo "FAIL: a deploy script contains a destructive command (see above)" >&2; exit 1; fi
	@grep -q 'restore_test_\[0-9\]' deploy/restore-test.sh || { echo "FAIL: restore-test.sh must assert the restore_test_ name before DROP" >&2; exit 1; }
	@echo "OK: no destructive command in deploy scripts"
	@# ProtectHome hides the deploy user's home: the Docker CLI then needs DOCKER_CONFIG outside it (story 069).
	@# (gdm-backup-failed.service only runs logger, no Docker.)
	@for f in deploy/systemd/gdm-backup.service; do \
	  if grep -q '^ProtectHome=' "$$f" && ! grep -qE '^Environment=.*DOCKER_CONFIG=/' "$$f"; then \
	    echo "FAIL: $$f has ProtectHome without DOCKER_CONFIG (docker compose would lose its plugins)" >&2; exit 1; fi; done
	@echo "OK: systemd units with ProtectHome set DOCKER_CONFIG"
	@# deploy.sh must keep the compose image variable and the dry-run-only switches (story 067).
	@grep -q 'SERVER_IMAGE:-gdm-server' deploy/compose.yml || { echo "FAIL: compose.yml server image must use SERVER_IMAGE (deploy.sh sets it)" >&2; exit 1; }
	@# psql does not expand :'var' inside -c (fix round 1, story 067): such SQL must go on stdin. And Caddy has `admin off`: no reload.
	@if grep -nE "psql.* -c .*:'[A-Za-z_]" deploy/*.sh; then echo "FAIL: a psql -c line uses a :'var' variable (send the SQL on stdin)" >&2; exit 1; fi
	@if grep -nE 'caddy +reload' deploy/deploy.sh; then echo "FAIL: deploy.sh must not call caddy reload (admin off; recreate caddy instead)" >&2; exit 1; fi
	$(MAKE) deploy-forced-selftest
	$(MAKE) db-guard-selftest
