// Package alerts sends the lost/found pet alert to nearby devices after
// moderation approves a post, and widens it once for a lost post (ADR 0009).
//
// The queue is the posts table itself: the approve hook sets alert_due_at, the
// worker claims due posts with FOR UPDATE SKIP LOCKED and moves alert_stage in
// the same statement, so a restart or a second server never sends a stage twice.
package alerts

import (
	"context"
	_ "embed"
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
	"github.com/Drznedaj/gde-je-macker/server/internal/radius"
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

//go:embed default_radius.yaml
var defaultRadius []byte

// DefaultRadius is the embedded copy of config/radius.yaml. The container image
// only holds the server binary; a test keeps the copy identical to the config.
func DefaultRadius() (*radius.Config, error) { return radius.Parse(defaultRadius) }

// LoadRadius reads the table at path, or the embedded copy when path is empty.
func LoadRadius(path string) (*radius.Config, error) {
	if path == "" {
		return DefaultRadius()
	}
	return radius.Load(path)
}

// Sender is the part of push.Sender the worker uses (tests use a fake).
type Sender interface {
	SendWith(ctx context.Context, to posts.OwnerPush, payload []byte, o push.Options) error
}

// Result counts what one claimed post (one stage) did. It holds no ids.
type Result struct {
	Stage   int // 1 = initial, 2 = widened ring
	Cells   int // precision-6 cells covered (stage 2: ring cells only)
	Matched int // subscriptions found in those cells
	Sent    int
	Dropped int // skipped silently: 24 h cap reached or already alerted about this post
	Gone    int // push service said the subscription no longer exists (deleted)
	Failed  int
}

// Worker runs the alert fan-out.
type Worker struct {
	pool     *pgxpool.Pool
	send     Sender
	radius   *radius.Config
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
func NewWorker(pool *pgxpool.Pool, send Sender, rc *radius.Config, topicKey []byte, log *slog.Logger) *Worker {
	return &Worker{pool: pool, send: send, radius: rc, topicKey: topicKey, log: log, workers: DefaultWorkers, cap: DailyCap}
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

// job is a claimed post. It carries what the radius and the title need, nothing else.
type job struct {
	id                              string
	stage                           int
	kind, species                   string
	sex, neutered, outside, density string
	lat, lon                        float64
}

const claimCols = `p.id::text, p.kind::text, p.species::text, p.sex::text, p.neutered::text, p.goes_outside::text,
	coalesce(p.density::text, ''), ST_Y(p.last_seen_point::geometry), ST_X(p.last_seen_point::geometry)`

// Stage 1: approved + active, never alerted. A lost post gets its stage 2 due
// time now; a found post has no stage 2.
const claimStage1 = `
WITH c AS (
	SELECT id FROM posts
	WHERE alert_stage = 'none' AND alert_due_at <= now() AND status = 'active' AND moderation = 'approved'
		AND kind IS NOT NULL AND last_seen_point IS NOT NULL
		AND ($2::uuid[] IS NULL OR id = ANY($2::uuid[]))
	ORDER BY alert_due_at LIMIT $1
	FOR UPDATE SKIP LOCKED)
UPDATE posts p SET alert_stage = 'initial',
	alert_due_at = CASE WHEN p.kind = 'lost' THEN now() + $3::interval END
FROM c WHERE p.id = c.id
RETURNING ` + claimCols

// Stage 2: only a lost post that is still active and approved.
const claimStage2 = `
WITH c AS (
	SELECT id FROM posts
	WHERE alert_stage = 'initial' AND alert_due_at <= now() AND status = 'active' AND moderation = 'approved'
		AND kind = 'lost' AND last_seen_point IS NOT NULL
		AND ($2::uuid[] IS NULL OR id = ANY($2::uuid[]))
	ORDER BY alert_due_at LIMIT $1
	FOR UPDATE SKIP LOCKED)
UPDATE posts p SET alert_stage = 'widened', alert_due_at = NULL
FROM c WHERE p.id = c.id
RETURNING ` + claimCols

func (w *Worker) claim(ctx context.Context, stage int) ([]job, error) {
	q, args := claimStage1, []any{claimBatch, w.only, fmt.Sprintf("%d hours", w.radius.Stage2AfterHours)}
	if stage == 2 {
		q, args = claimStage2, args[:2]
	}
	rows, err := w.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (job, error) {
		j := job{stage: stage}
		return j, r.Scan(&j.id, &j.kind, &j.species, &j.sex, &j.neutered, &j.outside, &j.density, &j.lat, &j.lon)
	})
}

// Tick claims due posts (both stages) and sends their alerts. It returns one
// Result per claimed post.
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
	for _, stage := range []int{1, 2} {
		jobs, err := w.claim(ctx, stage)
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
			// Counts only: never a post id, endpoint or cell.
			w.log.Info("alert sent", "stage", r.Stage, "cells", r.Cells, "matched", r.Matched,
				"sent", r.Sent, "dropped", r.Dropped, "gone", r.Gone, "failed", r.Failed)
			out = append(out, r)
		}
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

const subsSQL = `
SELECT s.id::text, s.endpoint, coalesce(s.p256dh, ''), coalesce(s.auth, ''), s.lang,
	(SELECT count(*) FROM alert_sends a WHERE a.subscription_id = s.id AND a.sent_at > now() - interval '24 hours')::int,
	EXISTS (SELECT 1 FROM alert_sends a WHERE a.subscription_id = s.id AND a.post_id = $2::uuid)
FROM push_subscriptions s
WHERE s.cells && $1::text[]
	AND ($3::text[] IS NULL OR NOT (s.cells && $3::text[]))
	AND s.transport = 'webpush'
	AND (s.species_filter IS NULL OR $4::species = ANY (s.species_filter))
	AND s.id > $5::uuid
	AND NOT EXISTS (SELECT 1 FROM post_owner_push o WHERE o.post_id = $2::uuid AND o.endpoint = s.endpoint)
ORDER BY s.id LIMIT $6`

func (w *Worker) fanOut(ctx context.Context, j job) Result {
	res := Result{Stage: j.stage}
	rad := w.radius.Calculate(radius.Input{
		Species: radius.Species(j.species), GoesOutside: radius.GoesOutside(j.outside),
		Sex: radius.Sex(j.sex), Neutered: radius.Neutered(j.neutered), Density: densityOf(j.density),
	})
	inner := Cover(j.lat, j.lon, rad.Stage1M)
	cells, exclude := inner, []string(nil)
	if j.stage == 2 {
		cells, exclude = Ring(Cover(j.lat, j.lon, rad.Stage2M), inner), inner
	}
	res.Cells = len(cells)
	if len(cells) == 0 {
		return res
	}

	var sent, dropped, gone, failed atomic.Int64
	last := firstUUID
	for ctx.Err() == nil {
		// Re-check right before every batch: a post that was reunited, removed or
		// pulled back to review meanwhile is never alerted.
		ok, err := w.stillLive(ctx, j.id)
		if err == nil && !ok && j.stage == 1 && last == firstUUID {
			w.unclaim(ctx, j.id)
		}
		if err != nil || !ok {
			break
		}
		rows, err := w.pool.Query(ctx, subsSQL, cells, j.id, exclude, j.species, last, subBatch)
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

func densityOf(s string) radius.Density {
	// NULL density stays the urban baseline until the classifier exists (ADR 0009).
	if s == "rural" {
		return radius.DensityRural
	}
	return radius.DensityUrban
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

// LoadRadiusFromEnv is LoadRadius with the path from RADIUS_CONFIG.
func LoadRadiusFromEnv(lookup func(string) (string, bool)) (*radius.Config, error) {
	p, _ := lookup("RADIUS_CONFIG")
	return LoadRadius(p)
}
