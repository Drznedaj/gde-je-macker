package admin

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

const (
	maxReasons = 5  // latest moderation_log rows shown per post
	maxReports = 20 // open report reasons shown per post (the count is complete)
)

// Photo is one photo of a post, served by GET /admin/media/{file} (also for held posts).
type Photo struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// Reason is one moderation_log row.
type Reason struct {
	Stage     string    `json:"stage"`
	Verdict   string    `json:"verdict"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

// Report is one open abuse report (no reporter data exists to show).
type Report struct {
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

// Post is a post to judge. It has no contact, chip, token or location fields on purpose.
type Post struct {
	ID          string    `json:"id"`
	Version     string    `json:"version"` // send back with a decision or delete (409 when the post changed)
	Status      string    `json:"status"`  // active, expired, reunited
	Kept        bool      `json:"kept"`    // a found pet in the public gallery: no kind or species
	Visible     bool      `json:"visible"` // shown on the public page right now
	Moderation  string    `json:"moderation"`
	Kind        string    `json:"kind"`
	Species     string    `json:"species"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
	Photos      []Photo   `json:"photos"`
	Reasons     []Reason  `json:"reasons"`
	ReportCount int       `json:"report_count"`
	Reports     []Report  `json:"reports"`
}

// Message is a held private message with its post id.
type Message struct {
	ID        string    `json:"id"`
	PostID    string    `json:"post_id"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// Queue is the response of GET /admin/queue.
type Queue struct {
	Posts        []Post    `json:"posts"` // held active posts, and kept posts that need a person
	Messages     []Message `json:"messages"`
	WaitingForAI []Post    `json:"waiting_for_ai"`
	Reported     []Post    `json:"reported"` // visible active posts with an open report
	Rejected     []Post    `json:"rejected"` // hidden posts, newest decision first
}

const openReport = `EXISTS (SELECT 1 FROM reports r WHERE r.post_id = p.id AND r.handled_at IS NULL)`

// versionExpr changes whenever the text, photos, status or moderation of a post
// changes, or a report arrives or is handled. updated_at alone is not enough:
// moderation changes do not touch it.
const versionExpr = `md5(concat_ws('|', p.updated_at::text, p.status::text, p.moderation::text, p.keep_after_reunion::text,
	p.name, p.description,
	(SELECT coalesce(string_agg(pp.id::text, ',' ORDER BY pp.position), '') FROM post_photos pp WHERE pp.post_id = p.id),
	(SELECT coalesce(max(l.id), 0)::text FROM moderation_log l WHERE l.post_id = p.id),
	(SELECT count(*)::text || ':' || coalesce(max(r.created_at)::text, '') FROM reports r WHERE r.post_id = p.id AND r.handled_at IS NULL)))`

// keptNow selects kept posts (a found pet in the gallery).
const keptNow = `(p.status = 'reunited' AND p.keep_after_reunion)`

// visibleExpr is true while the post shows on its public page.
const visibleExpr = `((p.status = 'active' AND p.moderation IN ('pending', 'approved') AND p.expires_at > now())
	OR (` + keptNow + ` AND p.name IS NOT NULL AND p.moderation IN ('pending', 'approved') AND NOT ` + openReport + `))`

// loadPosts loads at most 100 posts of any status. where and order use the alias p.
func (h *Handler) loadPosts(ctx context.Context, where, order string, args ...any) ([]Post, error) {
	rows, err := h.pool.Query(ctx, `SELECT p.id::text, `+versionExpr+`, p.status::text, `+keptNow+`, `+visibleExpr+`,
			p.moderation::text, coalesce(p.kind::text, ''), coalesce(p.species::text, ''),
			coalesce(p.name, ''), p.description, p.created_at
		FROM posts p WHERE (`+where+`) ORDER BY `+order+` LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Post, error) {
		p := Post{Photos: []Photo{}, Reasons: []Reason{}, Reports: []Report{}}
		return p, r.Scan(&p.ID, &p.Version, &p.Status, &p.Kept, &p.Visible, &p.Moderation, &p.Kind, &p.Species, &p.Name, &p.Description, &p.CreatedAt)
	})
	if err != nil || len(ps) == 0 {
		return []Post{}, err
	}
	idx := make(map[string]*Post, len(ps))
	ids := make([]string, len(ps))
	for i := range ps {
		idx[ps[i].ID] = &ps[i]
		ids[i] = ps[i].ID
	}

	prow, err := h.pool.Query(ctx, `SELECT post_id::text, id::text FROM post_photos WHERE post_id = ANY($1::uuid[]) ORDER BY post_id, position`, ids)
	if err != nil {
		return nil, err
	}
	for prow.Next() {
		var pid, id string
		if err := prow.Scan(&pid, &id); err != nil {
			return nil, err
		}
		idx[pid].Photos = append(idx[pid].Photos, Photo{ID: id, URL: "/api/v1/admin/media/" + id + ".webp"})
	}
	if err := prow.Err(); err != nil {
		return nil, err
	}

	lrow, err := h.pool.Query(ctx, `SELECT post_id::text, stage::text, verdict::text, coalesce(reason, ''), created_at
		FROM moderation_log WHERE post_id = ANY($1::uuid[]) ORDER BY id DESC`, ids)
	if err != nil {
		return nil, err
	}
	for lrow.Next() {
		var pid string
		var r Reason
		if err := lrow.Scan(&pid, &r.Stage, &r.Verdict, &r.Reason, &r.CreatedAt); err != nil {
			return nil, err
		}
		if p := idx[pid]; len(p.Reasons) < maxReasons {
			p.Reasons = append(p.Reasons, r) // newest first
		}
	}
	if err := lrow.Err(); err != nil {
		return nil, err
	}

	rrow, err := h.pool.Query(ctx, `SELECT post_id::text, reason, created_at FROM reports
		WHERE post_id = ANY($1::uuid[]) AND handled_at IS NULL ORDER BY created_at, id`, ids)
	if err != nil {
		return nil, err
	}
	for rrow.Next() {
		var pid string
		var r Report
		if err := rrow.Scan(&pid, &r.Reason, &r.CreatedAt); err != nil {
			return nil, err
		}
		p := idx[pid]
		p.ReportCount++
		if len(p.Reports) < maxReports {
			p.Reports = append(p.Reports, r)
		}
	}
	return ps, rrow.Err()
}

