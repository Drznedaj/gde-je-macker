# Postgres 16 + PostGIS for both amd64 (Hetzner CX) and arm64 (Hetzner CAX, Apple Silicon).
# Build context: deploy/db. How to bump the digest and the PostGIS pin: docs/deploy.md, "Pinned images".
#
# The base image is the official Postgres image, so the entrypoint is unchanged (initdb, POSTGRES_*
# variables, /docker-entrypoint-initdb.d). It already has the PGDG apt repository configured.
# PostGIS comes from PGDG (apt.postgresql.org, bookworm-pgdg): Debian bookworm itself ships PostGIS
# only for PG15, and PGDG no longer lists 3.4 for PG16, so the line is 3.7 (same for amd64 and arm64).
# The pin is the minor line "3.7.*", not one exact build: PGDG drops old builds (3.7.0+dfsg-2.pgdg12+1)
# and an exact pin would break rebuilds. The glob cannot match 3.8 or 4.x, so a rebuild never jumps
# a PostGIS minor or major; it only picks up 3.7 patch builds. The migrations create the extension
# themselves (CREATE EXTENSION postgis).

# tag: postgres:16-bookworm (multi-arch index digest)
FROM postgres:16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37

ARG POSTGIS_VERSION=3.7.*

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      "postgresql-16-postgis-3=${POSTGIS_VERSION}" \
      "postgresql-16-postgis-3-scripts=${POSTGIS_VERSION}" \
 && rm -rf /var/lib/apt/lists/*
