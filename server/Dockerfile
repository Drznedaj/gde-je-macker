# Build context is the repository root:  docker build -f server/Dockerfile .
# The two base images are pinned by digest (how to refresh: docs/deploy.md, "Pinned images").
# TODO(owner): the all-zero digests are placeholders; resolve them before the first build.

FROM golang:1.26-alpine@sha256:0000000000000000000000000000000000000000000000000000000000000001 AS build
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
# nodynamic: no purego / host-libwebp loader (ADR 0004), so the binary is fully static.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -tags nodynamic -ldflags="-s -w" -o /out/server ./cmd/server

# No shell, no package manager, no build tools. Runs as uid 65532 (nonroot).
FROM gcr.io/distroless/static-debian12:nonroot@sha256:0000000000000000000000000000000000000000000000000000000000000002
COPY --from=build /out/server /server
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/server"]
