package posts

// Reunited posts, anonymous outcome statistics and the "kept" gallery (ADR 0005).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

const maxFoundDistance = 500000 // matches reunion_distances.meters

var errNotReunitable = errors.New("not reunitable")

// outcomeInsert returns an INSERT ... SELECT that writes one anonymous
// post_outcomes row per matching post (alias p). outcomeExpr yields an
// outcome_kind and endExpr the moment the post closed. Nothing selected here
// can identify a post: the area is a 5-character geohash, the posting time
// only a month, the duration a bucket.
func outcomeInsert(outcomeExpr, endExpr, from, where string) string {
	days := `floor(extract(epoch FROM (` + endExpr + ` - p.created_at)) / 86400)`
	return `INSERT INTO post_outcomes (kind, species, outcome, area, posted_month, days_bucket, photo_count, contact_given, radius_class)
		SELECT p.kind, p.species, ` + outcomeExpr + `,
			left(ST_GeoHash(ST_SetSRID(ST_MakePoint(`+sqlRound3(`ST_X(p.last_seen_point::geometry)`)+`, `+sqlRound3(`ST_Y(p.last_seen_point::geometry)`)+`), 4326)), 5),
			date_trunc('month', p.created_at AT TIME ZONE 'UTC')::date,
			CASE WHEN ` + days + ` <= 1 THEN '0-1' WHEN ` + days + ` <= 3 THEN '2-3' WHEN ` + days + ` <= 7 THEN '4-7'
				WHEN ` + days + ` <= 14 THEN '8-14' WHEN ` + days + ` <= 30 THEN '15-30' ELSE '31+' END,
			(SELECT count(*) FROM post_photos pp WHERE pp.post_id = p.id),
			p.contact IS NOT NULL, p.density
		FROM ` + from + ` WHERE ` + where
}

// closedOutcome is the outcome of a post that is deleted while not reunited.
const closedOutcome = `(CASE p.status WHEN 'expired' THEN 'expired' ELSE 'removed' END)::outcome_kind`
const closedEnd = `(CASE p.status WHEN 'expired' THEN p.expires_at ELSE now() END)`

type reuniteInput struct {
	FoundDistanceM *int  `json:"found_distance_m"`
	Keep           *bool `json:"keep"`
}

type reuniteResult struct {
	deleted bool
	keep    bool
}

// Reunite marks an active post reunited, or changes the keep choice of a
// reunited one. Everything happens in one transaction; photo files are removed
// after it commits.
func (s *Store) Reunite(ctx context.Context, id string, in reuniteInput) (reuniteResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return reuniteResult{}, err
	}
	defer tx.Rollback(ctx)

	var status string
	var kept bool
	var name *string
	var reunitedAt *time.Time
	err = tx.QueryRow(ctx, `SELECT status::text, keep_after_reunion, name, reunited_at FROM posts WHERE id = $1 FOR UPDATE`, id).
		Scan(&status, &kept, &name, &reunitedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return reuniteResult{}, errNotFound
	}
	if err != nil {
		return reuniteResult{}, err
	}
	wantKeep := in.Keep != nil && *in.Keep
	noName := validationError{fieldErrors{"keep": "a post without a name cannot be kept"}}
	var dropped []string
	var res reuniteResult

	switch status {
	case "active":
		if wantKeep && (name == nil || *name == "") {
			return reuniteResult{}, noName
		}
		// The statistics row first: it needs the data that is deleted below.
		if _, err := tx.Exec(ctx, outcomeInsert(`'reunited'::outcome_kind`, `now()`, `posts p`, `p.id = $1`), id); err != nil {
			return reuniteResult{}, err
		}
		if in.FoundDistanceM != nil {
			if _, err := tx.Exec(ctx, `INSERT INTO reunion_distances (kind, species, goes_outside, sex, neutered, density, meters, days_to_reunion)
				SELECT kind, species, goes_outside, sex, neutered, density, $2, floor(extract(epoch FROM (now() - created_at)) / 86400)::int
				FROM posts WHERE id = $1`, id, *in.FoundDistanceM); err != nil {
				return reuniteResult{}, err
			}
		}
		for _, q := range []string{
			`DELETE FROM post_messages WHERE post_id = $1`,
			`DELETE FROM post_owner_push WHERE post_id = $1`,
			`DELETE FROM chip_match_notified WHERE lost_id = $1 OR found_id = $1`,
			// Open abuse reports survive: moderation still has to decide on them.
			// The reports table holds only post id, reason and times; no message
			// text or contact is stored there, so there is nothing to clear.
		} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return reuniteResult{}, err
			}
		}
		// expires_at is the moment the post stopped being active: the 14-day grace and the sweep count from it.
		if _, err := tx.Exec(ctx, `UPDATE posts SET status = 'reunited', reunited_at = now(), expires_at = now(),
			contact = NULL, chip_hmac = NULL, updated_at = now() WHERE id = $1`, id); err != nil {
			return reuniteResult{}, err
		}
		if wantKeep {
			if dropped, err = stripKept(ctx, tx, id, time.Now()); err != nil {
				return reuniteResult{}, err
			}
		}
		res.keep = wantKeep
	case "reunited":
		if in.Keep == nil {
			return reuniteResult{}, validationError{fieldErrors{"keep": "required for a reunited post"}}
		}
		switch {
		case wantKeep == kept:
			res.keep = kept
		case kept: // true -> false: the post is already stripped, nothing left worth keeping
			ids, err := deletePost(ctx, tx, id)
			if err != nil {
				return reuniteResult{}, err
			}
			dropped, res.deleted = ids, true
		default: // false -> true, only within the grace period
			if reunitedAt == nil || time.Since(*reunitedAt) > RetentionPeriod {
				return reuniteResult{}, errNotReunitable
			}
			if name == nil || *name == "" {
				return reuniteResult{}, noName
			}
			if dropped, err = stripKept(ctx, tx, id, *reunitedAt); err != nil {
				return reuniteResult{}, err
			}
			res.keep = true
		}
	default:
		return reuniteResult{}, errNotReunitable
	}
	if err := tx.Commit(ctx); err != nil {
		return reuniteResult{}, err
	}
	s.removePhotoFiles(dropped)
	return res, nil
}

