package moderation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

const (
	batchSize = 5
	// lease hides a claimed post from other workers while it is being checked.
	lease = 3 * time.Minute
	// capRetry is how long posts wait when the daily cap is used up.
	capRetry = 15 * time.Minute
	// staleWarnEvery limits the "pending too long" warning to once per period.
	staleWarnEvery = 15 * time.Minute
)

// Worker checks pending posts in the background.
type Worker struct {
	pool   *pgxpool.Pool
	files  storage.Store
	client Client
	cfg    Config
	log    *slog.Logger
	now    func() time.Time
	loc    *time.Location
	only   []string // tests: restrict the worker to these post ids (nil = all)

	mu        sync.Mutex
	capDay    string
	capCalls  int
	staleWarn time.Time
	// aiFailSince is when AI checks began failing (zero = working).
	aiFailSince time.Time

	healthMu   sync.Mutex
	healthAt   time.Time
	healthAttn bool
	failingFor time.Duration
	cacheFor   time.Duration
}

// NewWorker creates the worker. client is Stub in development and test.
func NewWorker(pool *pgxpool.Pool, files storage.Store, client Client, cfg Config, log *slog.Logger) *Worker {
	return &Worker{pool: pool, files: files, client: client, cfg: cfg, log: log, now: time.Now, loc: Location(), failingFor: aiFailingFor, cacheFor: healthCacheFor}
}

