# ADR 0007: Alert transport: own fan-out, Web Push now, no FCM topics

Status: accepted (2026-12-02, by owner; story 040, spike 022).

## Context
Lost-pet alerts and owner messages must reach phones without accounts and without handing a device's location to a third party. Devices subscribe to coarse geohash cells (see CLAUDE.md); a post's alert goes out only after moderation approves it. Options were FCM topics (one per cell), self-hosted Web Push, or a hybrid.

## Decision
1. **Hybrid with our own fan-out.** The server looks up the subscribed devices of the affected cells and sends to each one itself. Web and PWA devices use **Web Push** (RFC 8030, payload encryption RFC 8291 `aes128gcm`, VAPID RFC 8292) now. Native transports come with the Capacitor phase: Android FCM per-token data messages and iOS APNs directly. All sit behind the `Pusher` interface.
2. **No FCM topics.** A topic named after a cell, tied to a Firebase installation ID, would give Google the device-to-cell mapping, and the load does not need it (spike 022: worst case about 4M sends a day at 100k devices, one VM). Falling back to topics needs a new privacy ADR.
3. **Cell precision 6** (about 0.87 x 0.61 km at Serbia's latitude). The device sends only its own home cell; the server covers the alert circle and checks the distance to the cell box, so web devices (which must show every push they get) are not alerted from far away. The subscription story uses this precision.
4. **Retention:** a stored cell subscription expires after **60 days without activity** (`last_seen`; the client re-registers on app open and on `pushsubscriptionchange`). A sweep removes older rows (later story).
5. **Sender (this story):** in-house, standard library only (`crypto/ecdh`, `crypto/ecdsa`, `crypto/hkdf`, `crypto/aes`), tested against the RFC 8291 appendix vector. VAPID JWT `exp` is under 12 h and reused per push-service origin until one hour is left.
6. **Responses:** 201 ok; 404 and 410 delete the subscription (the only case that deletes); 413 is logged and dropped; 429 and 5xx retry with backoff honouring `Retry-After`, 3 tries at most; every request has a 10 s deadline. Headers `TTL` (owner push 24 h) and `Urgency` (owner push `high`).
7. **Keys:** `VAPID_PUBLIC_KEY`, `VAPID_PRIVATE_KEY` and `VAPID_SUBJECT` come from the environment (no hard-coded domain; the subject is an `https:` or `mailto:` URL). The server refuses to start without all three, or with a malformed or mismatched key pair, unless ENV is explicitly development or test, where leaving them empty turns web push off. `GET /api/v1/push/vapid-key` serves the public key. Generate with `go run ./cmd/vapid-keygen`; see `docs/push.md`.
8. **Payloads** carry no personal data: notification type, post id and a short localized title (Serbian, Latin script). Message text and chip data never go into a push.
9. **Safety:** endpoints are client supplied, so the sender only talks https, refuses non-public addresses (private, loopback, link-local, CGNAT, benchmarking, reserved, NAT64, 6to4 and others) at connect time (guards DNS tricks after the registration check) and never follows redirects. Logs carry only the push service host, never an endpoint URL, key or payload.

## Consequences
- Google, Mozilla and Apple still see push metadata (timing, size, our server IP) but not cell membership and not the plaintext.
- iOS web push needs an installed home-screen PWA (16.4+); most iPhone users are reachable only with the native app.
- Rotating the VAPID key invalidates every stored web subscription (see `docs/push.md`).
- The `fcm` and `apns` senders are separate later stories; until then an `fcm` owner endpoint is kept but never delivered.