// stripKept reduces a post to its name and cover photo. It returns the ids of
// the photos it deleted; the caller removes their files after commit. Only the
// month of the reunion stays, in reunited_at (the other timestamps are derived
// from it because the columns are required).
func stripKept(ctx context.Context, tx pgx.Tx, id string, at time.Time) ([]string, error) {
	rows, err := tx.Query(ctx, `DELETE FROM post_photos WHERE post_id = $1 AND position > 0 RETURNING id::text`, id)
	if err != nil {
		return nil, err
	}
	dropped, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, q := range []string{
		`DELETE FROM moderation_log WHERE post_id = $1`,
		`DELETE FROM sightings WHERE post_id = $1`,
	} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			return nil, err
		}
	}
	u := at.UTC()
	month := time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
	_, err = tx.Exec(ctx, `UPDATE posts SET keep_after_reunion = true, kind = NULL, species = NULL,
		sex = 'unknown', neutered = 'unknown', goes_outside = 'unknown', chipped = 'unknown', chip_hmac = NULL, description = '',
		last_seen_point = NULL, last_seen_at = NULL, contact = NULL, density = NULL, radius_m = NULL,
		alert_stage = 'none', alert_due_at = NULL, created_at = $2, updated_at = $2, reunited_at = $2, expires_at = $3
		WHERE id = $1`, id, month, month.AddDate(0, 1, 0))
	return dropped, err
}

// deletePost removes the post and returns the ids of its photos.
func deletePost(ctx context.Context, tx pgx.Tx, id string) ([]string, error) {
	rows, err := tx.Query(ctx, `DELETE FROM posts WHERE id = $1
		RETURNING (SELECT coalesce(array_agg(id::text), '{}') FROM post_photos WHERE post_id = $1)`, id)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectOneRow(rows, pgx.RowTo[[]string])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	return ids, err
}

// KeptPost is one entry of the "helped them get found" gallery.
type KeptPost struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Photo string `json:"photo,omitempty"` // URL of the cover photo
}