// Run checks pending posts every interval until ctx ends.
func (w *Worker) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		for {
			n, err := w.Tick(ctx)
			if err != nil && ctx.Err() == nil {
				w.log.Warn("moderation tick failed", "reason", httpapi.SafeErr(err))
			}
			if err != nil || n < batchSize {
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

// claimed is a pending post taken by this worker.
type claimed struct {
	id                string
	kind, species     string
	name, description string
	contact           string
	updatedAt         time.Time
	createdAt         time.Time
	attempts          int
}

// claim takes up to batchSize due pending posts, oldest first. SKIP LOCKED plus
// the lease keep two workers (or two servers) off the same post.
func (w *Worker) claim(ctx context.Context) ([]claimed, error) {
	rows, err := w.pool.Query(ctx, `
		WITH c AS (
			SELECT id FROM posts
			WHERE moderation = 'pending' AND status = 'active'
				AND (moderation_next_at IS NULL OR moderation_next_at <= now())
				AND ($3::uuid[] IS NULL OR id = ANY($3::uuid[]))
			ORDER BY created_at LIMIT $1
			FOR UPDATE SKIP LOCKED)
		UPDATE posts p SET moderation_next_at = now() + $2::interval FROM c WHERE p.id = c.id
		RETURNING p.id::text, coalesce(p.kind::text, ''), coalesce(p.species::text, ''), coalesce(p.name, ''),
			p.description, coalesce(p.contact, ''), p.updated_at, p.created_at, p.moderation_attempts`,
		batchSize, fmt.Sprintf("%d seconds", int(lease.Seconds())), w.only)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (claimed, error) {
		var c claimed
		return c, r.Scan(&c.id, &c.kind, &c.species, &c.name, &c.description, &c.contact, &c.updatedAt, &c.createdAt, &c.attempts)
	})
	sort.Slice(out, func(i, j int) bool { return out[i].createdAt.Before(out[j].createdAt) })
	return out, err
}

// Tick checks one batch and returns how many posts it claimed.
func (w *Worker) Tick(ctx context.Context) (int, error) {
	w.warnStale(ctx)
	ps, err := w.claim(ctx)
	if err != nil {
		return 0, err
	}
	capped := false
	for _, p := range ps {
		if ctx.Err() != nil {
			break
		}
		switch err := w.process(ctx, p); {
		case errors.Is(err, errCapped):
			capped = true
		case err != nil && ctx.Err() == nil:
			// Never the post content or id: only the error category.
			w.log.Warn("moderation could not save a verdict, post stays pending", "reason", httpapi.SafeErr(err))
		}
	}
	if capped {
		w.log.Warn("moderation daily LLM cap reached: posts stay pending", "cap", w.cfg.LLM.DailyCap)
	}
	return len(ps), nil
}

// maxAnswerRetries is how many more tries an unusable AI answer gets (cut off,
// empty, not the schema) before the post is held for a human.
const maxAnswerRetries = 2

var errCapped = errors.New("daily cap reached")

// logRow is one moderation_log row.
type logRow struct {
	stage, verdict, reason, model string
}

func (w *Worker) process(ctx context.Context, p claimed) error {
	hit, ok := w.cfg.CheckRules(RuleInput{Name: p.name, Description: p.description, Contact: p.contact})
	if ok {
		return w.finish(ctx, p, hit.Action, logRow{"deterministic", hit.Action, hit.Reason, ""})
	}
	pass := logRow{"deterministic", "pending", "no rule hit", ""}

	if w.capUsed() {
		w.deferPost(ctx, p, capRetry, false)
		return errCapped
	}
	photos, hold, err := w.loadPhotos(ctx, p.id)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Warn("moderation could not read photos, post stays pending", "reason", httpapi.SafeErr(err))
			w.deferPost(ctx, p, w.backoff(p.attempts), true)
		}
		return nil
	}
	if hold != "" {
		return w.finish(ctx, p, "held", pass, logRow{"llm", "held", hold, w.cfg.Model})
	}
	if !w.takeCall() {
		w.deferPost(ctx, p, capRetry, false)
		return errCapped
	}
	v, err := w.client.Check(ctx, Content{Kind: p.kind, Species: p.species, Name: p.name, Description: p.description, Photos: photos})
	if err != nil {
		if ctx.Err() != nil {
			return nil // shutting down: the lease expires and the post is checked again
		}
		var inc *IncompleteError
		if errors.As(err, &inc) {
			w.markAI(true) // the AI answered, the answer was unusable
			// A failed check, not a verdict: retry, then hold. Numbers and the enum only.
			w.log.Warn("moderation AI answer unusable", "attempt", p.attempts+1, "why", inc.Why,
				"stop_reason", inc.StopReason, "output_tokens", inc.OutputTokens)
			if p.attempts >= maxAnswerRetries {
				reason := fmt.Sprintf("AI gave no usable answer after %d tries (%s, stop_reason %s)", p.attempts+1, inc.Why, inc.StopReason)
				return w.finish(ctx, p, "held", pass, logRow{"llm", "held", reason, w.cfg.Model})
			}
			w.deferPost(ctx, p, w.backoff(p.attempts), true)
			return nil
		}
		// Outage: nothing is approved. Only the error category is logged, never post content.
		w.markAI(false)
		w.log.Warn("moderation AI unavailable, post stays pending", "attempt", p.attempts+1, "reason", transientReason(err))
		w.deferPost(ctx, p, w.backoff(p.attempts), true)
		return nil
	}
	w.markAI(true)
	w.log.Info("moderation AI answered", "stop_reason", v.StopReason, "output_tokens", v.OutputTokens)
	state := map[string]string{VerdictApprove: "approved", VerdictHold: "held", VerdictReject: "rejected"}[v.Verdict]
	return w.finish(ctx, p, state, pass, logRow{"llm", state, v.Reason, v.Model})
}

func transientReason(err error) string {
	if errors.Is(err, ErrTransient) {
		return err.Error()
	}
	return httpapi.SafeErr(err)
}

func (w *Worker) backoff(attempts int) time.Duration {
	b := w.cfg.Retry.Backoff
	return b[min(attempts, len(b)-1)]
}

// loadPhotos reads the post's photos (at most max_photos) as small JPEGs. A
// non-empty hold reason means a photo cannot be shown to the model, so a human
// decides. A database or storage error is returned as err (an outage: the post
// stays pending and is retried).
func (w *Worker) loadPhotos(ctx context.Context, postID string) (photos [][]byte, hold string, err error) {
	rows, err := w.pool.Query(ctx, `SELECT id::text FROM post_photos WHERE post_id = $1 ORDER BY position LIMIT $2`, postID, w.cfg.LLM.MaxPhotos)
	if err != nil {
		return nil, "", err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, "", err
	}
	for _, id := range ids {
		f, _, err := w.files.Get(ctx, id+".webp")
		if errors.Is(err, storage.ErrNotFound) {
			// The model must see every photo before a post is approved: a human decides.
			return nil, "a photo file is missing", nil
		}
		if err != nil {
			return nil, "", err
		}
		jpg, err := PreparePhoto(f, w.cfg.LLM.PhotoMaxSide)
		f.Close()
		if err != nil {
			return nil, "a photo could not be read", nil
		}
		photos = append(photos, jpg)
	}
	return photos, "", nil
}

