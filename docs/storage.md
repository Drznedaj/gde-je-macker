# Photo storage

Photos are stored by one of two drivers, chosen only by environment variables (story 019, spike 015).
No code change is needed to switch.

| Driver | When | Notes |
|---|---|---|
| `disk` (default) | development, production fallback | files in `PHOTO_DIR` (default `./photos`) |
| `s3` | production | Hetzner Object Storage, or Cloudflare R2 as fallback |

Flow is unchanged: browser -> server (re-encode to WebP, strip EXIF) -> `Put`. Visitors never talk to the
bucket: `GET /api/v1/media/{uuid}.webp` checks that the post is public, then streams the object from the
driver. The bucket stays private. There are no presigned URLs.

## Environment

```
PHOTO_STORAGE=s3
S3_ENDPOINT=fsn1.your-objectstorage.com    # host or full URL, no path
S3_REGION=fsn1
S3_BUCKET=gde-je-macker-photos
S3_ACCESS_KEY=...
S3_SECRET_KEY=...
```

Startup fails with a message naming the missing variables if `s3` is chosen and any value is empty.
Keys are never logged. Requests use path-style URLs (`https://<endpoint>/<bucket>/<key>`) and SigV4.

| Provider | `S3_ENDPOINT` | `S3_REGION` |
|---|---|---|
| Hetzner FSN1 | `fsn1.your-objectstorage.com` | `fsn1` (to verify, see below) |
| Hetzner NBG1 | `nbg1.your-objectstorage.com` | `nbg1` (to verify) |
| Cloudflare R2 (EU jurisdiction) | `<account-id>.eu.r2.cloudflarestorage.com` | `auto` |

The Hetzner pages we could read do not state the S3 region string; the location code is the usual value.
If the first request fails with an authorization or region error, check the console or the Hetzner docs.
R2 accepts `auto` (and `us-east-1`). The `eu` in R2 is the jurisdiction in the endpoint host.

Optional deadlines (Go durations): `S3_PUT_TIMEOUT` (default `30s`, one Put) and `S3_TIMEOUT` (default `10s`,
each Get, Stat, Delete and List page; for Get it also covers reading the body). They sit on top of the
transport timeouts. A timed-out upload answers `503` with `Retry-After` and is not counted against the
30-per-hour limit; a timed-out media read answers `503` too.

## Ordering rule: no storage call inside a DB transaction

Slow object storage must never hold a database connection. Photos are checked (read) before a transaction
opens, and files are deleted only after the transaction committed (post delete, reunite, keep strip, edit that
drops a photo, retention sweep). A failed delete leaves an orphan object, which the orphan sweep removes
later; the reverse (a row pointing at a missing object) cannot happen. Uploads write the object first and
attach it to a post later in a short transaction.

## Caching

`GET /api/v1/media/{uuid}.webp` sends `Cache-Control: public, max-age=300, must-revalidate` and an `ETag`.
Ids are random and a photo never changes, so a long `immutable` lifetime would be safe for content, but we
cannot purge browsers or proxies: a photo of a deleted post (owner delete, reunite, retention sweep) would
stay visible for as long as the lifetime. Five minutes bounds that, and after it the revalidation
(`If-None-Match`) reaches the server, which answers `404` for a photo that is no longer public (never a `304`
or a `200` for one). The server checks that the post is public on every request. `Range` requests are
supported for both drivers (`206`, `416`, `Accept-Ranges: bytes`).

## Streaming and the concurrency cap

The media route never loads a photo into memory. `Store.Open` returns a seekable reader and
`http.ServeContent` streams it (`206`, `416`, `304` and `HEAD` work the same for both drivers). Disk serves the
`os.File`; S3 does one `HEAD` for the size and then a `GET` with a `Range` header from the requested offset, so a
range request does not download the whole object. The `S3_TIMEOUT` deadline (default 10 s) covers the `HEAD` and
every `GET` until the response ends, and the response has a 30 s write deadline, so a slow client cannot hold a
connection or a slot for long. At most `MEDIA_MAX_CONCURRENT` (default 32, range 1 to 1024) media responses run at
once; a request waits up to 2 s for a slot and then gets `503` with `Retry-After: 1`.