// ListKept returns kept reunited posts, newest reunited month first.
func (s *Store) ListKept(ctx context.Context, limit, offset int) ([]KeptPost, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id::text, p.name, pp.id::text
		FROM posts p LEFT JOIN post_photos pp ON pp.post_id = p.id AND pp.position = 0
		WHERE `+galleryPredicate("p.")+`
		ORDER BY p.reunited_at DESC, p.id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KeptPost{}
	for rows.Next() {
		var k KeptPost
		var photo *string
		if err := rows.Scan(&k.ID, &k.Name, &photo); err != nil {
			return nil, err
		}
		if photo != nil {
			k.Photo = photoURL(*photo)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// keptReportablePredicate selects kept reunited posts that moderation has not
// hidden (pending still shows to the owner's own view). Only reporting uses it
// as is, so a post with an open report can still be reported.
func keptReportablePredicate(alias string) string {
	return alias + `status = 'reunited' AND ` + alias + `keep_after_reunion AND ` + alias + `name IS NOT NULL AND ` +
		alias + `moderation IN ('pending', 'approved')`
}

// keptPredicate selects kept reunited posts that may be shown publicly (post
// page, cover photo and its address): the reportable ones without an open,
// unhandled abuse report, the same rule as the gallery.
func keptPredicate(alias string) string {
	if alias == "" {
		alias = "posts." // inside the subquery a bare id would mean reports.id
	}
	return keptReportablePredicate(alias) + ` AND NOT EXISTS (SELECT 1 FROM reports r WHERE r.post_id = ` + alias + `id AND r.handled_at IS NULL)`
}

// galleryPredicate selects kept posts shown in the public gallery: approved by
// moderation and without an open (unhandled) abuse report.
func galleryPredicate(alias string) string {
	return alias + `status = 'reunited' AND ` + alias + `keep_after_reunion AND ` + alias + `name IS NOT NULL AND ` +
		alias + `moderation = 'approved' AND NOT EXISTS (SELECT 1 FROM reports r WHERE r.post_id = ` + alias + `id AND r.handled_at IS NULL)`
}

// SweepableOrModeratable is the SQL condition (on the posts table, optionally
// with an alias prefix such as "p.") that a retention sweep or any future
// moderation worker must AND into its delete selection. A kept reunited post
// stays until its owner or the admin deletes it (ADR 0005), and is never
// deleted while it is held or has an open abuse report: a person has to look
// first. The one exception is a rejected kept post with no open report, which
// goes 14 days after the decision (the newest "rejected" log row). Keeping a
// post removes its log rows; without a decision row the 14 days count from the
// post's expires_at (for a kept post the first day of the month after the
// reunion).
func SweepableOrModeratable(alias string) string {
	pid := alias + "id"
	if alias == "" {
		pid = "posts.id" // inside a subquery a bare id would mean the subquery's own id
	}
	return `NOT (` + alias + `status = 'reunited' AND ` + alias + `keep_after_reunion AND NOT (` +
		alias + `moderation = 'rejected' AND NOT EXISTS (SELECT 1 FROM reports r WHERE r.post_id = ` + pid + ` AND r.handled_at IS NULL) AND ` +
		`coalesce((SELECT max(l.created_at) FROM moderation_log l WHERE l.post_id = ` + pid + ` AND l.verdict = 'rejected'), ` + alias + `expires_at) < now() - ` +
		fmt.Sprintf("interval '%d seconds'", int(RetentionPeriod.Seconds())) + `))`
}

func (h *Handler) reunite(w http.ResponseWriter, r *http.Request) {
	id, ok := h.authorize(w, r)
	if !ok {
		return
	}
	var in reuniteInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBytes)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "too_large")
		} else {
			writeErr(w, http.StatusBadRequest, "invalid_json")
		}
		return
	}
	if in.FoundDistanceM != nil && (*in.FoundDistanceM < 0 || *in.FoundDistanceM > maxFoundDistance) {
		writeValidation(w, fieldErrors{"found_distance_m": "must be 0-" + strconv.Itoa(maxFoundDistance)})
		return
	}
	res, err := h.store.Reunite(r.Context(), id, in)
	var ve validationError
	switch {
	case errors.As(err, &ve):
		writeValidation(w, ve.fields)
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, errNotReunitable):
		writeErr(w, http.StatusConflict, "not_reunitable")
	case err != nil:
		h.internal(w, "reunite post failed", err)
	case res.deleted:
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"status": "reunited", "keep": res.keep})
	}
}

func (h *Handler) listReunited(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset, errs := 50, 0, fieldErrors{}
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 100 {
			errs["limit"] = "must be 1-100"
		}
		limit = n
	}
	if s := q.Get("offset"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > 100000 {
			errs["offset"] = "must be 0-100000"
		}
		offset = n
	}
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	out, err := h.store.ListKept(r.Context(), limit, offset)
	if err != nil {
		h.internal(w, "list reunited failed", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
