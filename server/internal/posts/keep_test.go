package posts

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

func (e *env) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) outcomes() int { return e.count(`SELECT count(*) FROM post_outcomes`) }

func (e *env) fileExists(photoID string) bool {
	_, err := os.Stat(filepath.Join(e.dir, photoID+".webp"))
	return err == nil
}

// fullPost creates a post with n photos, a contact, a message, an owner push
// endpoint, a report and a moderation log row.
func (e *env) fullPost(n int, name string) (PostWithToken, []string) {
	e.t.Helper()
	var ids []string
	for i := 0; i < n; i++ {
		code, ref := e.upload(jpegBytes(e.t))
		if code != 201 {
			e.t.Fatalf("upload: %d", code)
		}
		ids = append(ids, ref.ID)
	}
	body := validPost(ids...)
	body["name"] = name
	p, code := e.create(body)
	if code != 201 {
		e.t.Fatalf("create: %d", code)
	}
	if c := e.msg(p.ID, "hej"); c != 201 && c != 200 {
		e.t.Fatalf("message: %d", c)
	}
	if c, _ := e.do("PUT", "/api/v1/posts/"+p.ID+"/owner-push", p.ManageToken,
		map[string]string{"transport": "fcm", "endpoint": "tok-" + p.ID}); c >= 300 {
		e.t.Fatalf("owner push: %d", c)
	}
	e.pool.Exec(context.Background(), `UPDATE posts SET moderation = 'approved' WHERE id = $1`, p.ID)
	e.pool.Exec(context.Background(), `INSERT INTO reports (post_id, reason, reporter_hash, handled_at) VALUES ($1, 'x', '\x01', now())`, p.ID)
	e.pool.Exec(context.Background(), `INSERT INTO moderation_log (post_id, stage, verdict, reason) VALUES ($1, 'deterministic', 'approved', 'cute cat')`, p.ID)
	return p, ids
}

func (e *env) reunite(p PostWithToken, body any) int {
	e.t.Helper()
	c, _ := e.do("POST", "/api/v1/posts/"+p.ID+"/reunite", p.ManageToken, body)
	return c
}

func (e *env) noSideData(id string) {
	e.t.Helper()
	for _, tbl := range []string{"post_messages", "post_owner_push"} {
		if n := e.count(`SELECT count(*) FROM `+tbl+` WHERE post_id = $1`, id); n != 0 {
			e.t.Errorf("%s: %d rows left", tbl, n)
		}
	}
}

