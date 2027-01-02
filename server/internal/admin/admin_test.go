package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

const (
	token         = "correct horse battery staple"
	secretContact = "tel-0641234567-SECRET"
)

func newHandler(t *testing.T, pool *pgxpool.Pool, files storage.Store) (*Handler, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	h := New(pool, files, slog.New(slog.NewTextHandler(logs, nil)), sha256.Sum256([]byte(token)))
	return h, logs
}

func router(h *Handler) http.Handler {
	mux := http.NewServeMux()
	h.Mount(mux)
	return http.StripPrefix("/api/v1", mux)
}

func do(h http.Handler, method, path, tok, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	r.RemoteAddr = "203.0.113.7:4321"
	if tok != "" {
		r.Header.Set(TokenHeader, tok)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestNoTokenAndWrongTokenAre401(t *testing.T) {
	for _, tok := range []string{"", "wrong", strings.ToUpper(token)} {
		for _, p := range []struct{ m, path string }{
			{"GET", "/admin/queue"},
			{"GET", "/admin/stats"},
			{"GET", "/admin/stats?days=7"},
			{"GET", "/admin/stats.csv"},
			{"GET", "/admin/media/11111111-1111-1111-1111-111111111111.webp"},
			{"POST", "/admin/posts/11111111-1111-1111-1111-111111111111/decision"},
			{"POST", "/admin/messages/11111111-1111-1111-1111-111111111111/decision"},
		} {
			// A fresh handler per request keeps the block rule out of this test.
			h, _ := newHandler(t, nil, nil) // never reaches the database
			w := do(router(h), p.m, p.path, tok, `{"verdict":"approve"}`)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s %s token %q: status %d, want 401", p.m, p.path, tok, w.Code)
			}
		}
	}
}

func TestAdminHeaders(t *testing.T) {
	h, _ := newHandler(t, nil, nil)
	w := do(router(h), "GET", "/admin/queue", "", "")
	hd := w.Header()
	if !strings.Contains(hd.Get("X-Robots-Tag"), "noindex") {
		t.Errorf("X-Robots-Tag = %q", hd.Get("X-Robots-Tag"))
	}
	if hd.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", hd.Get("Cache-Control"))
	}
	csp := hd.Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "script-src 'unsafe") {
		t.Errorf("CSP = %q", csp)
	}
}

func TestFiveFailuresBlockEvenTheRightToken(t *testing.T) {
	h, logs := newHandler(t, nil, nil)
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }
	ok := h.guard(false, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	call := func(tok string) int {
		r := httptest.NewRequest("GET", "/x", nil)
		r.RemoteAddr = "203.0.113.7:1"
		r.Header.Set(TokenHeader, tok)
		w := httptest.NewRecorder()
		ok.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 5; i++ {
		if c := call("bad"); c != 401 {
			t.Fatalf("failure %d: %d, want 401", i+1, c)
		}
	}
	if c := call(token); c != http.StatusTooManyRequests {
		t.Fatalf("right token while blocked: %d, want 429", c)
	}
	now = now.Add(14 * time.Minute)
	if c := call(token); c != http.StatusTooManyRequests {
		t.Fatalf("after 14 minutes: %d, want 429", c)
	}
	now = now.Add(2 * time.Minute)
	if c := call(token); c != http.StatusNoContent {
		t.Fatalf("after the block: %d, want 204", c)
	}
	if strings.Contains(logs.String(), "203.0.113.7") || strings.Contains(logs.String(), token) {
		t.Error("logs contain the client address or the token")
	}
	// Another client is not affected.
	r := httptest.NewRequest("GET", "/x", nil)
	r.RemoteAddr = "198.51.100.9:1"
	r.Header.Set(TokenHeader, token)
	w := httptest.NewRecorder()
	ok.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Errorf("other client: %d", w.Code)
	}
}