func (h *Handler) loadMessages(ctx context.Context) ([]Message, error) {
	rows, err := h.pool.Query(ctx, `SELECT m.id::text, m.post_id::text, m.body, m.created_at
		FROM post_messages m JOIN posts p ON p.id = m.post_id
		WHERE m.moderation = 'held' AND p.status = 'active'
		ORDER BY m.created_at, m.id LIMIT 100`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Message, error) {
		var m Message
		return m, r.Scan(&m.ID, &m.PostID, &m.Body, &m.CreatedAt)
	})
	if out == nil {
		out = []Message{}
	}
	return out, err
}

func (h *Handler) queue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := Queue{}
	var err error
	if q.Posts, err = h.loadPosts(ctx, `(p.status = 'active' AND p.moderation = 'held')
		OR (`+keptNow+` AND p.moderation <> 'rejected' AND (p.moderation IN ('held', 'pending') OR `+openReport+`))`, `p.created_at, p.id`); err != nil {
		h.internal(w, "queue", err)
		return
	}
	if q.Messages, err = h.loadMessages(ctx); err != nil {
		h.internal(w, "queue", err)
		return
	}
	if q.WaitingForAI, err = h.loadPosts(ctx, `p.status = 'active' AND p.moderation = 'pending' AND p.updated_at < now() - interval '2 hours'`, `p.created_at, p.id`); err != nil {
		h.internal(w, "queue", err)
		return
	}
	if q.Reported, err = h.loadPosts(ctx, `p.status = 'active' AND p.moderation IN ('pending', 'approved') AND p.expires_at > now() AND `+openReport,
		`(SELECT min(r.created_at) FROM reports r WHERE r.post_id = p.id AND r.handled_at IS NULL), p.id`); err != nil {
		h.internal(w, "queue", err)
		return
	}
	if q.Rejected, err = h.loadPosts(ctx, `p.moderation = 'rejected'`,
		`coalesce((SELECT max(l.created_at) FROM moderation_log l WHERE l.post_id = p.id AND l.verdict = 'rejected'), p.updated_at) DESC, p.id`); err != nil {
		h.internal(w, "queue", err)
		return
	}
	writeJSON(w, http.StatusOK, q)
}

