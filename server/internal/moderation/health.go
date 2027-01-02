package moderation

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
)

const (
	// aiFailingFor is how long AI checks must have been failing to need attention.
	aiFailingFor = 15 * time.Minute
	// heldWaitingFor is how long a held post or message may wait for a decision.
	heldWaitingFor = 30 * time.Minute
	// healthCacheFor keeps the answer in memory so the address cannot load the database.
	healthCacheFor = 30 * time.Second
)

// SetHealthTiming changes how long AI checks must fail before the health
// address says attention, how long its answer is kept and the retry delay.
// For the browser-test build only; zero keeps the value.
func (w *Worker) SetHealthTiming(failingFor, cacheFor, retry time.Duration) {
	w.healthMu.Lock()
	defer w.healthMu.Unlock()
	if failingFor > 0 {
		w.failingFor = failingFor
	}
	if cacheFor > 0 {
		w.cacheFor = cacheFor
	}
	if retry > 0 {
		w.cfg.Retry.Backoff = []time.Duration{retry}
	}
}

// markAI records whether a check reached the AI (ok) or could not (outage).
func (w *Worker) markAI(ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case ok:
		w.aiFailSince = time.Time{}
	case w.aiFailSince.IsZero():
		w.aiFailSince = w.now()
	}
}

// needsAttention reports whether a person should look. It answers nothing else.
func (w *Worker) needsAttention(ctx context.Context) bool {
	w.mu.Lock()
	failing := !w.aiFailSince.IsZero() && w.now().Sub(w.aiFailSince) >= w.failingFor
	w.mu.Unlock()
	if w.capUsed() {
		return true
	}
	// An outage counts only while an active post is still waiting for a check; a held
	// post waits from the newest "held" log row (updated_at only when there is none);
	// a held message counts only on an active post, like the admin list. A kept post counts
	// the same way while held, and while an open report hides it (from the oldest open report).
	// A reported post that is still visible raises no alarm.
	var waiting bool
	err := w.pool.QueryRow(ctx, `SELECT
		($3::boolean AND EXISTS (SELECT 1 FROM posts WHERE moderation = 'pending' AND status = 'active'
			AND ($4::text[] IS NULL OR id::text = ANY($4))))
		OR EXISTS (SELECT 1 FROM posts WHERE moderation = 'pending' AND status = 'active' AND updated_at < now() - $1::interval)
		OR EXISTS (SELECT 1 FROM posts p WHERE p.moderation = 'held' AND (p.status = 'active' OR (p.status = 'reunited' AND p.keep_after_reunion))
			AND ($4::text[] IS NULL OR p.id::text = ANY($4))
			AND COALESCE((SELECT max(l.created_at) FROM moderation_log l WHERE l.post_id = p.id AND l.verdict = 'held'), p.updated_at) < now() - $2::interval)
		OR EXISTS (SELECT 1 FROM posts p WHERE p.status = 'reunited' AND p.keep_after_reunion AND p.moderation IN ('pending', 'approved')
			AND ($4::text[] IS NULL OR p.id::text = ANY($4))
			AND (SELECT min(r.created_at) FROM reports r WHERE r.post_id = p.id AND r.handled_at IS NULL) < now() - $2::interval)
		OR EXISTS (SELECT 1 FROM post_messages m JOIN posts p ON p.id = m.post_id
			WHERE m.moderation = 'held' AND p.status = 'active' AND m.created_at < now() - $2::interval)`,
		fmt.Sprintf("%d seconds", int(w.cfg.Retry.StaleAfter.Seconds())),
		fmt.Sprintf("%d seconds", int(heldWaitingFor.Seconds())),
		failing, w.only).Scan(&waiting)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Warn("moderation health check failed", "reason", httpapi.SafeErr(err))
		}
		return true
	}
	return waiting
}

// Attention is the answer, kept for 30 seconds.
func (w *Worker) Attention(ctx context.Context) bool {
	w.healthMu.Lock()
	defer w.healthMu.Unlock()
	if !w.healthAt.IsZero() && time.Since(w.healthAt) < w.cacheFor {
		return w.healthAttn
	}
	attn := w.needsAttention(ctx)
	if ctx.Err() != nil {
		// The caller went away; the answer may come from a failed query. Do not keep it.
		return attn
	}
	w.healthAttn, w.healthAt = attn, time.Now()
	return w.healthAttn
}

// MountHealth registers GET /health/moderation on the versioned mux. The body
// is one word, ok or attention: no numbers, ids or reasons.
func (w *Worker) MountHealth(v1 *http.ServeMux) {
	v1.HandleFunc("GET /health/moderation", func(rw http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.Header().Set("Cache-Control", "no-store")
		if w.Attention(ctx) {
			rw.WriteHeader(http.StatusServiceUnavailable)
			_, _ = rw.Write([]byte("attention\n"))
			return
		}
		_, _ = rw.Write([]byte("ok\n"))
	})
}
