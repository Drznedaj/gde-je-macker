# Local database helpers. Needs Docker with either the compose plugin ("docker compose")
# or the standalone "docker-compose". Override with: make COMPOSE="docker-compose" db-up
COMPOSE ?= $(shell docker compose version >/dev/null 2>&1 && echo "docker compose" || echo "docker-compose")
PSQL = $(COMPOSE) exec -T db psql -U macker -d macker -v ON_ERROR_STOP=1 -q

.PHONY: run build testdb-up db-down db-migrate db-reset db-psql tiles vendor

db-up:        ## start Postgres+PostGIS and wait until it accepts connections
	$(COMPOSE) up -d
	@echo "waiting for Postgres..."
	@for i in $$(seq 1 40); do \
	  $(COMPOSE) exec -T db pg_isready -U macker -d macker >/dev/null 2>&1 && echo "ready" && exit 0; \
	  sleep 2; \
	done; echo "Postgres did not become ready" >&2; exit 1

db-down:      ## stop the database (data is kept)
	$(COMPOSE) down

db-migrate:   ## apply the "Up" section of every migration, in order
	@for f in migrations/*.sql; do \
	  echo "applying $$f"; \
	  sed -n '/-- +goose Up/,/-- +goose Down/p' $$f | sed '/-- +goose/d' | $(PSQL) || exit 1; \
	done

db-reset:     ## wipe all local data and re-apply migrations
	$(COMPOSE) down -v
	$(MAKE) db-up
	$(MAKE) db-migrate

db-psql:      ## open a psql shell
	$(COMPOSE) exec db psql -U macker -d macker

run:          ## run the API server locally (needs make db-up)
	cd server && go run -tags nodynamic ./cmd/server

# nodynamic drops purego and the host-libwebp loader of gen2brain/webp (ADR 0004).
build:        ## build the static server binary into server/bin/server
	cd server && CGO_ENABLED=0 go build -tags nodynamic -o bin/server ./cmd/server

test:         ## go vet + go test
	cd server && go vet -tags nodynamic ./... && go test -tags nodynamic ./...

# --- Self-hosted basemap (story 010, see docs/map.md) ---
MAPLIBRE_VERSION ?= 4.7.1
PMTILES_JS_VERSION ?= 3.2.0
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
	@for f in $(GLYPH_FONTS); do n=$$(echo $$f | tr _ ' '); u=$$(echo $$f | sed 's/_/%20/g'); mkdir -p "web/assets/fonts/$$n"; \
	  for r in $(GLYPH_RANGES); do \
	    curl -fsSL -o "web/assets/fonts/$$n/$$r.pbf" "$(ASSETS_URL)/fonts/$$u/$$r.pbf" || exit 1; \
	  done; \
	done
	@cd web && if [ -s vendor/SHA256SUMS ]; then shasum -a 256 -c vendor/SHA256SUMS; \
	else { ls vendor/*.js vendor/*.css; find assets -name '*.pbf' | sort; } | tr '\n' '\0' | xargs -0 shasum -a 256 > vendor/SHA256SUMS; \
	echo "recorded vendor/SHA256SUMS (first run): review and commit it"; fi