// ---- decisions ----

type decisionInput struct {
	Verdict string  `json:"verdict"`
	Note    *string `json:"note"`
	Version *string `json:"version"`
}

// readDecision parses and validates the body; it writes the error response itself.
// state is the moderation state the verdict leads to. A post decision must carry
// the version it was made on (needVersion).
func readDecision(w http.ResponseWriter, r *http.Request, needVersion bool) (state, note, version string, ok bool) {
	var in decisionInput
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodySize))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "too_large")
		} else {
			writeErr(w, http.StatusBadRequest, "invalid_json")
		}
		return "", "", "", false
	}
	fields := map[string]string{}
	switch in.Verdict {
	case "approve":
		state = "approved"
	case "reject":
		state = "rejected"
	default:
		fields["verdict"] = "must be approve or reject"
	}
	if in.Note != nil {
		note = strings.TrimSpace(*in.Note)
		if utf8.RuneCountInString(note) > maxNote {
			fields["note"] = "must be at most 500 characters"
		}
	}
	if needVersion {
		if in.Version == nil || *in.Version == "" || len(*in.Version) > 64 {
			fields["version"] = "required"
		} else {
			version = *in.Version
		}
	}
	if len(fields) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "validation_failed", "fields": fields})
		return "", "", "", false
	}
	return state, note, version, true
}

var (
	errNotFound = errors.New("not found")
	errDecided  = errors.New("already decided")
	errStale    = errors.New("post changed")
)

// lockPost locks the post row and checks the version the admin saw. It returns
// the current moderation state, with "+reported" appended when a report is open.
func lockPost(ctx context.Context, tx pgx.Tx, id, version string) (string, error) {
	// Lock first, then read state, reports and version in a second statement, so
	// the read sees everything committed up to the moment the lock was granted.
	var locked string
	err := tx.QueryRow(ctx, `SELECT p.id::text FROM posts p WHERE p.id = $1 FOR UPDATE OF p`, id).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotFound
	}
	if err != nil {
		return "", err
	}
	var cur, ver string
	var reported bool
	err = tx.QueryRow(ctx, `SELECT p.moderation::text, `+versionExpr+`, `+openReport+` FROM posts p WHERE p.id = $1`, id).Scan(&cur, &ver, &reported)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotFound
	}
	if err != nil {
		return "", err
	}
	if subtle.ConstantTimeCompare([]byte(ver), []byte(version)) != 1 {
		return "", errStale
	}
	if reported {
		return cur + "+reported", nil
	}
	return cur, nil
}

// decidePostTx sets the post state, writes the human log row and marks its
// reports handled, in one transaction. Hide (reject) works on pending, approved
// and held posts; restore (approve) on pending, held and rejected ones, and on an
// approved post with an open report ("U redu"). The status of the post (active,
// expired, found, kept) does not matter.
func (h *Handler) decidePostTx(ctx context.Context, id, state, note, version string) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	cur, err := lockPost(ctx, tx, id, version)
	if err != nil {
		return err
	}
	base, _, _ := strings.Cut(cur, "+")
	reported := cur != base
	switch {
	case state == "rejected" && (base == "pending" || base == "approved" || base == "held"):
	case state == "approved" && (base == "pending" || base == "held" || base == "rejected"):
	case state == "approved" && base == "approved" && reported:
	default:
		return errDecided
	}
	// Approve hook (ADR 0009): the first approval queues the alert job; the alerts worker picks it up.
	// Hiding clears an alert that has not gone out yet.
	if _, err := tx.Exec(ctx, `UPDATE posts SET moderation = $2::moderation_state, moderation_attempts = 0, moderation_next_at = NULL,
			alert_due_at = CASE WHEN $2::moderation_state = 'approved' AND alert_stage = 'none' AND status = 'active' THEN now()
				WHEN $2::moderation_state = 'rejected' THEN NULL ELSE alert_due_at END
		WHERE id = $1`, id, state); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO moderation_log (post_id, stage, verdict, reason) VALUES ($1, 'human', $2::moderation_state, NULLIF($3, ''))`, id, state, note); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE reports SET handled_at = now() WHERE post_id = $1 AND handled_at IS NULL`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// deletePostTx removes the post for good, exactly like the owner's delete (same