// capUsed reports whether the daily cap is already used up.
func (w *Worker) capUsed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rollDay()
	return w.capCalls >= w.cfg.LLM.DailyCap
}

// takeCall counts one LLM call against the daily cap (failed calls count too).
func (w *Worker) takeCall() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rollDay()
	if w.capCalls >= w.cfg.LLM.DailyCap {
		return false
	}
	w.capCalls++
	return true
}

func (w *Worker) rollDay() {
	if d := w.now().In(w.loc).Format(time.DateOnly); d != w.capDay {
		w.capDay, w.capCalls = d, 0
	}
}

// deferPost keeps the post pending and not due for delay. Only a call that
// really failed counts as an attempt (the cap does not).
func (w *Worker) deferPost(ctx context.Context, p claimed, delay time.Duration, failed bool) {
	inc := 0
	if failed {
		inc = 1
	}
	if _, err := w.pool.Exec(ctx, `UPDATE posts SET moderation_attempts = LEAST(moderation_attempts + $4, 1000),
			moderation_next_at = now() + $2::interval
		WHERE id = $1 AND moderation = 'pending' AND updated_at = $3`,
		p.id, fmt.Sprintf("%d seconds", int(delay.Seconds())), p.updatedAt, inc); err != nil && ctx.Err() == nil {
		w.log.Warn("moderation retry not saved", "reason", httpapi.SafeErr(err))
	}
}

// finish stores the verdict and the log rows in one transaction. If the post
// changed in the meantime (an edit bumps updated_at and sets it pending again)
// nothing is written and the new version is checked on its own.
func (w *Worker) finish(ctx context.Context, p claimed, state string, rows ...logRow) error {
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Approve hook (ADR 0009): the first approval queues the alert job; the alerts worker picks it up.
	tag, err := tx.Exec(ctx, `UPDATE posts SET moderation = $2::moderation_state, moderation_attempts = 0, moderation_next_at = NULL,
			alert_due_at = CASE WHEN $2::moderation_state = 'approved' AND alert_stage = 'none' AND status = 'active' THEN now() ELSE alert_due_at END
		WHERE id = $1 AND moderation = 'pending' AND updated_at = $3`, p.id, state, p.updatedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	for _, r := range rows {
		if _, err := tx.Exec(ctx, `INSERT INTO moderation_log (post_id, stage, verdict, reason, model)
			VALUES ($1, $2::moderation_stage, $3::moderation_state, $4, NULLIF($5, ''))`,
			p.id, r.stage, r.verdict, truncate(r.reason, 1000), r.model); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// warnStale logs, at most every 15 minutes, how many posts have waited longer
// than retry.stale_after. Counts only: never post content or ids.
func (w *Worker) warnStale(ctx context.Context) {
	w.mu.Lock()
	due := w.now().Sub(w.staleWarn) >= staleWarnEvery
	if due {
		w.staleWarn = w.now()
	}
	w.mu.Unlock()
	if !due {
		return
	}
	var n int
	err := w.pool.QueryRow(ctx, `SELECT count(*) FROM posts WHERE moderation = 'pending' AND status = 'active'
		AND updated_at < now() - $1::interval`, fmt.Sprintf("%d seconds", int(w.cfg.Retry.StaleAfter.Seconds()))).Scan(&n)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Warn("moderation stale check failed", "reason", httpapi.SafeErr(err))
		}
		return
	}
	if n > 0 {
		w.log.Warn("posts have been pending moderation for too long", "count", n, "after", w.cfg.Retry.StaleAfter.String())
	}
}
