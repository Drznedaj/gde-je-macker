package posts

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
	"github.com/gen2brain/webp"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DefaultLifetime is how long a post stays active unless renewed.
const DefaultLifetime = 30 * 24 * time.Hour

// publicPredicate repeats the partial-index predicate of
// posts_public_point_gix / posts_public_recent_idx so the planner can use
// them. Held and rejected posts must never match. Keep in sync with the
// migration. The expiry check makes expiry immediate, before the sweeper runs.
const publicPredicate = `status = 'active' AND moderation IN ('pending', 'approved') AND expires_at > now()`

const postColumns = `id, kind::text, species::text, sex::text, neutered::text, goes_outside::text,
	name, description, ST_Y(last_seen_point::geometry), ST_X(last_seen_point::geometry),
	last_seen_at, contact, radius_m, status::text, created_at, expires_at, keep_after_reunion, chipped`

var errNotFound = errors.New("not found")
var errNotActive = errors.New("post is not active")

// validationError carries per-field problems found while talking to the store.
type validationError struct{ fields fieldErrors }

func (e validationError) Error() string { return "validation failed" }

// Store is the Postgres-backed posts repository.
type Store struct {
	pool    *pgxpool.Pool
	photos  storage.Store
	chipKey []byte // HMAC key for chip numbers (see chip.go)
}

// PhotoRef is the public view of a photo.
type PhotoRef struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// Post is the public view of a post. Coordinates are rounded (ADR 0002);
// the exact point never leaves the database layer.
type Post struct {
	ID          string       `json:"id"`
	Kind        string       `json:"kind,omitempty"` // empty only for a kept reunited post
	Species     string       `json:"species,omitempty"`
	Sex         string       `json:"sex,omitempty"`
	Neutered    string       `json:"neutered,omitempty"`
	GoesOutside string       `json:"goes_outside,omitempty"`
	Name        string       `json:"name,omitempty"`
	Description string       `json:"description"`
	Point       *publicPoint `json:"last_seen_point,omitempty"`
	LastSeenAt  *time.Time   `json:"last_seen_at,omitempty"`
	Contact     string       `json:"contact,omitempty"` // omitted when the poster gave none (ADR 0003)
	RadiusM     *int         `json:"radius_m,omitempty"`
	Status      string       `json:"status"`
	Photos      []PhotoRef   `json:"photos"`
	CreatedAt   time.Time    `json:"created_at"`
	ExpiresAt   time.Time    `json:"expires_at"`
	Keep        bool         `json:"keep_after_reunion,omitempty"` // owner view of a reunited post
	// Chipped is yes, no or unknown. The chip number itself is never exposed.
	Chipped string `json:"chipped,omitempty"`
	// ChipMatches lists active posts of the opposite kind with the same chip.
	// Manage view only; never in a public response.
	ChipMatches []string `json:"chip_matches,omitempty"`
}

type publicPoint struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// round3 rounds to 3 decimals (about 100 m), half away from zero. This is the
// one public-location rule: sqlRound3 spells out the same arithmetic
// (multiply, add one half to the absolute value, floor, restore the sign,
// divide) in IEEE doubles, so SQL and JSON always give the same number.
func round3(f float64) float64 {
	r := math.Floor(math.Abs(f)*1000+0.5) / 1000
	if f < 0 && r != 0 {
		return -r
	}
	return r
}

// Round3 is the public-location rounding for other packages: the alert match uses the
// rounded point of a post, never the exact one (ADR 0014).
func Round3(f float64) float64 { return round3(f) }

// sqlRound3 is round3 as a SQL expression over a float8 expression.
func sqlRound3(expr string) string {
	return `(sign(` + expr + `) * floor(abs(` + expr + `) * 1000 + 0.5) / 1000)`
}

const (
	sqlLat = `ST_Y(last_seen_point::geometry)`
	sqlLon = `ST_X(last_seen_point::geometry)`
	// roundingSlack widens the index box beyond the rounding error (0.0005).
	roundingSlack = 0.001
)

func photoURL(id string) string { return "/api/v1/media/" + id + ".webp" }

// newToken returns a 256-bit base64url token and its SHA-256 hash. The token
// has high entropy, so a fast hash is enough; only the hash is stored.
func newToken() (token string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", nil, err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashToken(token), nil
}