// anonymous outcome row). The version check and the delete are one transaction.
func (h *Handler) deletePostTx(ctx context.Context, id, version string) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := lockPost(ctx, tx, id, version); err != nil {
		return err
	}
	photos, err := posts.DeleteWithOutcome(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, p := range photos {
		_ = h.files.Delete(fctx, p+".webp")
	}
	return nil
}

// decideMessageTx approves (shown in the owner's box) or rejects a held message.
// It returns the post id when this call changed the message (the update only matches a
// held message, so that happens at most once per message).
func (h *Handler) decideMessageTx(ctx context.Context, id, state string) (string, error) {
	var postID string
	err := h.pool.QueryRow(ctx, `UPDATE post_messages SET moderation = $2::moderation_state WHERE id = $1 AND moderation = 'held' RETURNING post_id::text`, id, state).Scan(&postID)
	if err == nil {
		return postID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var exists bool
	if err := h.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM post_messages WHERE id = $1)`, id).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		return "", errNotFound
	}
	return "", errDecided
}

func (h *Handler) decideMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	state, _, _, ok := readDecision(w, r, false)
	if !ok {
		return
	}
	postID, err := h.decideMessageTx(r.Context(), id, state)
	if err == nil && state == "approved" && postID != "" && h.notify != nil {
		h.notify(postID) // same push an unheld message would have sent
	}
	if h.writeFailure(w, "message_decision", err) {
		return
	}
	h.log.Info("admin decision", "action", "message_decision", "verdict", state)
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "moderation": state})
}

// writeFailure answers for a non-nil error and reports whether it did.
func (h *Handler) writeFailure(w http.ResponseWriter, action string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, errNotFound):
		h.log.Warn("admin action refused", "action", action, "reason", "not_found")
		writeErr(w, http.StatusNotFound, "not_found")
	case errors.Is(err, errDecided):
		h.log.Warn("admin action refused", "action", action, "reason", "already_decided")
		writeErr(w, http.StatusConflict, "already_decided")
	case errors.Is(err, errStale):
		h.log.Warn("admin action refused", "action", action, "reason", "version_changed")
		writeErr(w, http.StatusConflict, "version_changed")
	default:
		h.internal(w, action, err)
	}
	return true
}

func (h *Handler) decidePost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	state, note, version, ok := readDecision(w, r, true)
	if !ok {
		return
	}
	if h.writeFailure(w, "post_decision", h.decidePostTx(r.Context(), id, state, note, version)) {
		return
	}
	h.log.Info("admin decision", "action", "post_decision", "verdict", state)
	h.writePost(w, r, id)
}

// writePost answers with the post as it is now.
func (h *Handler) writePost(w http.ResponseWriter, r *http.Request, id string) {
	ps, err := h.loadPosts(r.Context(), `p.id = $1`, `p.id`, id)
	if err != nil {
		h.internal(w, "post_load", err)
		return
	}
	if len(ps) == 0 {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	writeJSON(w, http.StatusOK, ps[0])
}

// getPost is the lookup by id (any status, any moderation state).
func (h *Handler) getPost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	h.writePost(w, r, id)
}

// deletePost removes a post for good. The version comes as the query value "version".
func (h *Handler) deletePost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	version := r.URL.Query().Get("version")
	if version == "" || len(version) > 64 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "validation_failed", "fields": map[string]string{"version": "required"}})
		return
	}
	if h.writeFailure(w, "post_delete", h.deletePostTx(r.Context(), id, version)) {
		return
	}
	h.log.Info("admin post deleted", "action", "post_delete")
	w.WriteHeader(http.StatusNoContent)
}

// ---- photos ----

// media serves one stored photo of any post, including held and rejected ones.
// Only files that belong to a post_photos row are served.
func (h *Handler) media(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutSuffix(r.PathValue("file"), ".webp")
	if !ok || !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	var exists bool
	if err := h.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM post_photos WHERE id = $1)`, id).Scan(&exists); err != nil {
		h.internal(w, "media", err)
		return
	}
	if !exists {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	f, meta, err := h.files.Open(r.Context(), id+".webp")
	if errors.Is(err, storage.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		h.internal(w, "media", err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/webp")
	http.ServeContent(w, r, "", meta.ModTime, f)
}
