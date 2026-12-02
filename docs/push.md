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
- Each request times out after 10 s. `TTL` is 24 h and `Urgency` is `high` for owner push.
- Only https endpoints on public addresses are contacted (loopback, private, link-local, CGNAT, benchmarking, documentation, reserved, NAT64, 6to4, Teredo and multicast ranges are refused); redirects are not followed.
- Logs contain the push service host and status only, never the endpoint URL, keys or payload.
- Payloads hold the notification type, post id and a short Serbian title; at most 3993 bytes.
