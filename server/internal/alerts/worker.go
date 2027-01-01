// Package alerts sends the lost/found pet alert once to the devices whose chosen
// place (cell + radius of 2, 5 or 10 km) reaches the post, after moderation
// approves it (ADR 0009, amended by ADR 0014).
//
// The queue is the posts table itself: the approve hook sets alert_due_at, the
// worker claims due posts with FOR UPDATE SKIP LOCKED and moves alert_stage in
// the same statement, so a restart or a second server never sends an alert twice.
package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
	"github.com/Drznedaj/gde-je-macker/server/internal/push"
)

const (
	// DefaultWorkers bounds the concurrent sends.
	DefaultWorkers = 16
	// DailyCap is the most alerts one subscription gets in a rolling 24 hours.
	DailyCap = 10

	claimBatch = 5
	subBatch   = 200
	// sendTime is 25 s: 2 tries x 10 s + 1 s backoff + margin (ADR 0009).
	sendTime = push.AlertSendBudget
	// maxLate: a job that has been due longer than this (for example the flag was
	// off, or the server was down) is dropped instead of alerting about old news.
	maxLate       = 12 * time.Hour
	maintainEvery = time.Hour
	firstUUID     = "00000000-0000-0000-0000-000000000000"
)

// Sender is the part of push.Sender the worker uses (tests use a fake).
type Sender interface {
	SendWith(ctx context.Context, to posts.OwnerPush, payload []byte, o push.Options) error
}

// Result counts what one claimed post did. It holds no ids.
type Result struct {
	Cells   int // cells searched, summed over the three radii
	Matched int // subscriptions found (one per device, however many of its places match)
	Sent    int
	Dropped int // skipped silently: 24 h cap reached or already alerted about this post
	Gone    int // push service said the subscription no longer exists (deleted)
	Failed  int
}

// Worker runs the alert fan-out.
type Worker struct {
	pool     *pgxpool.Pool
	send     Sender
	topicKey []byte // PUSH_TOPIC_KEY: keys the opaque Topic header
	log      *slog.Logger
	workers  int
	cap      int

	only       []string  // tests: restrict to these post ids (nil = all)
	afterClaim func()    // tests: runs after a post is claimed, before its first batch
	lastMaint  time.Time // when Maintain last ran from Tick
	mu         sync.Mutex
}

// NewWorker returns a worker with the default pool size and cap.
func NewWorker(pool *pgxpool.Pool, send Sender, topicKey []byte, log *slog.Logger) *Worker {
	return &Worker{pool: pool, send: send, topicKey: topicKey, log: log, workers: DefaultWorkers, cap: DailyCap}
}

// Run ticks every interval until ctx ends, and again at once while there is work.
func (w *Worker) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		for {
			rs, err := w.Tick(ctx)
			if err != nil && ctx.Err() == nil {
				w.log.Warn("alerts tick failed", "reason", httpapi.SafeErr(err))
			}
			if err != nil || len(rs) == 0 {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// job is a claimed post. It carries what the match and the title need, nothing
// else. lat and lon are the ROUNDED public point (same rule as the public API,
// ADR 0014): the exact point never reaches the match.
type job struct {
	id            string
	kind, species string
	lat, lon      float64
}

// claimSQL: approved + active, never alerted. One alert per post; there is no second stage.
const claimSQL = `
WITH c AS (
	SELECT id FROM posts
	WHERE alert_stage = 'none' AND alert_due_at <= now() AND status = 'active' AND moderation = 'approved'
		AND kind IS NOT NULL AND last_seen_point IS NOT NULL
		AND ($2::uuid[] IS NULL OR id = ANY($2::uuid[]))
	ORDER BY alert_due_at LIMIT $1
	FOR UPDATE SKIP LOCKED)
UPDATE posts p SET alert_stage = 'initial', alert_due_at = NULL
FROM c WHERE p.id = c.id
RETURNING p.id::text, p.kind::text, p.species::text, ST_Y(p.last_seen_point::geometry), ST_X(p.last_seen_point::geometry)`

func (w *Worker) claim(ctx context.Context) ([]job, error) {
	rows, err := w.pool.Query(ctx, claimSQL, claimBatch, w.only)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (job, error) {
		var j job
		if err := r.Scan(&j.id, &j.kind, &j.species, &j.lat, &j.lon); err != nil {
			return j, err
		}
		j.lat, j.lon = posts.Round3(j.lat), posts.Round3(j.lon)
		return j, nil
	})
}

// Tick claims due posts and sends their alerts. It returns one Result per claimed post.
func (w *Worker) Tick(ctx context.Context) ([]Result, error) {
	w.mu.Lock()
	due := time.Since(w.lastMaint) >= maintainEvery
	if due {
		w.lastMaint = time.Now()
	}
	w.mu.Unlock()
	if due {
		if err := w.Maintain(ctx); err != nil && ctx.Err() == nil {
			w.log.Warn("alerts maintenance failed", "reason", httpapi.SafeErr(err))
		}
	}
	var out []Result
	jobs, err := w.claim(ctx)
	if err != nil {
		return out, err
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return out, nil
		}
		if w.afterClaim != nil {
			w.afterClaim()
		}
		r := w.fanOut(ctx, j)
		// Counts only: never a post id, endpoint, cell or radius of a device.
		w.log.Info("alert sent", "cells", r.Cells, "matched", r.Matched,
			"sent", r.Sent, "dropped", r.Dropped, "gone", r.Gone, "failed", r.Failed)
		out = append(out, r)
	}
	return out, nil
}

