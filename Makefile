# Local database helpers. Needs Docker with either the compose plugin ("docker compose")
# or the standalone "docker-compose". Override with: make COMPOSE="docker-compose" db-up
COMPOSE ?= $(shell docker compose version >/dev/null 2>&1 && echo "docker compose" || echo "docker-compose")

# One shared Postgres (compose project "gde-je-macker"), one logical database per checkout:
# "macker" in the main checkout, "macker_wt_NNN" in a folder named wt-NNN.
# Override with: make DB_NAME=my_db db-reset
WT_NUM := $(patsubst wt-%,%,$(filter wt-%,$(notdir $(CURDIR))))
DB_NAME ?= $(if $(WT_NUM),macker_wt_$(WT_NUM),macker)
DB_URL = postgres://macker:macker@127.0.0.1:5432/$(DB_NAME)?sslmode=disable
PSQL = $(COMPOSE) exec -T db psql -U macker -d $(DB_NAME) -v ON_ERROR_STOP=1 -q
# Maintenance connection (never a checkout database) for CREATE/DROP DATABASE.
PSQL_ADMIN = $(COMPOSE) exec -T db psql -U macker -d postgres -v ON_ERROR_STOP=1 -q -t -A

.PHONY: run build test db-up db-down db-create db-migrate db-reset db-psql db-list db-drop-stale db-nuke tiles vendor test-web deploy-config deploy-migrate deploy-verify deploy-backup deploy-restore-test deploy-selftest deploy-build-arch

db-up:        ## start Postgres+PostGIS and wait until it accepts connections
	$(COMPOSE) up -d --build
	@echo "waiting for Postgres..."
	@for i in $$(seq 1 40); do \
	  $(COMPOSE) exec -T db pg_isready -U macker -d macker >/dev/null 2>&1 && echo "ready" && exit 0; \
	  sleep 2; \
	done; echo "Postgres did not become ready" >&2; exit 1

db-down:      ## stop the database (data is kept)
	$(COMPOSE) down

db-create:    ## create $(DB_NAME) if it does not exist
	@test -n "$(DB_NAME)" || { echo "DB_NAME is empty" >&2; exit 1; }
	@$(PSQL_ADMIN) -c "SELECT 1 FROM pg_database WHERE datname = '$(DB_NAME)'" | grep -q 1 \
	  || { echo "creating database $(DB_NAME)"; $(PSQL_ADMIN) -c 'CREATE DATABASE "$(DB_NAME)"'; }