func TestReuniteKeepStripsToNameAndCover(t *testing.T) {
	e := newEnv(t)
	p, ids := e.fullPost(3, "Maca")
	before := e.outcomes()

	if c := e.reunite(p, map[string]any{"keep": true, "found_distance_m": 120}); c != 200 {
		t.Fatalf("reunite: %d", c)
	}
	if got := e.outcomes() - before; got != 1 {
		t.Fatalf("outcome rows written: %d", got)
	}
	e.noSideData(p.ID)
	if n := e.count(`SELECT count(*) FROM moderation_log WHERE post_id = $1`, p.ID); n != 0 {
		t.Errorf("moderation log survives: %d", n)
	}

	// Every column of the row, as JSON: only the allowed ones carry a value.
	var raw []byte
	if err := e.pool.QueryRow(context.Background(), `SELECT to_jsonb(posts) FROM posts WHERE id = $1`, p.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err := json.Unmarshal(raw, &row); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{ // everything except the values checked separately below
		"kind": nil, "species": nil, "sex": "unknown", "neutered": "unknown", "goes_outside": "unknown",
		"description": "", "last_seen_point": nil, "last_seen_at": nil, "contact": nil,
		"density": nil, "radius_m": nil, "alert_stage": "none", "alert_due_at": nil, "chipped": "unknown", "chip_hmac": nil,
		"status": "reunited", "keep_after_reunion": true, "name": "Maca", "id": p.ID,
	}
	for k, v := range want {
		if !reflect.DeepEqual(row[k], v) {
			t.Errorf("column %s = %v, want %v", k, row[k], v)
		}
	}
	// Remaining columns: moderation, token hash and timestamps derived from the reunited month.
	known := map[string]bool{"moderation": true, "moderation_attempts": true, "moderation_next_at": true, "manage_token_hash": true, "created_at": true, "updated_at": true, "reunited_at": true, "expires_at": true}
	var extra []string
	for k := range row {
		if _, ok := want[k]; !ok && !known[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	if len(extra) > 0 {
		t.Errorf("unexpected columns survive: %v", extra)
	}
	var day, hour int
	e.pool.QueryRow(context.Background(), `SELECT extract(day FROM reunited_at AT TIME ZONE 'UTC')::int, extract(hour FROM reunited_at AT TIME ZONE 'UTC')::int FROM posts WHERE id = $1`, p.ID).Scan(&day, &hour)
	if day != 1 || hour != 0 {
		t.Errorf("reunited_at is not a bare month: day %d hour %d", day, hour)
	}
	if row["created_at"] != row["reunited_at"] || row["updated_at"] != row["reunited_at"] {
		t.Errorf("timestamps differ from the reunited month: %v %v %v", row["created_at"], row["updated_at"], row["reunited_at"])
	}

	// Photos: only position 0 remains, other files are gone from the driver.
	if n := e.count(`SELECT count(*) FROM post_photos WHERE post_id = $1`, p.ID); n != 1 {
		t.Errorf("%d photo rows", n)
	}
	if n := e.count(`SELECT count(*) FROM post_photos WHERE post_id = $1 AND id = $2 AND position = 0`, p.ID, ids[0]); n != 1 {
		t.Errorf("cover photo row missing")
	}
	if !e.fileExists(ids[0]) || e.fileExists(ids[1]) || e.fileExists(ids[2]) {
		t.Errorf("files: cover %v, others %v %v", e.fileExists(ids[0]), e.fileExists(ids[1]), e.fileExists(ids[2]))
	}

	// Public surface: not in the normal API, only in the gallery, with exactly three keys.
	if c, _ := e.do("GET", "/api/v1/posts/"+p.ID, "", nil); c != 404 {
		t.Errorf("kept post served by GET /posts/{id}: %d", c)
	}
	_, b := e.do("GET", "/api/v1/posts?bbox=18.8,42.2,23.1,46.2&limit=500", "", nil)
	var list []Post
	json.Unmarshal(b, &list)
	for _, q := range list {
		if q.ID == p.ID {
			t.Errorf("kept post on the map list")
		}
	}
	code, b := e.do("GET", "/api/v1/reunited", "", nil)
	if code != 200 {
		t.Fatalf("gallery: %d", code)
	}
	var gallery []map[string]any
	json.Unmarshal(b, &gallery)
	found := false
	for _, g := range gallery {
		if g["id"] != p.ID {
			continue
		}
		found = true
		if len(g) != 3 || g["name"] != "Maca" || g["photo"] != photoURL(ids[0]) {
			t.Errorf("gallery entry: %v", g)
		}
	}
	if !found {
		t.Fatalf("kept post missing from gallery: %s", b)
	}
	if c, _ := e.do("GET", "/api/v1/media/"+ids[0]+".webp", "", nil); c != 200 {
		t.Errorf("cover photo not served: %d", c)
	}
	if c, _ := e.do("GET", "/api/v1/media/"+ids[1]+".webp", "", nil); c != 404 {
		t.Errorf("dropped photo served: %d", c)
	}
	// The stripped post cannot be edited back to life.
	if c, _ := e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]any{"description": "hello"}); c < 400 {
		t.Errorf("edit of a kept post allowed: %d", c)
	}
	if n := e.count(`SELECT count(*) FROM posts WHERE id = $1 AND description = ''`, p.ID); n != 1 {
		t.Errorf("description written to a kept post")
	}
	if n := e.count(`SELECT count(*) FROM reunion_distances WHERE meters = 120`); n < 1 {
		t.Errorf("reunion distance not recorded")
	}
}

func TestReuniteWithoutKeepThenGrace(t *testing.T) {
	e := newEnv(t)
	p, ids := e.fullPost(2, "Rex")
	before := e.outcomes()
	if c := e.reunite(p, map[string]any{}); c != 200 {
		t.Fatalf("reunite: %d", c)
	}
	if e.outcomes()-before != 1 {
		t.Fatalf("outcome rows: %d", e.outcomes()-before)
	}
	e.noSideData(p.ID)
	var contact *string
	var desc string
	e.pool.QueryRow(context.Background(), `SELECT contact, description FROM posts WHERE id = $1`, p.ID).Scan(&contact, &desc)
	if contact != nil || desc == "" {
		t.Errorf("contact %v, description %q (post keeps its data for the grace period, minus contact)", contact, desc)
	}
	if c, b := e.do("GET", "/api/v1/reunited", "", nil); c != 200 || containsID(b, p.ID) {
		t.Errorf("unkept post in gallery")
	}
	// keep must be explicit once the post is reunited.
	if c := e.reunite(p, map[string]any{}); c != 422 {
		t.Errorf("missing keep on reunited post: %d", c)
	}
	// Within grace: false -> true strips.
	if c := e.reunite(p, map[string]any{"keep": true}); c != 200 {
		t.Fatalf("keep within grace: %d", c)
	}
	if n := e.count(`SELECT count(*) FROM posts WHERE id = $1 AND description = '' AND keep_after_reunion`, p.ID); n != 1 {
		t.Errorf("post not stripped")
	}
	if e.fileExists(ids[1]) || !e.fileExists(ids[0]) {
		t.Errorf("photo files after strip")
	}
	if e.outcomes()-before != 1 {
		t.Errorf("second outcome row written")
	}

	// After the grace period false -> true is refused.
	q, _ := e.fullPost(1, "Late")
	e.reunite(q, map[string]any{})
	e.pool.Exec(context.Background(), `UPDATE posts SET reunited_at = now() - interval '15 days' WHERE id = $1`, q.ID)
	if c := e.reunite(q, map[string]any{"keep": true}); c != 409 {
		t.Errorf("keep after grace: %d", c)
	}
}

func containsID(b []byte, id string) bool {
	var l []map[string]any
	json.Unmarshal(b, &l)
	for _, g := range l {
		if g["id"] == id {
			return true
		}
	}
	return false
}

func TestKeepRefusedWithoutName(t *testing.T) {
	e := newEnv(t)
	body := validPost()
	delete(body, "name")
	p, code := e.create(body)
	if code != 201 {
		t.Fatal(code)
	}
	before := e.outcomes()
	if c := e.reunite(p, map[string]any{"keep": true}); c != 422 {
		t.Fatalf("got %d", c)
	}
	var status string
	e.pool.QueryRow(context.Background(), `SELECT status::text FROM posts WHERE id = $1`, p.ID).Scan(&status)
	if status != "active" || e.outcomes() != before {
		t.Errorf("refused request changed state: %s, %d outcome rows", status, e.outcomes()-before)
	}
	// Reunited without keep is fine for a nameless post, and later keep is refused too.
	if c := e.reunite(p, map[string]any{"keep": false}); c != 200 {
		t.Fatalf("reunite without keep: %d", c)
	}
	if c := e.reunite(p, map[string]any{"keep": true}); c != 422 {
		t.Errorf("late keep without name: %d", c)
	}
}

func TestKeepTrueToFalseDeletes(t *testing.T) {
	e := newEnv(t)
	p, ids := e.fullPost(2, "Zuca")
	e.reunite(p, map[string]any{"keep": true})
	before := e.outcomes()
	if c := e.reunite(p, map[string]any{"keep": false}); c != 204 {
		t.Fatalf("got %d", c)
	}
	if e.count(`SELECT count(*) FROM posts WHERE id = $1`, p.ID) != 0 {
		t.Errorf("post still there")
	}
	if e.fileExists(ids[0]) {
		t.Errorf("cover file still there")
	}
	if e.outcomes() != before {
		t.Errorf("deleting a kept post wrote another outcome row")
	}
	if c := e.reunite(p, map[string]any{"keep": false}); c != 401 {
		t.Errorf("reunite of a deleted post: %d", c)
	}
}

func TestOutcomeExactlyOnceAndSweep(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	old := func(id, status string) {
		if _, err := e.pool.Exec(ctx, `UPDATE posts SET status = $2::post_status, created_at = now() - interval '40 days',
			expires_at = now() - interval '20 days' WHERE id = $1`, id, status); err != nil {
			t.Fatal(err)
		}
	}
	expired, eIDs := e.fullPost(2, "E")
	old(expired.ID, "expired")
	removed, _ := e.fullPost(1, "R")
	old(removed.ID, "removed")
	reunited, _ := e.fullPost(1, "U")
	e.reunite(reunited, map[string]any{})
	e.pool.Exec(ctx, `UPDATE posts SET expires_at = now() - interval '20 days', created_at = now() - interval '40 days' WHERE id = $1`, reunited.ID)
	kept, kIDs := e.fullPost(1, "K")
	e.reunite(kept, map[string]any{"keep": true})
	if _, err := e.pool.Exec(ctx, `UPDATE posts SET created_at = now() - interval '400 days', expires_at = now() - interval '200 days' WHERE id = $1`, kept.ID); err != nil {
		t.Fatal(err)
	}

	before := e.outcomes()
	var beforeRows int
	e.pool.QueryRow(ctx, `SELECT count(*) FROM post_outcomes WHERE outcome IN ('expired','removed')`).Scan(&beforeRows)
	for i := 0; i < 2; i++ { // the second run must change nothing
		if _, err := e.h.store.SweepRetention(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.outcomes() - before; got != 2 {
		t.Fatalf("sweep wrote %d outcome rows, want 2 (expired + removed; reunited wrote its own earlier)", got)
	}
	for _, id := range []string{expired.ID, removed.ID, reunited.ID} {
		if e.count(`SELECT count(*) FROM posts WHERE id = $1`, id) != 0 {
			t.Errorf("post %s survived the sweep", id)
		}
	}
	if e.count(`SELECT count(*) FROM posts WHERE id = $1`, kept.ID) != 1 || !e.fileExists(kIDs[0]) {
		t.Errorf("kept post was swept")
	}
	if e.fileExists(eIDs[0]) || e.fileExists(eIDs[1]) {
		t.Errorf("photo files of swept post remain")
	}

	// Outcome row content: coarse and bucketed.
	var area, bucket string
	var month time.Time
	var photos int16
	var contact bool
	err := e.pool.QueryRow(ctx, `SELECT area, days_bucket, posted_month, photo_count, contact_given FROM post_outcomes
		WHERE outcome = 'expired' ORDER BY id DESC LIMIT 1`).Scan(&area, &bucket, &month, &photos, &contact)
	if err != nil {
		t.Fatal(err)
	}
	if len(area) != 5 || bucket != "15-30" || month.Day() != 1 || photos != 2 || !contact {
		t.Errorf("outcome row: area %q bucket %q month %v photos %d contact %v", area, bucket, month, photos, contact)
	}

	// Owner delete: active post leaves one row, a reunited one none (already written).
	a, aIDs := e.fullPost(1, "A")
	before = e.outcomes()
	if c, _ := e.do("DELETE", "/api/v1/posts/"+a.ID, a.ManageToken, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	if e.outcomes()-before != 1 || e.fileExists(aIDs[0]) {
		t.Errorf("owner delete: %d outcome rows, photo file present %v", e.outcomes()-before, e.fileExists(aIDs[0]))
	}
	before = e.outcomes()
	if c, _ := e.do("DELETE", "/api/v1/posts/"+kept.ID, kept.ManageToken, nil); c != 204 {
		t.Fatalf("delete kept: %d", c)
	}
	if e.outcomes() != before || e.fileExists(kIDs[0]) {
		t.Errorf("deleting a kept post: extra outcome rows %d, cover file present %v", e.outcomes()-before, e.fileExists(kIDs[0]))
	}
}

func TestGalleryOrderAndPaging(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var ids []string
	for _, name := range []string{"A", "B", "C"} {
		p, _ := e.fullPost(1, name)
		e.reunite(p, map[string]any{"keep": true})
		ids = append(ids, p.ID)
	}
	// A: oldest month, B: newest, C: middle.
	set := func(id, month string) {
		e.pool.Exec(ctx, `UPDATE posts SET created_at = $2::timestamptz, updated_at = $2::timestamptz, reunited_at = $2::timestamptz,
			expires_at = $2::timestamptz + interval '1 month' WHERE id = $1`, id, month)
	}
	set(ids[0], "1990-01-01T00:00:00Z")
	set(ids[1], "1990-03-01T00:00:00Z")
	set(ids[2], "1990-02-01T00:00:00Z")
	// Hidden by moderation: not in the gallery.
	h, _ := e.fullPost(1, "H")
	e.reunite(h, map[string]any{"keep": true})
	e.pool.Exec(ctx, `UPDATE posts SET moderation = 'held', reunited_at = '1990-04-01T00:00:00Z' WHERE id = $1`, h.ID)

	_, b := e.do("GET", "/api/v1/reunited?limit=100", "", nil)
	var got []KeptPost
	json.Unmarshal(b, &got)
	var order []string
	for _, g := range got {
		for _, id := range ids {
			if g.ID == id {
				order = append(order, g.Name)
			}
		}
		if g.ID == h.ID {
			t.Errorf("held kept post in gallery")
		}
	}
	if !reflect.DeepEqual(order, []string{"B", "C", "A"}) {
		t.Errorf("order %v", order)
	}
	_, b = e.do("GET", "/api/v1/reunited?limit=1", "", nil)
	json.Unmarshal(b, &got)
	if len(got) != 1 {
		t.Errorf("limit: %d", len(got))
	}
	if c, _ := e.do("GET", "/api/v1/reunited?limit=0", "", nil); c != 422 {
		t.Errorf("bad limit: %d", c)
	}
}

func (e *env) inGallery(id string) bool {
	e.t.Helper()
	c, b := e.do("GET", "/api/v1/reunited?limit=100", "", nil)
	if c != 200 {
		e.t.Fatalf("gallery: %d", c)
	}
	return containsID(b, id)
}

func TestGalleryOnlyApprovedAndNoOpenReport(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _ := e.fullPost(1, "Pend")
	if c := e.reunite(p, map[string]any{"keep": true}); c != 200 {
		t.Fatal(c)
	}
	e.pool.Exec(ctx, `UPDATE posts SET moderation = 'pending' WHERE id = $1`, p.ID)
	if e.inGallery(p.ID) {
		t.Errorf("pending kept post in gallery")
	}
	e.pool.Exec(ctx, `UPDATE posts SET moderation = 'approved' WHERE id = $1`, p.ID)
	if !e.inGallery(p.ID) {
		t.Fatalf("approved kept post missing")
	}
	e.pool.Exec(ctx, `INSERT INTO reports (post_id, reason, reporter_hash) VALUES ($1, 'spam', '\x02')`, p.ID)
	if e.inGallery(p.ID) {
		t.Errorf("kept post with an open report in gallery")
	}
	e.pool.Exec(ctx, `UPDATE reports SET handled_at = now() WHERE post_id = $1`, p.ID)
	if !e.inGallery(p.ID) {
		t.Errorf("kept post still hidden after the report was handled")
	}
}

func TestReportsSurviveReunite(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, keep := range []bool{false, true} {
		p, _ := e.fullPost(1, "Rep")
		e.pool.Exec(ctx, `INSERT INTO reports (post_id, reason, reporter_hash) VALUES ($1, 'abuse', '\x03')`, p.ID)
		if c := e.reunite(p, map[string]any{"keep": keep}); c != 200 {
			t.Fatal(c)
		}
		if n := e.count(`SELECT count(*) FROM reports WHERE post_id = $1 AND reason = 'abuse' AND handled_at IS NULL`, p.ID); n != 1 {
			t.Errorf("keep=%v: open report lost at reunite (%d)", keep, n)
		}
		if n := e.count(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'reports'`); n != 6 {
			t.Errorf("reports has %d columns; check that none holds message text or contact", n)
		}
		if keep && e.inGallery(p.ID) {
			t.Errorf("kept post with open report in gallery")
		}
	}
}

func TestSweepableOrModeratableGuard(t *testing.T) {
	e := newEnv(t)
	k, _ := e.fullPost(1, "K")
	e.reunite(k, map[string]any{"keep": true})
	u, _ := e.fullPost(1, "U")
	e.reunite(u, map[string]any{})
	// Changed on purpose in story 105 (see TestSweepableGuardKeptPosts): the guard still keeps an approved kept post.
	if n := e.count(`SELECT count(*) FROM posts WHERE id IN ($1, $2) AND `+SweepableOrModeratable(""), k.ID, u.ID); n != 1 {
		t.Errorf("guard matched %d of 2 posts, want only the unkept one", n)
	}
}

// Story 105 changes the guard on purpose: a kept post is now also exempt while it is
// held or has an open report (a person has to look first), and a rejected kept post
// is sweepable only 14 days after the decision.
func TestSweepableGuardKeptPosts(t *testing.T) {
	e := newEnv(t)
	type tc struct {
		name           string
		state          string
		openReport     bool
		decidedDaysAgo int // 0 = no "rejected" log row
		want           bool
	}
	for _, c := range []tc{
		{"pending", "pending", false, 0, false},
		{"approved", "approved", false, 0, false},
		{"held", "held", false, 0, false},
		{"held months ago", "held", false, 0, false},
		{"approved with open report", "approved", true, 0, false},
		{"rejected 13 days ago", "rejected", false, 13, false},
		{"rejected 15 days ago", "rejected", false, 15, true},
		{"rejected 200 days ago with open report", "rejected", true, 200, false},
		// Changed on purpose in story 105 round 1: without a decision row the 14 days count from expires_at.
		{"rejected without a decision row, expires_at ahead", "rejected", false, 0, false},
	} {
		k, _ := e.fullPost(1, "K")
		e.reunite(k, map[string]any{"keep": true})
		e.pool.Exec(context.Background(), `UPDATE posts SET moderation = $2 WHERE id = $1`, k.ID, c.state)
		if c.openReport {
			e.pool.Exec(context.Background(), `INSERT INTO reports (post_id, reason, reporter_hash) VALUES ($1, 'x', decode(repeat('0b', 32), 'hex'))`, k.ID)
		}
		if c.decidedDaysAgo > 0 {
			e.pool.Exec(context.Background(), `INSERT INTO moderation_log (post_id, stage, verdict, created_at) VALUES ($1, 'human', 'rejected', now() - make_interval(days => $2))`, k.ID, c.decidedDaysAgo)
		}
		n := e.count(`SELECT count(*) FROM posts WHERE id = $1 AND `+SweepableOrModeratable(""), k.ID)
		if (n == 1) != c.want {
			t.Errorf("kept post %s: sweepable=%v, want %v", c.name, n == 1, c.want)
		}
	}
}

func TestSweepRetentionKeptRejectedAfter14Days(t *testing.T) {
	e := newEnv(t)
	mk := func(daysAgo int) string {
		k, _ := e.fullPost(1, "K")
		e.reunite(k, map[string]any{"keep": true})
		e.pool.Exec(context.Background(), `UPDATE posts SET moderation = 'rejected' WHERE id = $1`, k.ID)
		e.pool.Exec(context.Background(), `INSERT INTO moderation_log (post_id, stage, verdict, created_at) VALUES ($1, 'human', 'rejected', now() - make_interval(days => $2))`, k.ID, daysAgo)
		return k.ID
	}
	young, old := mk(13), mk(15)
	if _, err := e.h.store.SweepRetention(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.count(`SELECT count(*) FROM posts WHERE id = $1`, young) != 1 {
		t.Error("rejected kept post 13 days after the decision was deleted")
	}
	if e.count(`SELECT count(*) FROM posts WHERE id = $1`, old) != 0 {
		t.Error("rejected kept post 15 days after the decision was not deleted")
	}
}

// A post that was hidden and then marked found and kept has no decision row any
// more (keeping removes the log); the 14 days count from expires_at.
func TestSweepRetentionKeptRejectedWithoutLogRow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mk := func() string {
		p, _ := e.fullPost(1, "K")
		e.pool.Exec(ctx, `UPDATE posts SET moderation = 'rejected' WHERE id = $1`, p.ID)
		e.pool.Exec(ctx, `INSERT INTO moderation_log (post_id, stage, verdict) VALUES ($1, 'human', 'rejected')`, p.ID)
		if c := e.reunite(p, map[string]any{"keep": true}); c != 200 {
			t.Fatalf("reunite: %d", c)
		}
		if n := e.count(`SELECT count(*) FROM moderation_log WHERE post_id = $1`, p.ID); n != 0 {
			t.Fatalf("log rows left after keeping: %d", n)
		}
		return p.ID
	}
	id := mk()
	sweep := func() {
		if _, err := e.h.store.SweepRetention(ctx); err != nil {
			t.Fatal(err)
		}
	}
	sweep() // expires_at is still ahead
	if e.count(`SELECT count(*) FROM posts WHERE id = $1`, id) != 1 {
		t.Fatal("deleted before the limit (expires_at ahead)")
	}
	e.pool.Exec(ctx, `UPDATE posts SET created_at = now() - interval '60 days', expires_at = now() - interval '13 days' WHERE id = $1`, id)
	sweep()
	if e.count(`SELECT count(*) FROM posts WHERE id = $1`, id) != 1 {
		t.Fatal("deleted 13 days after expires_at")
	}
	e.pool.Exec(ctx, `INSERT INTO reports (post_id, reason, reporter_hash) VALUES ($1, 'x', decode(repeat('0c', 32), 'hex'))`, id)
	e.pool.Exec(ctx, `UPDATE posts SET created_at = now() - interval '60 days', expires_at = now() - interval '15 days' WHERE id = $1`, id)
	sweep()
	if e.count(`SELECT count(*) FROM posts WHERE id = $1`, id) != 1 {
		t.Fatal("deleted 15 days after expires_at while a report is open")
	}
	e.pool.Exec(ctx, `UPDATE reports SET handled_at = now() WHERE post_id = $1`, id)
	sweep()
	if e.count(`SELECT count(*) FROM posts WHERE id = $1`, id) != 0 {
		t.Fatal("not deleted 15 days after expires_at")
	}
}

func TestOwnerGetKeepAfterReunion(t *testing.T) {
	e := newEnv(t)
	k, _ := e.fullPost(1, "K")
	if c := e.reunite(k, map[string]any{"keep": true}); c != 200 {
		t.Fatalf("reunite: %d", c)
	}
	has := func(token string) (int, bool, bool) {
		code, b := e.do("GET", "/api/v1/posts/"+k.ID, token, nil)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		v, ok := m["keep_after_reunion"]
		return code, ok, v == true
	}
	if code, ok, v := has(k.ManageToken); code != 200 || !ok || !v {
		t.Errorf("valid token: code %d present %v value %v", code, ok, v)
	}
	first := "A"
	if k.ManageToken[0] == 'A' {
		first = "B"
	}
	if code, ok, _ := has(first + k.ManageToken[1:]); code != 404 || ok {
		t.Errorf("wrong token: code %d present %v", code, ok)
	}
	if code, ok, _ := has(""); code != 404 || ok {
		t.Errorf("no token: code %d present %v", code, ok)
	}
	a, _ := e.create(validPost())
	if _, ok, _ := has(a.ManageToken); ok {
		t.Errorf("another post's token leaked the field")
	}
}
