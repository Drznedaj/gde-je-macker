package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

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
	Posts        []Post    `json:"posts"`
	Messages     []Message `json:"messages"`
	WaitingForAI []Post    `json:"waiting_for_ai"`
}

func (h *Handler) loadPosts(ctx context.Context, where string, args ...any) ([]Post, error) {
	rows, err := h.pool.Query(ctx, `SELECT id::text, moderation::text, coalesce(kind::text, ''), coalesce(species::text, ''),
			coalesce(name, ''), description, created_at
		FROM posts WHERE status = 'active' AND `+where+` ORDER BY created_at, id LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Post, error) {
		p := Post{Photos: []Photo{}, Reasons: []Reason{}, Reports: []Report{}}
		return p, r.Scan(&p.ID, &p.Moderation, &p.Kind, &p.Species, &p.Name, &p.Description, &p.CreatedAt)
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
	if q.Posts, err = h.loadPosts(ctx, `moderation = 'held'`); err != nil {
		h.internal(w, "queue", err)
		return
	}
	if q.Messages, err = h.loadMessages(ctx); err != nil {
		h.internal(w, "queue", err)
		return
	}
	if q.WaitingForAI, err = h.loadPosts(ctx, `moderation = 'pending' AND updated_at < now() - interval '2 hours'`); err != nil {
		h.internal(w, "queue", err)
		return
	}
	writeJSON(w, http.StatusOK, q)
}

// ---- decisions ----

type decisionInput struct {
	Verdict string  `json:"verdict"`
	Note    *string `json:"note"`
}

// readDecision parses and validates the body; it writes the error response itself.
// state is the moderation state the verdict leads to.
func readDecision(w http.ResponseWriter, r *http.Request) (state, note string, ok bool) {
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
		return "", "", false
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
	if len(fields) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "validation_failed", "fields": fields})
		return "", "", false
	}
	return state, note, true
}

var (
	errNotFound = errors.New("not found")
	errDecided  = errors.New("already decided")
)

// decidePostTx sets the post state, writes the human log row and marks its
// reports handled, in one transaction. Only a held or pending post can be decided.
func (h *Handler) decidePostTx(ctx context.Context, id, state, note string) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var cur string
	err = tx.QueryRow(ctx, `SELECT moderation::text FROM posts WHERE id = $1 AND status = 'active' FOR UPDATE`, id).Scan(&cur)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if cur != "held" && cur != "pending" {
		return errDecided
	}
	// Approve hook (ADR 0009): the first approval queues the alert job; the alerts worker picks it up.
	if _, err := tx.Exec(ctx, `UPDATE posts SET moderation = $2::moderation_state, moderation_attempts = 0, moderation_next_at = NULL,
			alert_due_at = CASE WHEN $2::moderation_state = 'approved' AND alert_stage = 'none' AND status = 'active' THEN now() ELSE alert_due_at END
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

func (h *Handler) decide(w http.ResponseWriter, r *http.Request, action string, do func(ctx context.Context, id, state, note string) error) {
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	state, note, ok := readDecision(w, r)
	if !ok {
		return
	}
	switch err := do(r.Context(), id, state, note); {
	case errors.Is(err, errNotFound):
		h.log.Warn("admin decision refused", "action", action, "id", id, "reason", "not_found")
		writeErr(w, http.StatusNotFound, "not_found")
	case errors.Is(err, errDecided):
		h.log.Warn("admin decision refused", "action", action, "id", id, "reason", "already_decided")
		writeErr(w, http.StatusConflict, "already_decided")
	case err != nil:
		h.internal(w, action, err)
	default:
		h.log.Info("admin decision", "action", action, "id", id, "verdict", state)
		writeJSON(w, http.StatusOK, map[string]string{"id": id, "moderation": state})
	}
}

func (h *Handler) decidePost(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, "post_decision", h.decidePostTx)
}

func (h *Handler) decideMessage(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, "message_decision", func(ctx context.Context, id, state, _ string) error {
		postID, err := h.decideMessageTx(ctx, id, state)
		if err == nil && state == "approved" && postID != "" && h.notify != nil {
			h.notify(postID) // same push an unheld message would have sent
		}
		return err
	})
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