func hashToken(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

// photoKey is the storage key of a photo.
func photoKey(id string) string { return id + ".webp" }

// SavePhoto stores a processed WebP under a fresh id. It is attached to a
// post later through photo_ids.
func (s *Store) SavePhoto(ctx context.Context, id string, webp []byte) error {
	return s.photos.Put(ctx, photoKey(id), bytes.NewReader(webp), int64(len(webp)), "image/webp")
}

// removePhotoFiles deletes photo objects after the database rows are gone.
// It uses its own context so a cancelled request cannot leave files behind.
func (s *Store) removePhotoFiles(ids []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, id := range ids {
		_ = s.photos.Delete(ctx, photoKey(id))
	}
}

// Create inserts a post and its photos and returns it with the one-time token.
func (s *Store) Create(ctx context.Context, v validated) (Post, string, error) {
	token, hash, err := newToken()
	if err != nil {
		return Post{}, "", err
	}
	var chip []byte
	if v.chipDigits != "" {
		if len(s.chipKey) == 0 {
			return Post{}, "", errNoChipKey
		}
		chip = chipHash(s.chipKey, v.chipDigits)
	}
	dims, err := s.checkPhotos(ctx, v.PhotoIDs) // storage reads happen before the transaction opens
	if err != nil {
		return Post{}, "", err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Post{}, "", err
	}
	defer tx.Rollback(ctx)

	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO posts (kind, species, sex, neutered, goes_outside, name, description,
			last_seen_point, last_seen_at, contact, manage_token_hash, expires_at, chipped, chip_hmac)
		VALUES ($1::post_kind, $2::species, $3::pet_sex, $4::tri_state, $5::tri_state, NULLIF($6, ''), $7,
			ST_SetSRID(ST_MakePoint($9, $8), 4326)::geography, $10, $11, $12, now() + $13::interval, $14, $15)
		RETURNING id`,
		v.Kind, v.Species, v.Sex, v.Neutered, v.GoesOutside, v.Name, v.Description,
		v.lat, v.lon, *v.LastSeenAt, nilIfEmpty(v.contact), hash, fmt.Sprintf("%d seconds", int(DefaultLifetime.Seconds())),
		v.Chipped, chip,
	).Scan(&id)
	if err != nil {
		return Post{}, "", err
	}
	if _, err := s.setPhotos(ctx, tx, id, dims); err != nil {
		return Post{}, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return Post{}, "", err
	}
	p, err := s.Get(ctx, id, false)
	return p, token, err
}

// photoDim is a stored photo that passed checkPhotos.
type photoDim struct {
	id            string
	width, height int
}

// checkPhotos confirms every id is a readable stored photo and reads its size.
// It talks to storage, so callers run it before they open a transaction.
func (s *Store) checkPhotos(ctx context.Context, ids []string) ([]photoDim, error) {
	out := make([]photoDim, 0, len(ids))
	for _, id := range ids {
		f, _, err := s.photos.Get(ctx, photoKey(id))
		if errors.Is(err, storage.ErrNotFound) {
			return nil, validationError{fieldErrors{"photo_ids": "unknown photo " + id}}
		}
		if err != nil {
			return nil, err
		}
		cfg, err := webp.DecodeConfig(f)
		f.Close()
		if err != nil {
			return nil, validationError{fieldErrors{"photo_ids": "unreadable photo " + id}}
		}
		out = append(out, photoDim{id, cfg.Width, cfg.Height})
	}
	return out, nil
}

// setPhotos replaces the photos of a post with dims (in order) and returns the
// ids that were dropped, whose files the caller removes after commit. It only
// touches the database: no storage call may run inside the transaction.
func (s *Store) setPhotos(ctx context.Context, tx pgx.Tx, postID string, dims []photoDim) (dropped []string, err error) {
	rows, err := tx.Query(ctx, `SELECT id::text FROM post_photos WHERE post_id = $1`, postID)
	if err != nil {
		return nil, err
	}
	old, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM post_photos WHERE post_id = $1`, postID); err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	for i, d := range dims {
		id := d.id
		keep[id] = true
		_, err = tx.Exec(ctx, `INSERT INTO post_photos (id, post_id, path, width, height, position)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, postID, id+".webp", d.width, d.height, i)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, validationError{fieldErrors{"photo_ids": "photo already in use " + id}}
		}
		if err != nil {
			return nil, err
		}
	}
	for _, id := range old {
		if !keep[id] {
			dropped = append(dropped, id)
		}
	}
	return dropped, nil
}

func scanPost(row pgx.Row) (Post, error) {
	var p Post
	var name, contact, kind, species *string
	var lat, lon *float64
	err := row.Scan(&p.ID, &kind, &species, &p.Sex, &p.Neutered, &p.GoesOutside, &name, &p.Description,
		&lat, &lon, &p.LastSeenAt, &contact, &p.RadiusM, &p.Status, &p.CreatedAt, &p.ExpiresAt, &p.Keep, &p.Chipped)
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, errNotFound
	}
	if err != nil {
		return Post{}, err
	}
	if name != nil {
		p.Name = *name
	}
	if contact != nil {
		p.Contact = *contact
	}
	if kind == nil || species == nil || lat == nil || lon == nil {
		// Kept reunited post: only id, status, keep flag, name and photo mean anything.
		p.Sex, p.Neutered, p.GoesOutside, p.RadiusM, p.Chipped = "", "", "", nil, ""
		p.Photos = []PhotoRef{}
		return p, nil
	}
	p.Kind, p.Species = *kind, *species
	p.Point = &publicPoint{round3(*lat), round3(*lon)}
	p.Photos = []PhotoRef{}
	return p, nil
}

// Get returns one post. With publicOnly the public predicate applies
// (the post page); without it the owner's own view is returned.
func (s *Store) Get(ctx context.Context, id string, publicOnly bool) (Post, error) {
	q := `SELECT ` + postColumns + ` FROM posts WHERE id = $1`
	if publicOnly {
		q += ` AND ` + publicPredicate
	}
	p, err := scanPost(s.pool.QueryRow(ctx, q, id))
	if err != nil {
		return Post{}, err
	}
	if err := s.loadPhotos(ctx, []*Post{&p}); err != nil {
		return Post{}, err
	}
	return p, nil
}

func (s *Store) loadPhotos(ctx context.Context, ps []*Post) error {
	if len(ps) == 0 {
		return nil
	}
	byID := make(map[string]*Post, len(ps))
	ids := make([]string, 0, len(ps))
	for _, p := range ps {
		byID[p.ID] = p
		ids = append(ids, p.ID)
	}
	rows, err := s.pool.Query(ctx, `SELECT post_id::text, id::text, width, height FROM post_photos
		WHERE post_id = ANY($1::uuid[]) ORDER BY post_id, position`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var pid string
		var ph PhotoRef
		if err := rows.Scan(&pid, &ph.ID, &ph.Width, &ph.Height); err != nil {
			return err
		}
		ph.URL = photoURL(ph.ID)
		byID[pid].Photos = append(byID[pid].Photos, ph)
	}
	return rows.Err()
}

// ListFilter is a validated listing request.
type ListFilter struct {
	West, South, East, North float64
	Kind, Species            string
	Since                    *time.Time
	Limit                    int
}

// List returns public posts in a bounding box, newest sighting first
// (last_seen_at DESC, then created_at DESC, then id DESC).
func (s *Store) List(ctx context.Context, f ListFilter) ([]Post, error) {
	// The box is decided only on the rounded point the response shows, never on
	// the exact one (ADR 0002). Nothing about the request may drop a post
	// before that comparison, so the index prefilter is the constant Serbia box
	// (every stored point lies inside it), never the asked box. A box that
	// cannot hold a rounded Serbian point, or an inverted one, is empty without
	// asking the database.
	if f.West > f.East || f.South > f.North ||
		f.East < round3(serbiaMinLon)-roundingSlack || f.West > round3(serbiaMaxLon)+roundingSlack ||
		f.North < round3(serbiaMinLat)-roundingSlack || f.South > round3(serbiaMaxLat)+roundingSlack {
		return []Post{}, nil
	}
	args := []any{serbiaMinLon - roundingSlack, serbiaMinLat - roundingSlack, serbiaMaxLon + roundingSlack, serbiaMaxLat + roundingSlack,
		f.West, f.South, f.East, f.North}
	q := `SELECT ` + postColumns + ` FROM posts WHERE ` + publicPredicate +
		` AND last_seen_point && ST_MakeEnvelope($1::float8, $2::float8, $3::float8, $4::float8, 4326)::geography` +
		` AND ` + sqlRound3(sqlLon) + ` BETWEEN $5::float8 AND $7::float8` +
		` AND ` + sqlRound3(sqlLat) + ` BETWEEN $6::float8 AND $8::float8`
	if f.Kind != "" {
		args = append(args, f.Kind)
		q += fmt.Sprintf(` AND kind = $%d::post_kind`, len(args))
	}
	if f.Species != "" {
		args = append(args, f.Species)
		q += fmt.Sprintf(` AND species = $%d::species`, len(args))
	}
	if f.Since != nil {
		args = append(args, *f.Since)
		q += fmt.Sprintf(` AND created_at > $%d`, len(args))
	}
	args = append(args, f.Limit)
	q += fmt.Sprintf(` ORDER BY last_seen_at DESC, created_at DESC, id DESC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Post{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ptrs := make([]*Post, len(out))
	for i := range out {
		ptrs[i] = &out[i]
	}
	return out, s.loadPhotos(ctx, ptrs)
}

// Authorize reports whether token is the manage token of post id. Unknown
// posts and wrong tokens are indistinguishable to the caller.
func (s *Store) Authorize(ctx context.Context, id, token string) (bool, error) {
	if !uuidRe.MatchString(id) || !tokenRe.MatchString(token) {
		return false, nil
	}
	var stored []byte
	err := s.pool.QueryRow(ctx, `SELECT manage_token_hash FROM posts WHERE id = $1`, id).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(stored, hashToken(token)) == 1, nil
}

// Update applies a partial edit and returns the post.
func (s *Store) Update(ctx context.Context, id string, in updateInput, contact string, photoIDs []string) (Post, error) {
	var dims []photoDim
	if in.PhotoIDs != nil {
		var err error
		if dims, err = s.checkPhotos(ctx, photoIDs); err != nil {
			return Post{}, err
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Post{}, err
	}
	defer tx.Rollback(ctx)
	var curChipped, curDesc string
	var curContact *string
	err = tx.QueryRow(ctx, `SELECT chipped, description, contact FROM posts WHERE id = $1 AND status = 'active' FOR UPDATE`, id).Scan(&curChipped, &curDesc, &curContact)
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, errNotFound
	}
	if err != nil {
		return Post{}, err
	}
	// Changed text or photos need a new moderation check (ADR 0008).
	recheck := in.Description != nil && strings.TrimSpace(*in.Description) != curDesc
	if in.Contact != nil {
		recheck = recheck || ptrOrEmpty(nilIfEmpty(contact)) != ptrOrEmpty(curContact)
	}
	if in.PhotoIDs != nil {
		rows, err := tx.Query(ctx, `SELECT id::text FROM post_photos WHERE post_id = $1 ORDER BY position`, id)
		if err != nil {
			return Post{}, err
		}
		old, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return Post{}, err
		}
		recheck = recheck || !slices.Equal(old, photoIDs)
	}
	chipped := curChipped
	if in.Chipped != nil {
		chipped = *in.Chipped
	}
	// A chip number needs chipped = yes; leaving "yes" drops the stored hash.
	setChip := in.ChipNumber != nil || chipped != "yes"
	var chip []byte
	if in.ChipNumber != nil {
		digits, problem := validateChipNumber(in.ChipNumber, chipped == "yes")
		if problem != "" {
			return Post{}, validationError{fieldErrors{"chip_number": problem}}
		}
		if digits != "" {
			if len(s.chipKey) == 0 {
				return Post{}, errNoChipKey
			}
			chip = chipHash(s.chipKey, digits)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE posts SET description = COALESCE($2, description),
		contact = CASE WHEN $3::boolean THEN $4 ELSE contact END,
		chipped = $5, chip_hmac = CASE WHEN $6::boolean THEN $7::bytea ELSE chip_hmac END, updated_at = now(),
		-- An approved post goes back to pending; held and rejected ones stay for a human (story 050).
		moderation = CASE WHEN $8::boolean AND moderation = 'approved' THEN 'pending' ELSE moderation END,
		moderation_attempts = CASE WHEN $8::boolean AND moderation IN ('pending', 'approved') THEN 0 ELSE moderation_attempts END,
		moderation_next_at = CASE WHEN $8::boolean AND moderation IN ('pending', 'approved') THEN NULL ELSE moderation_next_at END
			WHERE id = $1`,
		id, trimPtr(in.Description), in.Contact != nil, nilIfEmpty(contact), chipped, setChip, chip, recheck); err != nil {
		return Post{}, err
	}
	var dropped []string
	if in.PhotoIDs != nil {
		if dropped, err = s.setPhotos(ctx, tx, id, dims); err != nil {
			return Post{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Post{}, err
	}
	s.removePhotoFiles(dropped)
	return s.Get(ctx, id, false)
}

func trimPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	return &v
}

func ptrOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Delete removes the post, its photo rows (cascade) and photo files. A post
// that was not reunited leaves its anonymous outcome row first (a reunited one
// already did when it was marked reunited).
func (s *Store) Delete(ctx context.Context, id string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	ids, err := DeleteWithOutcome(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.removePhotoFiles(ids)
	return nil
}

// DeleteWithOutcome is the delete shared by the owner and the admin: inside the
// caller's transaction it writes the anonymous outcome row (not for a reunited
// post, which wrote it already) and removes the post. It returns the photo ids
// whose files the caller removes after the commit.
func DeleteWithOutcome(ctx context.Context, tx pgx.Tx, id string) ([]string, error) {
	if _, err := tx.Exec(ctx, outcomeInsert(closedOutcome, closedEnd, `posts p`, `p.id = $1 AND p.status <> 'reunited'`), id); err != nil {
		return nil, err
	}
	return deletePost(ctx, tx, id)
}

// Renew restarts the default lifetime. An expired post becomes active again.
func (s *Store) Renew(ctx context.Context, id string) (Post, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE posts SET expires_at = now() + $2::interval, status = 'active', updated_at = now()
		WHERE id = $1 AND status IN ('active', 'expired')`, id, fmt.Sprintf("%d seconds", int(DefaultLifetime.Seconds())))
	if err != nil {
		return Post{}, err
	}
	if tag.RowsAffected() == 0 {
		return Post{}, errNotFound
	}
	return s.Get(ctx, id, false)
}

// ExpireDue marks active posts past their expiry as expired.
func (s *Store) ExpireDue(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE posts SET status = 'expired', updated_at = now()
		WHERE status = 'active' AND expires_at <= now()`)
	return tag.RowsAffected(), err
}

// PhotoIsPublic reports whether the photo belongs to a post that is
// publicly visible, so photos of held or rejected posts are never served.
func (s *Store) PhotoIsPublic(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM post_photos pp JOIN posts p ON p.id = pp.post_id
		WHERE pp.id = $1 AND (p.`+strings.ReplaceAll(publicPredicate, " AND ", " AND p.")+` OR (`+keptPredicate("p.")+`)))`, id).Scan(&ok)
	return ok, err
}

// RetentionPeriod is how long a post that is no longer active is kept (ADR 0002).
const RetentionPeriod = 14 * 24 * time.Hour

// SweepRetention hard-deletes posts that stopped being active more than
// RetentionPeriod ago. Photos, messages and the owner push endpoint go with
// them (foreign keys cascade); photo files are removed too. Kept reunited
// posts are never swept (ADR 0005). Expired and removed posts leave their
// anonymous outcome row here, exactly once because the row goes with the delete;
// reunited ones wrote theirs when they were marked reunited.
func (s *Store) SweepRetention(ctx context.Context) (int64, error) {
	var ids []string
	var n int64
	err := s.pool.QueryRow(ctx, `
		WITH old AS (SELECT id FROM posts WHERE status <> 'active' AND `+SweepableOrModeratable("")+`
				AND (expires_at < now() - $1::interval OR (status = 'reunited' AND keep_after_reunion))),
			outc AS (`+outcomeInsert(closedOutcome, closedEnd, `posts p JOIN old ON old.id = p.id`, `p.status IN ('expired', 'removed')`)+` RETURNING 1),
		photos AS (SELECT pp.id::text AS id FROM post_photos pp JOIN old ON old.id = pp.post_id),
		gone AS (DELETE FROM posts WHERE id IN (SELECT id FROM old) RETURNING id)
		SELECT (SELECT coalesce(array_agg(id), '{}') FROM photos), (SELECT count(*) FROM gone)`,
		fmt.Sprintf("%d seconds", int(RetentionPeriod.Seconds()))).Scan(&ids, &n)
	if err == nil {
		s.removePhotoFiles(ids)
	}
	return n, err
}

// SweepOrphanPhotos deletes uploaded photo files that no post references and
// that were last written before cutoff, plus stale temp files. Uploads have no
// database row until they are attached, so the file's age is the clock.
func (s *Store) SweepOrphanPhotos(ctx context.Context, cutoff time.Time) (int, error) {
	objs, err := s.photos.List(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range objs {
		name := o.Key
		stem, hasExt := strings.CutSuffix(name, ".webp")
		isPhoto := hasExt && uuidRe.MatchString(stem)
		isTmp := strings.HasPrefix(name, "upload-") && strings.HasSuffix(name, ".tmp")
		if !(isPhoto || isTmp) || o.ModTime.After(cutoff) {
			continue
		}
		if isPhoto {
			var attached bool
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM post_photos WHERE id = $1)`, stem).Scan(&attached); err != nil {
				return n, err
			}
			if attached {
				continue
			}
		}
		// Narrow the race with a concurrent upload or attach: re-check the
		// mtime right before removing. (An attach in the last microseconds
		// can still lose its file; the post then keeps a photo row whose file is
		// gone, and the media route answers 404 for it.)
		if m, err := s.photos.Stat(ctx, name); err != nil || m.ModTime.After(cutoff) {
			continue
		}
		if s.photos.Delete(ctx, name) == nil {
			n++
		}
	}
	return n, nil
}
