package admin

// Story 105: find, hide, restore and delete any post.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// keptPost makes a kept found-pet post (no kind or species) in the given moderation state.
func (e *env) keptPost(state string) string {
	e.t.Helper()
	id := e.post(state, "", 24*time.Hour)
	e.exec(`UPDATE posts SET status = 'reunited', keep_after_reunion = true, kind = NULL, species = NULL, last_seen_point = NULL,
		last_seen_at = NULL, contact = NULL, chip_hmac = NULL, reunited_at = now() - interval '60 days',
		created_at = now() - interval '60 days', updated_at = now() - interval '60 days', expires_at = now() - interval '30 days' WHERE id = $1`, id)
	return id
}

func (e *env) get(id string) Post {
	e.t.Helper()
	w := do(e.rt, "GET", "/admin/posts/"+id, token, "")
	if w.Code != 200 {
		e.t.Fatalf("get: %d %s", w.Code, w.Body)
	}
	var p Post
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) report(id, hash string) {
	e.exec(`INSERT INTO reports (post_id, reason, reporter_hash) VALUES ($1, 'x', decode(repeat($2, 32), 'hex'))`, id, hash)
}

func TestLookupAnyPost(t *testing.T) {
	e := newEnv(t)
	for _, status := range []string{"active", "expired"} {
		id := e.post("approved", "opis", time.Hour)
		e.exec(`UPDATE posts SET status = $2::post_status WHERE id = $1`, id, status)
		p := e.get(id)
		if p.Status != status || p.Moderation != "approved" || p.Version == "" || p.Kept {
			t.Errorf("%s: %+v", status, p)
		}
		if (status == "active") != p.Visible {
			t.Errorf("%s: visible = %v", status, p.Visible)
		}
	}
	k := e.get(e.keptPost("approved"))
	if !k.Kept || k.Kind != "" || k.Species != "" || k.Name == "" {
		t.Errorf("kept: %+v", k)
	}
	if w := do(e.rt, "GET", "/admin/posts/11111111-1111-4111-8111-111111111111", token, ""); w.Code != 404 {
		t.Errorf("unknown: %d", w.Code)
	}
	if w := do(e.rt, "GET", "/admin/posts/nope", token, ""); w.Code != 404 {
		t.Errorf("bad id: %d", w.Code)
	}
	if w := do(e.rt, "GET", "/admin/posts/"+k.ID, "", ""); w.Code != 401 {
		t.Errorf("no token: %d", w.Code)
	}
}

func TestHideRestoreTable(t *testing.T) {
	type row struct {
		from, verdict, to string // to == "" means 409
		reported          bool
	}
	rows := []row{
		{"pending", "reject", "rejected", false}, {"approved", "reject", "rejected", false}, {"held", "reject", "rejected", false},
		{"rejected", "reject", "", false},
		{"pending", "approve", "approved", false}, {"held", "approve", "approved", false}, {"rejected", "approve", "approved", false},
		{"approved", "approve", "", false},
		{"approved", "approve", "approved", true}, // "U redu"
		{"approved", "reject", "rejected", true},
	}
	for _, kind := range []string{"active", "expired", "kept"} {
		for _, r := range rows {
			e := newEnv(t)
			var id string
			if kind == "kept" {
				id = e.keptPost(r.from)
			} else {
				id = e.post(r.from, "opis", time.Hour)
				e.exec(`UPDATE posts SET status = $2::post_status WHERE id = $1`, id, kind)
			}
			if r.reported {
				e.report(id, "0c")
			}
			w := e.decide(id, `{"verdict":"`+r.verdict+`","note":"n"}`)
			if r.to == "" {
				if w.Code != http.StatusConflict || e.state(id) != r.from {
					t.Errorf("%s %s->%s: %d state %s, want 409 and no change", kind, r.from, r.verdict, w.Code, e.state(id))
				}
				continue
			}
			if w.Code != 200 || e.state(id) != r.to {
				t.Errorf("%s %s %s: %d %s state %s, want %s", kind, r.from, r.verdict, w.Code, w.Body, e.state(id), r.to)
				continue
			}
			var p Post
			_ = json.Unmarshal(w.Body.Bytes(), &p)
			if p.Moderation != r.to || p.Status != map[string]string{"active": "active", "expired": "expired", "kept": "reunited"}[kind] {
				t.Errorf("%s %s %s: answer %+v", kind, r.from, r.verdict, p)
			}
			var n int
			e.pool.QueryRow(context.Background(), `SELECT count(*) FROM moderation_log WHERE post_id = $1 AND stage = 'human'`, id).Scan(&n)
			if n != 1 {
				t.Errorf("%s %s %s: %d human log rows", kind, r.from, r.verdict, n)
			}
			e.pool.QueryRow(context.Background(), `SELECT count(*) FROM reports WHERE post_id = $1 AND handled_at IS NULL`, id).Scan(&n)
			if n != 0 {
				t.Errorf("%s %s %s: %d reports still open", kind, r.from, r.verdict, n)
			}
		}
	}
}