// Maintain sweeps alert_sends older than 2 days, clears jobs of posts that are no
// longer active or were rejected, and drops jobs that are more than 12 h late.
func (w *Worker) Maintain(ctx context.Context) error {
	if _, err := w.pool.Exec(ctx, `DELETE FROM alert_sends WHERE sent_at < now() - interval '2 days'`); err != nil {
		return err
	}
	if _, err := w.pool.Exec(ctx, `UPDATE posts SET alert_due_at = NULL
		WHERE alert_due_at IS NOT NULL AND (status <> 'active' OR moderation = 'rejected')`); err != nil {
		return err
	}
	_, err := w.pool.Exec(ctx, `UPDATE posts SET alert_due_at = NULL,
			alert_stage = CASE WHEN alert_stage = 'none' THEN 'initial' ELSE 'widened' END::alert_stage
		WHERE alert_due_at < now() - $1::interval`, fmt.Sprintf("%d seconds", int(maxLate.Seconds())))
	return err
}

type subRow struct {
	id, endpoint, p256dh, auth, lang string
	recent                           int
	already                          bool
}

// subsSQL finds the devices with a place that reaches the post. $1, $6, $7 are the cells
// covered for radius 2, 5 and 10 km. It starts from the places index (radius, cell) and
// UNION removes duplicates, so a device whose places overlap is found once and alerted once.
// It never scans every registration.
const subsSQL = `
WITH hit AS (
	SELECT subscription_id FROM push_subscription_areas WHERE radius_m = 2000 AND cell = ANY($1::text[]) AND subscription_id > $4::uuid
	UNION
	SELECT subscription_id FROM push_subscription_areas WHERE radius_m = 5000 AND cell = ANY($6::text[]) AND subscription_id > $4::uuid
	UNION
	SELECT subscription_id FROM push_subscription_areas WHERE radius_m = 10000 AND cell = ANY($7::text[]) AND subscription_id > $4::uuid
)
SELECT s.id::text, s.endpoint, coalesce(s.p256dh, ''), coalesce(s.auth, ''), s.lang,
	(SELECT count(*) FROM alert_sends a WHERE a.subscription_id = s.id AND a.sent_at > now() - interval '24 hours')::int,
	EXISTS (SELECT 1 FROM alert_sends a WHERE a.subscription_id = s.id AND a.post_id = $2::uuid)
FROM push_subscriptions s
WHERE s.id IN (SELECT subscription_id FROM hit)
	AND s.transport = 'webpush'
	AND (s.species_filter IS NULL OR $3::species = ANY (s.species_filter))
	AND NOT EXISTS (SELECT 1 FROM post_owner_push o WHERE o.post_id = $2::uuid AND o.endpoint = s.endpoint)
ORDER BY s.id LIMIT $5`

func (w *Worker) fanOut(ctx context.Context, j job) Result {
	var res Result
	c2, c5, c10 := CoverArea(j.lat, j.lon, 2000), CoverArea(j.lat, j.lon, 5000), CoverArea(j.lat, j.lon, 10000)
	res.Cells = len(c2) + len(c5) + len(c10)
	if res.Cells == 0 {
		return res
	}

	var sent, dropped, gone, failed atomic.Int64
	last := firstUUID
	for ctx.Err() == nil {
		// Re-check right before every batch: a post that was reunited, removed or
		// pulled back to review meanwhile is never alerted.
		ok, err := w.stillLive(ctx, j.id)
		if err == nil && !ok && last == firstUUID {
			w.unclaim(ctx, j.id)
		}
		if err != nil || !ok {
			break
		}
		rows, err := w.pool.Query(ctx, subsSQL, c2, j.id, j.species, last, subBatch, c5, c10)
		if err != nil {
			w.log.Warn("alerts subscription query failed", "reason", httpapi.SafeErr(err))
			break
		}
		subs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (subRow, error) {
			var s subRow
			return s, r.Scan(&s.id, &s.endpoint, &s.p256dh, &s.auth, &s.lang, &s.recent, &s.already)
		})
		if err != nil {
			w.log.Warn("alerts subscription read failed", "reason", httpapi.SafeErr(err))
			break
		}
		if len(subs) == 0 {
			break
		}
		last = subs[len(subs)-1].id
		res.Matched += len(subs)

		queue := make(chan subRow)
		var wg sync.WaitGroup
		for i := 0; i < w.workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for s := range queue {
					switch w.deliver(ctx, j, s) {
					case nil:
						sent.Add(1)
					case errDropped:
						dropped.Add(1)
					case posts.ErrPushGone:
						gone.Add(1)
					default:
						failed.Add(1)
					}
				}
			}()
		}
		for _, s := range subs {
			if s.already || s.recent >= w.cap {
				dropped.Add(1)
				continue
			}
			queue <- s
		}
		close(queue)
		wg.Wait()
		if len(subs) < subBatch {
			break
		}
	}
	res.Sent, res.Dropped, res.Gone, res.Failed = int(sent.Load()), int(dropped.Load()), int(gone.Load()), int(failed.Load())
	return res
}

