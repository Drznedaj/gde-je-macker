# ADR 0004: Server dependencies beyond pgx

Status: accepted (2026-11-30). Extends ADR 0001 (stack, "prefer the standard library and tiny dependencies").

## Context
Stories 001 and 006 added three third-party Go modules outside the standard library and pgx. Each needs a recorded reason, so the dependency list stays deliberate.

## Decision
| Module | Used for | Licence |
|---|---|---|
| `gopkg.in/yaml.v3` | Reading `config/radius.yaml` (radius package) | MIT and Apache-2.0 |
| `github.com/HugoSmits86/nativewebp` | Encoding uploaded photos as WebP | MIT |
| `golang.org/x/image` | `draw` (CatmullRom resize) for photo downscaling; WebP container support | BSD-3-Clause |

Why:
- **yaml.v3**: the radius config is YAML, written and reviewed by the data agent; the standard library has no YAML parser. The loader also validates the decoded structure itself.
- **nativewebp**: pure Go, so no cgo and the server stays one static binary. Re-encoding from decoded pixels is also how EXIF is stripped (CLAUDE.md non-negotiable).
- **x/image**: the standard `image/draw` has no good-quality scaler. It is maintained by the Go team.

Alternatives considered:
- JSON for the radius config: loses comments, and the evidence notes each value needs.
- `libwebp` through cgo (`chai2010/webp`, `kolesa-team/go-webp`): better compression and lossy mode, but needs a C toolchain and shared libraries in the build and Docker image.
- Storing JPEG: no new dependency beyond `x/image`, but photos are about 30% larger; kept as a fallback if nativewebp becomes a problem. `nativewebp` encodes lossless WebP only (to our knowledge), which costs disk and bandwidth; revisit if storage grows.
- `disintegration/imaging` for resizing: unmaintained, and it pulls in `x/image` anyway.

## Amendment (story 018, 2026-11-30): gen2brain/webp replaces nativewebp
`github.com/gen2brain/webp` (MIT) replaces `HugoSmits86/nativewebp`, which is removed. nativewebp only writes lossless WebP, so photos were large (about 1 MB each at 1280 px in our measurements). gen2brain/webp encodes lossy WebP (we use quality 80) and needs no C toolchain: libwebp is embedded as WebAssembly and executed without cgo (`ebitengine/purego` is an indirect dependency, used only by its optional `dynamic` mode, which we do not enable). `CGO_ENABLED=0 go build ./...` works without build tags, so the server stays one static binary and CI is unchanged. Metadata is still removed because we re-encode from decoded pixels and write no EXIF, XMP or ICC chunk (tested). Cost: a larger binary and slower encoding than nativewebp (see the `photos` benchmark); the decode concurrency cap bounds it. The "lossless only" note above is superseded.

## Consequences
- `go.sum` pins the modules; upgrades are reviewed like any other change.
- A decode concurrency cap (`PHOTO_CONCURRENCY`, default 2) bounds memory use, since decoded images are large.
- If a licence or maintenance problem appears, swapping the encoder only touches `internal/photos`.