func TestVersionChecks(t *testing.T) {
	e := newEnv(t)
	id := e.post("held", "opis", time.Hour)
	old := e.ver(id)

	send := func(body string) int {
		return do(e.rt, "POST", "/admin/posts/"+id+"/decision", token, body).Code
	}
	if c := send(`{"verdict":"approve"}`); c != 422 {
		t.Errorf("missing version: %d, want 422", c)
	}
	if c := send(`{"verdict":"approve","version":"0000"}`); c != 409 {
		t.Errorf("wrong version: %d, want 409", c)
	}
	if e.state(id) != "held" {
		t.Fatal("state changed on a refused decision")
	}
	// Each change makes the old version stale: text, photo, status, moderation, a new report.
	changes := map[string]string{
		"text":       `UPDATE posts SET description = 'novi opis' WHERE id = $1`,
		"status":     `UPDATE posts SET status = 'expired' WHERE id = $1`,
		"moderation": `UPDATE posts SET moderation = 'pending' WHERE id = $1`,
		"log row":    `INSERT INTO moderation_log (post_id, stage, verdict) VALUES ($1, 'llm', 'held')`,
		"report":     `INSERT INTO reports (post_id, reason, reporter_hash) VALUES ($1, 'x', decode(repeat('0d', 32), 'hex'))`,
		"photo":      `INSERT INTO post_photos (post_id, path, position, width, height) VALUES ($1, 'p.webp', 0, 10, 10)`,
	}
	seen := map[string]bool{old: true}
	for name, q := range changes {
		e.exec(q, id)
		v := e.ver(id)
		if seen[v] {
			t.Errorf("%s did not change the version", name)
		}
		seen[v] = true
	}
	if c := send(`{"verdict":"approve","version":"` + old + `"}`); c != 409 {
		t.Errorf("old version: %d, want 409", c)
	}
	// The current version works.
	if c := send(`{"verdict":"approve","version":"` + e.ver(id) + `"}`); c != 200 {
		t.Errorf("current version: %d", c)
	}
	// Delete needs it too.
	if w := do(e.rt, "DELETE", "/admin/posts/"+id, token, ""); w.Code != 422 {
		t.Errorf("delete without version: %d", w.Code)
	}
	if w := do(e.rt, "DELETE", "/admin/posts/"+id+"?version="+old, token, ""); w.Code != 409 {
		t.Errorf("delete with old version: %d", w.Code)
	}
	if e.count(`SELECT count(*) FROM posts WHERE id = $1`, id) != 1 {
		t.Error("post deleted on a refused delete")
	}
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestHideClearsUnsentAlertAndRestoreSendsNoSecond(t *testing.T) {
	e := newEnv(t)
	a := e.post("approved", "opis", time.Hour)
	e.exec(`UPDATE posts SET alert_due_at = now() WHERE id = $1`, a)
	if w := e.decide(a, `{"verdict":"reject"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if e.count(`SELECT count(*) FROM posts WHERE id = $1 AND alert_due_at IS NULL AND alert_stage = 'none'`, a) != 1 {
		t.Error("hide did not clear the unsent alert")
	}
	// Restore before any alert: the approve hook queues the first one.
	if w := e.decide(a, `{"verdict":"approve"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if e.count(`SELECT count(*) FROM posts WHERE id = $1 AND alert_due_at IS NOT NULL`, a) != 1 {
		t.Error("restore did not queue the first alert")
	}
	// A post whose alert already went out gets none.
	b := e.post("approved", "opis", time.Hour)
	e.exec(`UPDATE posts SET alert_stage = 'initial', alert_due_at = NULL WHERE id = $1`, b)
	e.decide(b, `{"verdict":"reject"}`)
	if w := e.decide(b, `{"verdict":"approve"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if e.count(`SELECT count(*) FROM posts WHERE id = $1 AND alert_due_at IS NULL AND alert_stage = 'initial'`, b) != 1 {
		t.Error("restore queued a second alert")
	}
}

func TestListsRejectedReportedAndKept(t *testing.T) {
	e := newEnv(t)
	rej := e.post("rejected", "odbijen", time.Hour)
	rep := e.post("approved", "prijavljen", time.Hour)
	e.report(rep, "0e")
	held := e.post("held", "zadrzan", time.Hour)
	keptHeld := e.keptPost("held")
	keptPend := e.keptPost("pending")
	keptRep := e.keptPost("approved")
	e.report(keptRep, "0f")
	keptOK := e.keptPost("approved")
	keptRejected := e.keptPost("rejected")
	expiredRep := e.post("approved", "istekao", time.Hour)
	e.exec(`UPDATE posts SET status = 'expired' WHERE id = $1`, expiredRep)
	e.report(expiredRep, "10")

	q := e.queue()
	in := func(ps []Post, id string) bool {
		for _, p := range ps {
			if p.ID == id {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		name string
		list []Post
		id   string
		want bool
	}{
		{"held in Zadrzani", q.Posts, held, true},
		{"kept held in Zadrzani", q.Posts, keptHeld, true},
		{"kept pending in Zadrzani", q.Posts, keptPend, true},
		{"kept hidden by report in Zadrzani", q.Posts, keptRep, true},
		{"kept approved not in Zadrzani", q.Posts, keptOK, false},
		{"kept rejected not in Zadrzani", q.Posts, keptRejected, false},
		{"reported in Prijavljeni", q.Reported, rep, true},
		{"held not in Prijavljeni", q.Reported, held, false},
		{"kept not in Prijavljeni", q.Reported, keptRep, false},
		{"expired reported not in Prijavljeni", q.Reported, expiredRep, false},
		{"rejected in Odbijeni", q.Rejected, rej, true},
		{"kept rejected in Odbijeni", q.Rejected, keptRejected, true},
		{"approved not in Odbijeni", q.Rejected, rep, false},
	} {
		if in(c.list, c.id) != c.want {
			t.Errorf("%s: got %v", c.name, !c.want)
		}
	}
	for _, p := range q.Reported {
		if p.ID == rep && (p.ReportCount != 1 || len(p.Reports) != 1 || !p.Visible) {
			t.Errorf("reported card: %+v", p)
		}
	}
	// Hiding the reported post moves it to Odbijeni, "U redu" removes it from Prijavljeni.
	e.decide(rep, `{"verdict":"reject"}`)
	if q := e.queue(); in(q.Reported, rep) || !in(q.Rejected, rep) {
		t.Error("hidden post not moved to Odbijeni")
	}
}

func TestListsAreCappedAt100(t *testing.T) {
	e := newEnv(t)
	e.exec(`DELETE FROM posts WHERE moderation = 'rejected'`)
	for i := 0; i < 101; i++ {
		e.post("rejected", "x", time.Hour)
	}
	if n := len(e.queue().Rejected); n != 100 {
		t.Errorf("rejected list has %d posts", n)
	}
}

func TestAdminDeleteLikeOwnerDelete(t *testing.T) {
	e := newEnv(t)
	id := e.post("rejected", "opis", time.Hour)
	var photo string
	e.pool.QueryRow(context.Background(), `INSERT INTO post_photos (post_id, path, position, width, height) VALUES ($1, 'p.webp', 0, 10, 10) RETURNING id::text`, id).Scan(&photo)
	e.exec(`INSERT INTO post_messages (post_id, body) VALUES ($1, 'poruka')`, id)
	e.report(id, "11")
	before := e.count(`SELECT count(*) FROM post_outcomes WHERE outcome = 'removed'`)
	e.logs.Reset()
	w := do(e.rt, "DELETE", "/admin/posts/"+id+"?version="+e.ver(id), token, "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	for _, q := range []string{`SELECT count(*) FROM posts WHERE id = $1`, `SELECT count(*) FROM post_photos WHERE post_id = $1`,
		`SELECT count(*) FROM post_messages WHERE post_id = $1`, `SELECT count(*) FROM reports WHERE post_id = $1`} {
		if e.count(q, id) != 0 {
			t.Errorf("not removed: %s", q)
		}
	}
	if got := e.count(`SELECT count(*) FROM post_outcomes WHERE outcome = 'removed'`); got != before+1 {
		t.Errorf("outcome rows %d -> %d, want one more", before, got)
	}
	out := e.logs.String()
	if strings.Count(out, "\n") != 1 || strings.Contains(out, id) || !strings.Contains(out, "action=post_delete") {
		t.Errorf("log: %q", out)
	}
	if w := do(e.rt, "DELETE", "/admin/posts/"+id+"?version=x", token, ""); w.Code != 404 {
		t.Errorf("delete again: %d", w.Code)
	}
	// A kept post leaves no second outcome row.
	k := e.keptPost("rejected")
	before = e.count(`SELECT count(*) FROM post_outcomes`)
	if w := do(e.rt, "DELETE", "/admin/posts/"+k+"?version="+e.ver(k), token, ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete kept: %d", w.Code)
	}
	if e.count(`SELECT count(*) FROM post_outcomes`) != before {
		t.Error("deleting a kept post wrote an outcome row")
	}
}