db-migrate: db-create  ## apply the "Up" section of every migration to $(DB_NAME), in order
	@for f in migrations/*.sql; do \
	  echo "applying $$f to $(DB_NAME)"; \
	  sed -n '/-- +goose Up/,/-- +goose Down/p' $$f | sed '/-- +goose/d' | $(PSQL) || exit 1; \
	done

db-reset:     ## drop and re-create ONLY $(DB_NAME), then migrate
	@test -n "$(DB_NAME)" || { echo "refusing to drop: DB_NAME is empty" >&2; exit 1; }
	$(MAKE) db-up
	@echo "dropping database $(DB_NAME)"
	@$(PSQL_ADMIN) -c 'DROP DATABASE IF EXISTS "$(DB_NAME)" WITH (FORCE)'
	$(MAKE) db-migrate

db-psql:      ## open a psql shell on $(DB_NAME)
	$(COMPOSE) exec db psql -U macker -d $(DB_NAME)

db-list:      ## list the per-worktree databases (macker_wt_*)
	@$(PSQL_ADMIN) -c "SELECT datname FROM pg_database WHERE datname LIKE 'macker\_wt\_%' ORDER BY 1"

db-drop-stale: ## drop macker_wt_NNN databases whose ../wt-NNN folder no longer exists
	@for d in $$($(PSQL_ADMIN) -c "SELECT datname FROM pg_database WHERE datname LIKE 'macker\_wt\_%'" | tr -d '\r'); do \
	  n=$${d#macker_wt_}; \
	  if [ -d "../wt-$$n" ]; then echo "keeping $$d (../wt-$$n exists)"; \
	  else echo "dropping $$d"; $(PSQL_ADMIN) -c "DROP DATABASE IF EXISTS \"$$d\" WITH (FORCE)" || exit 1; fi; \
	done

db-nuke:      ## DANGER: delete the shared container AND volume, wiping EVERY checkout's data
	@echo "WIPING the shared Postgres volume: all checkouts lose their data" >&2
	$(COMPOSE) down -v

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

vendor:       ## download pinned MapLibre, pmtiles JS and glyphs; verify web/vendor/SHA256SUMS
	@mkdir -p web/vendor
	curl -fsSL -o web/vendor/maplibre-gl.js  https://unpkg.com/maplibre-gl@$(MAPLIBRE_VERSION)/dist/maplibre-gl.js
	curl -fsSL -o web/vendor/maplibre-gl.css https://unpkg.com/maplibre-gl@$(MAPLIBRE_VERSION)/dist/maplibre-gl.css
	curl -fsSL -o web/vendor/pmtiles.js      https://unpkg.com/pmtiles@$(PMTILES_JS_VERSION)/dist/pmtiles.js
	@mkdir -p web/vendor/qrcode
	curl -fsSL -o web/vendor/qrcode/qrcode.mjs https://unpkg.com/qrcode-generator@$(QRCODE_VERSION)/dist/qrcode.mjs
	@for f in $(GLYPH_FONTS); do n=$$(echo $$f | tr _ ' '); u=$$(echo $$f | sed 's/_/%20/g'); mkdir -p "web/assets/fonts/$$n"; \
	  for r in $(GLYPH_RANGES); do \
	    curl -fsSL -o "web/assets/fonts/$$n/$$r.pbf" "$(ASSETS_URL)/fonts/$$u/$$r.pbf" || exit 1; \
	  done; \
	done
	@cd web && if [ -s vendor/SHA256SUMS ]; then shasum -a 256 -c vendor/SHA256SUMS; \
	else { ls vendor/*.js vendor/*.css; find assets -name '*.pbf' | sort; } | tr '\n' '\0' | xargs -0 shasum -a 256 > vendor/SHA256SUMS; \
	echo "recorded vendor/SHA256SUMS (first run): review and commit it"; fi

test-web:     ## JS unit tests (node:test, no npm packages)
	node web/tools/run-tests.mjs

# --- Production deploy on one VM (story 044, see docs/deploy.md) ---
deploy-config: ## validate deploy/compose.yml (needs deploy/.env or the variables in the environment)
	docker compose -f deploy/compose.yml config --quiet

deploy-migrate: ## first deploy only: apply migrations/0001_init.sql to the empty production DB
	bash deploy/migrate.sh

deploy-verify: ## post-deploy checks: make deploy-verify URL=https://example.org
	@test -n "$(URL)" || { echo "usage: make deploy-verify URL=https://<domain>" >&2; exit 1; }
	bash deploy/verify.sh "$(URL)"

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

CADDY_IMAGE =$(shell sed -n 's/^ *image: *\(caddy:[^ ]*\).*/\1/p' deploy/compose.yml | head -n 1)

deploy-selftest: ## self-test the log IP detector and run `caddy validate` on deploy/Caddyfile (pinned image, dummy env)
	bash deploy/count-log-ips.sh --selftest
	@test -n "$(CADDY_IMAGE)" || { echo "caddy image not found in deploy/compose.yml" >&2; exit 1; }
	docker run --rm -v "$(CURDIR)/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" \
	  -e SITE_DOMAIN=example.test -e ADMIN_BASIC_AUTH_USER=admin \
	  -e 'ADMIN_BASIC_AUTH_HASH=$$2a$$14$$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyz01234' \
	  $(CADDY_IMAGE) caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