func TestRequestRateLimit(t *testing.T) {
	h, _ := newHandler(t, nil, nil)
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }
	ok := h.guard(false, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	call := func() int {
		r := httptest.NewRequest("GET", "/x", nil)
		r.RemoteAddr = "203.0.113.7:1"
		r.Header.Set(TokenHeader, token)
		w := httptest.NewRecorder()
		ok.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 30; i++ {
		if c := call(); c != 204 {
			t.Fatalf("request %d: %d", i+1, c)
		}
	}
	if c := call(); c != 429 {
		t.Fatalf("31st request: %d, want 429", c)
	}
	now = now.Add(61 * time.Second)
	if c := call(); c != 204 {
		t.Fatalf("after a minute: %d, want 204", c)
	}
}

func TestMissingTokenDoesNotCountTowardLockout(t *testing.T) {
	h, _ := newHandler(t, nil, nil)
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }
	ok := h.guard(false, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	call := func(tok string) int {
		r := httptest.NewRequest("GET", "/x", nil)
		r.RemoteAddr = "203.0.113.7:1"
		if tok != "" {
			r.Header.Set(TokenHeader, tok)
		}
		w := httptest.NewRecorder()
		ok.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 4; i++ {
		call("bad")
	}
	// Many cancelled prompts (no token) between the wrong guesses burn nothing.
	for i := 0; i < 3; i++ {
		now = now.Add(time.Second * 25)
		if c := call(""); c != 401 {
			t.Fatalf("no token: %d, want 401", c)
		}
	}
	if c := call(token); c != http.StatusNoContent {
		t.Fatalf("right token after 4 wrong + 3 empty: %d, want 204", c)
	}
}

func TestMediaHasItsOwnHigherLimit(t *testing.T) {
	h, _ := newHandler(t, nil, nil)
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }
	media := h.guard(true, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	api := h.guard(false, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	call := func(hd http.Handler) int {
		r := httptest.NewRequest("GET", "/x", nil)
		r.RemoteAddr = "203.0.113.7:1"
		r.Header.Set(TokenHeader, token)
		w := httptest.NewRecorder()
		hd.ServeHTTP(w, r)
		return w.Code
	}
	// A queue of 20 posts with 10 photos each: 200 photo loads, plus the queue and a decision.
	for i := 0; i < 200; i++ {
		if c := call(media); c != 204 {
			t.Fatalf("photo %d: %d, want 204", i+1, c)
		}
	}
	for i := 0; i < 30; i++ {
		if c := call(api); c != 204 {
			t.Fatalf("api call %d after photos: %d, want 204", i+1, c)
		}
	}
	// Photos are still bounded, so a runaway loop cannot go on forever.
	n := 200
	for call(media) == 204 {
		if n++; n > 1000 {
			t.Fatal("media limit never applies")
		}
	}
}

func TestParseTokenHashRejectsEmptyTokenHash(t *testing.T) {
	empty := sha256.Sum256(nil)
	for _, s := range []string{fmt.Sprintf("%x", empty), strings.ToUpper(fmt.Sprintf("%x", empty)), " " + fmt.Sprintf("%x", empty) + "\n"} {
		if _, err := ParseTokenHash(s); err == nil {
			t.Errorf("hash of an empty token accepted: %q", s)
		}
	}
	// Odd characters that hex.DecodeString alone would not catch.
	for _, bad := range []string{strings.Repeat("0f", 32) + "0f", "0x" + strings.Repeat("0f", 31), strings.Repeat("0g", 32)} {
		if _, err := ParseTokenHash(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestParseTokenHash(t *testing.T) {
	if _, err := ParseTokenHash(strings.Repeat("0f", 32)); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "zz", strings.Repeat("0f", 31), strings.Repeat("0f", 33), token} {
		if _, err := ParseTokenHash(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// ---- database tests ----

type env struct {
	t     *testing.T
	pool  *pgxpool.Pool
	files storage.Store
	h     *Handler
	rt    http.Handler
	logs  *bytes.Buffer
	ids   []string
}

// dbURL returns TEST_DATABASE_URL only; there is no default address. Unset: skip, or fail when CI is set.
func dbURL(t *testing.T) string {
	t.Helper()
	if v := os.Getenv("TEST_DATABASE_URL"); v != "" {
		return v
	}
	if os.Getenv("CI") != "" {
		t.Fatal("TEST_DATABASE_URL not set in CI")
	}
	t.Skip("TEST_DATABASE_URL not set (use make test)")
	return ""
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL(t))
	if err == nil {
		err = pool.Ping(ctx)
	}
	if err != nil {
		t.Skip("database not available (run make db-up): integration test skipped")
	}
	t.Cleanup(pool.Close)
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'posts' AND column_name = 'moderation_next_at'`).Scan(&n); err != nil || n == 0 {
		t.Skip("migrations not applied (run make db-reset): integration test skipped")
	}
	e := &env{t: t, pool: pool, files: storage.NewDisk(t.TempDir())}
	e.h, e.logs = newHandler(t, pool, e.files)
	e.h.now = time.Now
	e.rt = router(e.h)
	t.Cleanup(func() {
		pool.Exec(context.Background(), `DELETE FROM posts WHERE id = ANY($1::uuid[])`, e.ids)
	})
	return e
}

// post inserts a post with a secret contact in the given moderation state, createdAgo old.
func (e *env) post(state, desc string, createdAgo time.Duration) string {
	e.t.Helper()
	var id string
	err := e.pool.QueryRow(context.Background(), `INSERT INTO posts (kind, species, name, description, last_seen_point, last_seen_at, contact,
			manage_token_hash, expires_at, chipped, chip_hmac, moderation, created_at, updated_at)
		VALUES ('lost', 'cat', 'Maca', $1, ST_SetSRID(ST_MakePoint(20.46123, 44.81234), 4326)::geography, now(), $2,
			decode(repeat('cd', 32), 'hex'), now() + interval '30 days', 'yes', decode(repeat('ab', 32), 'hex'), $3::moderation_state,
			now() - $4::interval, now() - $4::interval)
		RETURNING id::text`, desc, secretContact, state, fmt.Sprintf("%d seconds", int(createdAgo.Seconds()))).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	e.ids = append(e.ids, id)
	return id
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) message(postID, state, body string) string {
	e.t.Helper()
	var id string
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO post_messages (post_id, body, moderation) VALUES ($1, $2, $3::moderation_state) RETURNING id::text`,
		postID, body, state).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) queue() Queue {
	e.t.Helper()
	w := do(e.rt, "GET", "/admin/queue", token, "")
	if w.Code != 200 {
		e.t.Fatalf("queue: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), secretContact) {
		e.t.Fatal("contact in the queue response")
	}
	var q Queue
	if err := json.Unmarshal(w.Body.Bytes(), &q); err != nil {
		e.t.Fatal(err)
	}
	return q
}

func (q Queue) hasPost(id string) *Post {
	for i := range q.Posts {
		if q.Posts[i].ID == id {
			return &q.Posts[i]
		}
	}
	return nil
}

// ver returns the version of the post as the lookup shows it ("x" when it is not found).
func (e *env) ver(id string) string {
	e.t.Helper()
	w := do(e.rt, "GET", "/admin/posts/"+id, token, "")
	var p Post
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil {
		return "x"
	}
	return p.Version
}

// decide posts a decision with the current version added to the JSON body.
func (e *env) decide(id, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	var m map[string]any
	if json.Unmarshal([]byte(body), &m) != nil {
		m = map[string]any{}
	}
	m["version"] = e.ver(id)
	b, _ := json.Marshal(m)
	return do(e.rt, "POST", "/admin/posts/"+id+"/decision", token, string(b))
}

func (e *env) state(id string) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(context.Background(), `SELECT moderation::text FROM posts WHERE id = $1`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func TestQueueShapeAndContactNeverShown(t *testing.T) {
	e := newEnv(t)
	older := e.post("held", "starija objava", 3*time.Hour)
	newer := e.post("held", "novija objava", time.Hour)
	approved := e.post("approved", "vec odobrena", time.Hour)
	waiting := e.post("pending", "ceka AI", 3*time.Hour)
	fresh := e.post("pending", "tek stigla", time.Minute)
	e.exec(`INSERT INTO moderation_log (post_id, stage, verdict, reason) VALUES ($1, 'deterministic', 'pending', 'no rule hit'), ($1, 'llm', 'held', 'sumnjiv link')`, older)
	for _, rep := range []string{"a", "b", "c"} {
		e.exec(`INSERT INTO reports (post_id, reason, reporter_hash) VALUES ($1, $2, decode(repeat('0a', 32), 'hex') || $3::bytea)`, older, "prevara "+rep, []byte(rep))
	}
	e.exec(`INSERT INTO reports (post_id, reason, reporter_hash, handled_at) VALUES ($1, 'stari', decode(repeat('0b', 32), 'hex'), now())`, older)
	pid := "a0a0a0a0-0000-4000-8000-000000000001"
	e.exec(`INSERT INTO post_photos (id, post_id, path, width, height, position) VALUES ($1, $2, $3, 10, 10, 0)`, pid, older, pid+".webp")
	hm := e.message(older, "held", "poruka sa linkom www.primer.rs")
	e.message(older, "pending", "obicna poruka")

	q := e.queue()
	if q.hasPost(approved) != nil || q.hasPost(waiting) != nil || q.hasPost(fresh) != nil {
		t.Error("only held posts belong in posts")
	}
	po, pn := q.hasPost(older), q.hasPost(newer)
	if po == nil || pn == nil {
		t.Fatal("held posts missing")
	}
	posOf := func(id string) int {
		for i, p := range q.Posts {
			if p.ID == id {
				return i
			}
		}
		return -1
	}
	if posOf(older) > posOf(newer) {
		t.Error("not oldest first")
	}
	if po.Description != "starija objava" || po.Kind != "lost" || po.Species != "cat" {
		t.Errorf("post fields: %+v", po)
	}
	if len(po.Reasons) != 2 || po.Reasons[0].Stage != "llm" || po.Reasons[0].Reason != "sumnjiv link" {
		t.Errorf("reasons (newest first): %+v", po.Reasons)
	}
	if po.ReportCount != 3 || len(po.Reports) != 3 {
		t.Errorf("reports: count %d, listed %d (handled ones must not count)", po.ReportCount, len(po.Reports))
	}
	if len(po.Photos) != 1 || po.Photos[0].URL != "/api/v1/admin/media/"+pid+".webp" {
		t.Errorf("photos: %+v", po.Photos)
	}
	found := false
	for _, w := range q.WaitingForAI {
		if w.ID == waiting {
			found = true
		}
		if w.ID == fresh {
			t.Error("a post pending for a minute is not waiting for the AI")
		}
	}
	if !found {
		t.Error("post pending for 3 hours missing from waiting_for_ai")
	}
	var msg *Message
	for i := range q.Messages {
		if q.Messages[i].ID == hm {
			msg = &q.Messages[i]
		}
	}
	if msg == nil || msg.PostID != older || !strings.Contains(msg.Body, "primer.rs") {
		t.Errorf("held message: %+v", msg)
	}
	for _, m := range q.Messages {
		if m.Body == "obicna poruka" {
			t.Error("a pending message is not held")
		}
	}
}

func TestApproveAndRejectPost(t *testing.T) {
	e := newEnv(t)
	a := e.post("held", "za odobravanje", time.Hour)
	r := e.post("held", "za odbijanje", time.Hour)
	for _, id := range []string{a, r} {
		e.exec(`INSERT INTO reports (post_id, reason, reporter_hash) VALUES ($1, 'x', decode(repeat('0a', 32), 'hex'))`, id)
	}

	w := e.decide(a, `{"verdict":"approve","note":"izgleda u redu"}`)
	if w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if s := e.state(a); s != "approved" {
		t.Errorf("state = %s", s)
	}
	var stage, verdict, reason string
	if err := e.pool.QueryRow(context.Background(), `SELECT stage::text, verdict::text, reason FROM moderation_log WHERE post_id = $1 ORDER BY id DESC LIMIT 1`, a).Scan(&stage, &verdict, &reason); err != nil {
		t.Fatal(err)
	}
	if stage != "human" || verdict != "approved" || reason != "izgleda u redu" {
		t.Errorf("log row: %s/%s/%q", stage, verdict, reason)
	}
	var open int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM reports WHERE post_id = $1 AND handled_at IS NULL`, a).Scan(&open)
	if open != 0 {
		t.Errorf("%d reports still open", open)
	}
	if e.queue().hasPost(a) != nil {
		t.Error("approved post still in the queue")
	}
	var queued bool // approve hook (story 056)
	e.pool.QueryRow(context.Background(), `SELECT alert_due_at IS NOT NULL FROM posts WHERE id = $1`, a).Scan(&queued)
	if !queued {
		t.Error("approval did not queue the alert job")
	}

	if w := e.decide(r, `{"verdict":"reject"}`); w.Code != 200 {
		t.Fatalf("reject: %d %s", w.Code, w.Body)
	}
	var rejectedQueued bool
	e.pool.QueryRow(context.Background(), `SELECT alert_due_at IS NOT NULL FROM posts WHERE id = $1`, r).Scan(&rejectedQueued)
	if rejectedQueued {
		t.Error("rejection queued an alert job")
	}
	if s := e.state(r); s != "rejected" {
		t.Errorf("state = %s", s)
	}
	var reasonPtr *string
	if err := e.pool.QueryRow(context.Background(), `SELECT stage::text, verdict::text, reason FROM moderation_log WHERE post_id = $1 ORDER BY id DESC LIMIT 1`, r).Scan(&stage, &verdict, &reasonPtr); err != nil {
		t.Fatal(err)
	}
	if stage != "human" || verdict != "rejected" || reasonPtr != nil {
		t.Errorf("log row: %s/%s/%v", stage, verdict, reasonPtr)
	}

	// A second decision on the same post conflicts and changes nothing (approved without an open report).
	if w := e.decide(a, `{"verdict":"approve"}`); w.Code != http.StatusConflict {
		t.Errorf("second decision: %d, want 409", w.Code)
	}
	if s := e.state(a); s != "approved" {
		t.Errorf("state changed to %s", s)
	}
}

func TestDecideWaitingPostAndBadInput(t *testing.T) {
	e := newEnv(t)
	p := e.post("pending", "ceka AI", 3*time.Hour)
	for _, body := range []string{`{}`, `{"verdict":"maybe"}`, `{"verdict":"approve","note":"` + strings.Repeat("x", 501) + `"}`} {
		if w := e.decide(p, body); w.Code != 422 {
			t.Errorf("%.40s: %d, want 422", body, w.Code)
		}
	}
	if w := do(e.rt, "POST", "/admin/posts/"+p+"/decision", token, `not json`); w.Code != 400 {
		t.Errorf("bad json: %d", w.Code)
	}
	if w := e.decide("not-a-uuid", `{"verdict":"approve"}`); w.Code != 404 {
		t.Errorf("bad id: %d", w.Code)
	}
	if w := e.decide("11111111-1111-4111-8111-111111111111", `{"verdict":"approve"}`); w.Code != 404 {
		t.Errorf("unknown post: %d", w.Code)
	}
	if s := e.state(p); s != "pending" {
		t.Fatalf("state = %s after bad input", s)
	}
	if w := e.decide(p, `{"verdict":"approve"}`); w.Code != 200 {
		t.Fatalf("approve waiting post: %d", w.Code)
	}
	if s := e.state(p); s != "approved" {
		t.Errorf("state = %s", s)
	}
}

func TestHeldMessageApprovedShowsOnce(t *testing.T) {
	e := newEnv(t)
	p := e.post("approved", "objava", time.Hour)
	m := e.message(p, "held", "poruka za proveru")
	rej := e.message(p, "held", "spam poruka")

	// The owner's box lists pending and approved messages (posts.ListMessages).
	visible := func() int {
		var n int
		e.pool.QueryRow(context.Background(), `SELECT count(*) FROM post_messages WHERE post_id = $1 AND moderation IN ('pending', 'approved') AND body = 'poruka za proveru'`, p).Scan(&n)
		return n
	}
	if visible() != 0 {
		t.Fatal("a held message must be hidden")
	}
	if w := do(e.rt, "POST", "/admin/messages/"+m+"/decision", token, `{"verdict":"approve"}`); w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if visible() != 1 {
		t.Errorf("approved message visible %d times, want once", visible())
	}
	if w := do(e.rt, "POST", "/admin/messages/"+m+"/decision", token, `{"verdict":"approve"}`); w.Code != http.StatusConflict {
		t.Errorf("approving twice: %d, want 409", w.Code)
	}
	if visible() != 1 {
		t.Errorf("visible %d times after a repeated approve", visible())
	}
	if w := do(e.rt, "POST", "/admin/messages/"+rej+"/decision", token, `{"verdict":"reject"}`); w.Code != 200 {
		t.Fatalf("reject: %d", w.Code)
	}
	var s string
	e.pool.QueryRow(context.Background(), `SELECT moderation::text FROM post_messages WHERE id = $1`, rej).Scan(&s)
	if s != "rejected" {
		t.Errorf("message state = %s", s)
	}
	for _, mm := range e.queue().Messages {
		if mm.ID == m || mm.ID == rej {
			t.Error("decided message still in the queue")
		}
	}
	if w := do(e.rt, "POST", "/admin/messages/11111111-1111-4111-8111-111111111111/decision", token, `{"verdict":"approve"}`); w.Code != 404 {
		t.Errorf("unknown message: %d", w.Code)
	}
}

func TestApprovingHeldMessagePushesOwnerExactlyOnce(t *testing.T) {
	e := newEnv(t)
	p := e.post("approved", "objava", time.Hour)
	m := e.message(p, "held", "poruka za proveru")
	rej := e.message(p, "held", "spam poruka")
	var got []string
	e.h.SetOwnerNotifier(func(id string) { got = append(got, id) })

	if w := do(e.rt, "POST", "/admin/messages/"+m+"/decision", token, `{"verdict":"approve"}`); w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if len(got) != 1 || got[0] != p {
		t.Fatalf("pushes after approve = %v, want one for %s", got, p)
	}
	if w := do(e.rt, "POST", "/admin/messages/"+m+"/decision", token, `{"verdict":"approve"}`); w.Code != http.StatusConflict {
		t.Fatalf("second approve: %d", w.Code)
	}
	if w := do(e.rt, "POST", "/admin/messages/"+rej+"/decision", token, `{"verdict":"reject"}`); w.Code != 200 {
		t.Fatalf("reject: %d", w.Code)
	}
	if len(got) != 1 {
		t.Errorf("pushes = %v, want exactly one (no repeat, none on reject)", got)
	}
}

func TestMediaServesHeldPostPhotoOnly(t *testing.T) {
	e := newEnv(t)
	p := e.post("held", "sa slikom", time.Hour)
	pid := "a0a0a0a0-0000-4000-8000-000000000002"
	e.exec(`INSERT INTO post_photos (id, post_id, path, width, height, position) VALUES ($1, $2, $3, 10, 10, 0)`, pid, p, pid+".webp")
	data := []byte("RIFFxxxxWEBPfake")
	if err := e.files.Put(context.Background(), pid+".webp", bytes.NewReader(data), int64(len(data)), "image/webp"); err != nil {
		t.Fatal(err)
	}
	w := do(e.rt, "GET", "/admin/media/"+pid+".webp", token, "")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("Content-Type") != "image/webp" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("media: %d %q %v", w.Code, w.Body, w.Header())
	}
	// A stored file that no post_photos row points at is not served.
	stray := "a0a0a0a0-0000-4000-8000-000000000003"
	e.files.Put(context.Background(), stray+".webp", bytes.NewReader(data), int64(len(data)), "image/webp")
	if w := do(e.rt, "GET", "/admin/media/"+stray+".webp", token, ""); w.Code != 404 {
		t.Errorf("stray file: %d, want 404", w.Code)
	}
	if w := do(e.rt, "GET", "/admin/media/../../etc/passwd", token, ""); w.Code == 200 {
		t.Error("path traversal served")
	}
}

func TestLogsHaveNoContentOrAddresses(t *testing.T) {
	e := newEnv(t)
	p := e.post("held", "tajni opis objave", time.Hour)
	do(e.rt, "GET", "/admin/queue", "wrong", "")
	e.decide(p, `{"verdict":"approve","note":"tajna beleska"}`)
	e.decide(p, `{"verdict":"approve"}`)
	out := e.logs.String()
	for _, leak := range []string{"tajni opis", "tajna beleska", secretContact, "203.0.113.7", token} {
		if strings.Contains(out, leak) {
			t.Errorf("logs contain %q", leak)
		}
	}
	if !strings.Contains(out, "admin decision") || !strings.Contains(out, "action=post_decision") || !strings.Contains(out, "verdict=approved") {
		t.Errorf("decision not logged with action and verdict: %s", out)
	}
	if strings.Contains(out, p) {
		t.Errorf("logs contain the post id: %s", out)
	}
}
