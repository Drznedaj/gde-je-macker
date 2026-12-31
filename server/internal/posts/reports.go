package posts

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const (
	reportsPerClient = 10 // per client address and hour
	maxReason        = 500
	// A post is held when this many different reporters report it within reportWindow (ADR 0008).
	reportThreshold = 3
	reportWindow    = 24 * time.Hour
)

// newReportLimits is the per-client limiter for post reports (per-post limit unused).
func newReportLimits() *msgLimits {
	l := newMsgLimits()
	l.perClient, l.perPost = reportsPerClient, 1<<30
	return l
}

// AddReport records one report of a public post. The same reporter hash twice
// is one report. When reportThreshold distinct reporters have an open report
// inside the window, the post is held (hidden like any held post) and a human
// log row is written, in the same transaction.
func (s *Store) AddReport(ctx context.Context, postID string, reporter []byte, reason string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Reports are accepted for visible posts, including kept reunited ones (gallery).
	var state string
	err = tx.QueryRow(ctx, `SELECT moderation::text FROM posts WHERE id = $1 AND
		((`+publicPredicate+`) OR (`+keptReportablePredicate("")+`)) FOR UPDATE`, postID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO reports (post_id, reason, reporter_hash) VALUES ($1, $2, $3)
		ON CONFLICT (post_id, reporter_hash) DO NOTHING`, postID, reason, reporter); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT reporter_hash) FROM reports
		WHERE post_id = $1 AND handled_at IS NULL AND created_at > now() - $2::interval`,
		postID, fmt.Sprintf("%d seconds", int(reportWindow.Seconds()))).Scan(&n); err != nil {
		return err
	}
	if n >= reportThreshold && (state == "pending" || state == "approved") {
		if _, err := tx.Exec(ctx, `UPDATE posts SET moderation = 'held' WHERE id = $1`, postID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO moderation_log (post_id, stage, verdict, reason)
			VALUES ($1, 'human', 'held', '3 reports')`, postID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (h *Handler) allowReport(r *http.Request) bool {
	k64, k48 := h.reportLimit.clientKeys(r, h.trusted)
	return h.reportLimit.allowK("reports", k64, k48, h.now())
}

type reportInput struct {
	Reason *string `json:"reason"`
}

// reportPost is public: anyone may report a visible post. The reporter is only
// an HMAC of the address under a key that changes every day.
func (h *Handler) reportPost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	var in reportInput
	if !decode(w, r, &in) {
		return
	}
	reason := ""
	if in.Reason != nil {
		reason = strings.TrimSpace(*in.Reason)
	}
	if n := utf8.RuneCountInString(reason); n < 1 || n > maxReason || hasNUL(reason) {
		writeValidation(w, fieldErrors{"reason": "must be 1-500 characters"})
		return
	}
	if h.reportLimit != nil && !h.allowReport(r) {
		w.Header().Set("Retry-After", "3600")
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	hash := h.reporter.Hash(reporterAddr(clientAddr(r, h.trusted)), h.now())
	switch err := h.store.AddReport(r.Context(), id, hash, reason); {
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusNotFound, "not_found")
	case err != nil:
		h.internal(w, "report post failed", err)
	default:
		// Same answer for a first and a repeated report.
		w.WriteHeader(http.StatusAccepted)
	}
}