func (w *Worker) stillLive(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := w.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM posts WHERE id = $1 AND status = 'active' AND moderation = 'approved')`, id).Scan(&ok)
	return ok, err
}

var (
	errNotSent = errors.New("not sent")
	errDropped = errors.New("dropped: cap reached or already alerted")
)

// reserve takes one of the device's alert slots for this post. The subscription
// row is locked (SELECT ... FOR UPDATE) for the count and the insert, so two
// fan-outs for the same device run one after the other and can never push it
// past the cap. It reports false when the cap is reached or the post was
// already alerted. The row is written before the send and removed again if the
// send fails.
func (w *Worker) reserve(ctx context.Context, postID, subID string) (bool, error) {
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var locked string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM push_subscriptions WHERE id = $1 FOR UPDATE`, subID).Scan(&locked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil // deleted meanwhile
		}
		return false, err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM alert_sends WHERE subscription_id = $1 AND sent_at > now() - interval '24 hours'`, subID).Scan(&n); err != nil {
		return false, err
	}
	if n >= w.cap {
		return false, nil
	}
	tag, err := tx.Exec(ctx, `INSERT INTO alert_sends (subscription_id, post_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, subID, postID)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	return true, tx.Commit(ctx)
}

// unclaim gives a stage 1 claim back when the post was no longer live at the
// first check and nothing was sent, so approving it again queues stage 1 again.
// A post with any alert_sends row keeps its stage (no second stage 1).
func (w *Worker) unclaim(ctx context.Context, id string) {
	// If the post was approved again between the check and now, the approve hook saw
	// stage 'initial' and queued nothing, so queue stage 1 here, in the same statement.
	if _, err := w.pool.Exec(ctx, `UPDATE posts SET alert_stage = 'none',
			alert_due_at = CASE WHEN status = 'active' AND moderation = 'approved' THEN now() END
		WHERE id = $1 AND alert_stage = 'initial'
			AND NOT EXISTS (SELECT 1 FROM alert_sends WHERE post_id = $1)`, id); err != nil && ctx.Err() == nil {
		w.log.Warn("alert claim not released", "reason", httpapi.SafeErr(err))
	}
}

// deliver sends one alert. It returns nil when sent, posts.ErrPushGone when the
// subscription was deleted, and another error otherwise.
func (w *Worker) deliver(ctx context.Context, j job, s subRow) error {
	ok, err := w.reserve(ctx, j.id, s.id)
	if err != nil {
		return errNotSent
	}
	if !ok {
		return errDropped
	}
	payload, _ := json.Marshal(push.AlertPayload{Type: "alert", PostID: j.id, Title: Title(s.lang, j.kind, j.species)})
	sctx, cancel := context.WithTimeout(ctx, sendTime)
	defer cancel()
	err = w.send.SendWith(sctx, posts.OwnerPush{Transport: "webpush", Endpoint: s.endpoint, P256dh: s.p256dh, Auth: s.auth}, payload,
		push.Options{TTL: 24 * time.Hour, Urgency: "high", Topic: push.TopicFor(w.topicKey, j.id), Alert: true})
	// A definite failure (4xx other than 429, connection refused, endpoint not
	// allowed) does not use up the cap: give the slot back (even if ctx ended). A
	// timeout or 5xx keeps it, because the push service may still deliver.
	if err != nil && push.IsDefinite(err) {
		rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer rcancel()
		if _, derr := w.pool.Exec(rctx, `DELETE FROM alert_sends WHERE subscription_id = $1 AND post_id = $2`, s.id, j.id); derr != nil {
			w.log.Warn("alert slot not released", "reason", httpapi.SafeErr(derr))
		}
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, posts.ErrPushGone):
		if _, err := w.pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE id = $1`, s.id); err != nil && ctx.Err() == nil {
			w.log.Warn("gone subscription not deleted", "reason", httpapi.SafeErr(err))
		}
		return posts.ErrPushGone
	}
	return errNotSent
}