## Bucket setup (ops, once)

Create the bucket as **private** in the Hetzner console, and create an S3 credential. Hetzner credentials are
per project, not per bucket, so use a project that holds only this bucket. For R2, create an API token scoped
to this one bucket with Object Read & Write. Then, with any S3 client (AWS CLI shown):

```
export AWS_ACCESS_KEY_ID=...  AWS_SECRET_ACCESS_KEY=...  AWS_DEFAULT_REGION=fsn1
EP=https://fsn1.your-objectstorage.com

aws --endpoint-url $EP s3api get-bucket-acl --bucket gde-je-macker-photos     # must not grant public read
```

**No bucket lifecycle rule.** If a 60-day lifecycle rule was already applied to the bucket, delete it (for example `aws --endpoint-url $EP s3api delete-bucket-lifecycle --bucket gde-je-macker-photos`).

 Do not add one (not even a blanket expiry): photos of reunited posts that the
poster chose to keep (ADR 0005) must never expire. The app sweep is the only deleter. The server deletes photos
itself, always through the driver: post delete, retention sweep (14 days after a post stops being active, never
for kept reunited posts), orphan sweep and the strip that keeps only the cover photo. If a lifecycle rule is ever
wanted, it must be scoped to a prefix that kept photos never use.

Switching drivers does not move existing photos. Copy them first if needed, for example
`aws s3 sync ./photos s3://gde-je-macker-photos/ --endpoint-url $EP`, then change the variables and restart.

## Tests

SigV4 has known-answer tests from the AWS documentation. One contract suite runs against both drivers; the
`s3` run uses a local MinIO and is skipped, with a message, if MinIO is not listening on 127.0.0.1:9000:

```
docker compose -f docker-compose.minio.yml up -d
cd server && go test -tags nodynamic ./internal/storage/ -run S3 -v
docker compose -f docker-compose.minio.yml down
```

It is a separate compose project, so it does not touch the shared Postgres. Overrides: `S3_TEST_ENDPOINT`,
`S3_TEST_ACCESS_KEY`, `S3_TEST_SECRET_KEY`.

## Hetzner cost check (owner question 1)

Read on 2026-11-30 from the Hetzner pages (no web access beyond that, so nothing was tested on a real bucket).

- Pricing, <https://www.hetzner.com/storage/object-storage/>: base price EUR 6.49/month excl. VAT (billed
  hourly, EUR 0.0104/h), which includes 1 TB storage and 1 TB egress. The quota is per account across buckets
  and expires monthly. Extra egress: the page prints "EUR 1.0000 per hour, excl. VAT per TB". "Per hour" is
  evidently a typo for EUR 1 per TB, **but the page is ambiguous, so treat EUR 1/TB as likely, not confirmed.**
- Free traffic, <https://docs.hetzner.com/storage/object-storage/overview/>: ingress, "internal traffic
  within the network zone eu-central", and S3 operations (PUT/GET/DELETE) are free; egress caused by those
  operations is billed.
- **Not confirmed by the docs:** that a VM talking to its bucket through the public
  `*.your-objectstorage.com` hostname counts as internal traffic, and that FSN1 and NBG1 are both listed under
  eu-central on that page. So whether VM-to-bucket traffic in the same zone is free is **unconfirmed**.
- The FAQ at <https://docs.hetzner.com/storage/object-storage/faq/> returned 404 when fetched.

Impact is small either way: the server downloads each photo from the bucket once per request, but browsers
cache them for five minutes (see Caching), and photos are about 100 KB.

### Manual check, once a real bucket exists

1. From the production VM (same location as the bucket), note the bucket's traffic graph and the project's
   billed egress.
2. Upload 1 GB of objects (`aws s3 cp` of 10,000 files of 100 KB), then download all of them back to the VM.
3. After the graph updates (can take an hour), compare: if the 1 GB download shows up as egress, VM-to-bucket
   traffic is billed, and the 1 TB quota covers it for now; if it does not, it is free.
4. Record the result here, and the real region string if the first guess needed changing.
