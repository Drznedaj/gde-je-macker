# Web Push

The server sends Web Push messages itself (ADR 0007, story 040): no Firebase, no third-party library.
Payloads are encrypted for the device (RFC 8291) and signed with a VAPID key (RFC 8292).

## Settings

| Variable | Meaning |
|---|---|
| `VAPID_PUBLIC_KEY` | base64url, 65-byte uncompressed P-256 point. Public; served at `GET /api/v1/push/vapid-key` |
| `VAPID_PRIVATE_KEY` | base64url, 32-byte scalar. Secret: never commit, never log |
| `VAPID_SUBJECT` | `https:` or `mailto:` URL the push services may contact. Pick one you control; it is not hard-coded |

The server refuses to start unless all three are set and the key pair is well formed and matches (a malformed or mismatched pair stops startup). Only ENV=development or ENV=test
may leave all three empty; web push is then off and no vapid-key endpoint exists.

## Generate a key pair

```
cd server && go run ./cmd/vapid-keygen
```

It prints `VAPID_PUBLIC_KEY=...` and `VAPID_PRIVATE_KEY=...` on stdout. Put them in the server's environment
(or `.env` locally). Set `VAPID_SUBJECT` yourself.

## Rotation

A push subscription is bound to the public key it was created with (`applicationServerKey`). A new key pair
therefore makes every existing subscription unusable: push services reject sends signed with another key
(401 or 403, logged as "push rejected" with the host).

1. Rotate only when the private key may have leaked. Routine rotation is not needed.
2. Run `vapid-keygen`, set the three variables, restart the server.
3. Clients fetch the key from `GET /api/v1/push/vapid-key`. On the next app open they must unsubscribe and
   subscribe again with the new key, then re-register their endpoint (owner push: `PUT /posts/{id}/owner-push`).
   Until then their endpoints stay stored and sends fail without deleting them; old rows are cleaned up by
   the `last_seen` expiry (60 days) once that sweep exists.
4. Old keys are not kept: there is no overlap period, because one subscription accepts only one key.

## Behaviour of the sender

- 201: delivered to the push service. 404 or 410: the subscription is gone and gets deleted. 413: logged and
  dropped, subscription kept. 429 and 5xx: retried (1 s, 2 s, or the `Retry-After` value up to 30 s), 3 tries at most.
- Alert sends (story 059) make at most 2 tries with a 1 s backoff and never wait on `Retry-After`; a send is over after 25 s at the latest. The `Topic` header of an alert is `base64url(HMAC-SHA256(PUSH_TOPIC_KEY, post id))` cut to 32 characters, so the push service cannot link it to a post (ADR 0009). `PUSH_TOPIC_KEY` (at least 32 bytes, `openssl rand -hex 32`) is required in production.
- Each request times out after 10 s. `TTL` is 24 h and `Urgency` is `high` for owner push.
- Only these push-service hosts are contacted (registration and the sender both check, list in `server/internal/push/allowlist.go`): `fcm.googleapis.com` (Chrome, Edge, Brave, Samsung), `*.push.services.mozilla.com` (Firefox), `web.push.apple.com` (Safari), `*.notify.windows.com` (WNS). Other hosts are refused with 400 at registration. In `?mock=1` web mode nothing reaches the server, and development uses the real browser endpoints, which are all on the list.
- Only https endpoints on public addresses are contacted (loopback, private, link-local, CGNAT, benchmarking, documentation, reserved, NAT64, 6to4, Teredo and multicast ranges are refused); redirects are not followed.
- Logs contain the push service host and status only, never the endpoint URL, keys or payload.
- Payloads hold the notification type, post id and a short Serbian title; at most 3993 bytes.

## Alerts opt-in (story 042)

- Own spot (story 072): turning alerts on opens a small map ("Označite svoj kraj"); the user places a pin (or taps "Moja lokacija") and confirms, and only then the device subscribes and registers the one precision-6 cell of that pin. The city picker and the device location used for browsing never change the registered cell. Pin coordinates stay in memory; storage and requests carry the cell only, and the dialog redraws the area from the cell. A saved cell equal to a city-centre cell (the old behaviour) gets a one-time prompt to mark a real spot (`gjm.alerts.spot` in localStorage).

- Flag `ALERTS_OPT_IN` (true/false). Default: on (since story 056, when the alert fan-out shipped; the deploy files set it to true, and the server itself defaults to on when `ENV` is `development` or `test`). It still needs the VAPID keys; without them it stays off. Set `ALERTS_OPT_IN=false` to turn both the opt-in and the alerts worker off.
- With the flag off, `POST`/`DELETE /api/v1/alerts/subscriptions` answer 404. The web reads the flag from `alerts_opt_in` in `GET /api/v1/push/vapid-key`.
- `POST` upserts by endpoint (cell, lang, species filter, keys, `last_seen`); `DELETE` removes by endpoint (204 either way). Web Push only, exactly one precision-6 geohash cell; the exact home point never leaves the device.
- Registration checks: the endpoint host must be on the allowlist above (lookalikes, userinfo and IP literals are refused), https endpoint on port 443, at most 2048 chars, no credentials, no localhost or single-label or internal host, IP literals must be public (the sender also refuses non-public addresses at connect time); `p256dh` a valid 65-byte P-256 point, `auth` 16 bytes. A 400 never echoes the endpoint.
- Rate limit: 20 registrations per client address per hour, and 80 per IPv6 /48 per hour (429). Only a salted hash of the address (IPv6 by /64 and /48) is kept, in memory, reset on restart. Behind a proxy set `TRUSTED_PROXIES`.
- At most 2,000 subscriptions per cell; a registration beyond it answers 429 (`cell_full`). Existing subscriptions are never evicted, and one already in the cell can still refresh.
- A daily sweep deletes subscriptions whose `last_seen` is older than 60 days; devices refresh by re-posting at most once a day.
- Logs never contain endpoints, keys or cells.
