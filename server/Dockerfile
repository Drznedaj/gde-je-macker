# Build context is the repository root:  docker build -f server/Dockerfile .
# The two base images are pinned by digest (how to refresh: docs/deploy.md, "Pinned images").
# Digests are the multi-arch index digests (docker buildx imagetools inspect <tag>).

# tag: golang:1.26-alpine (Go 1.26.12, multi-arch index digest, checked 2026-12-30)
FROM golang:1.26-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS build
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
# nodynamic: no purego / host-libwebp loader (ADR 0004), so the binary is fully static.
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -tags nodynamic -ldflags="-s -w" -o /out/server ./cmd/server

# No shell, no package manager, no build tools. Runs as uid 65532 (nonroot).
# tag: gcr.io/distroless/static-debian12:nonroot
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/server /server
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/server"]
