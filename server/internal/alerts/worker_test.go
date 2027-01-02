package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
	"github.com/Drznedaj/gde-je-macker/server/internal/push"
)

var testTopicKey = []byte("test-topic-key-0123456789abcdef-xx")

// fakeSender stands in for the Web Push sender: no network in tests.
type fakeSender struct {
	mu    sync.Mutex
	calls []call
	errs  map[string]error // endpoint -> error to return
}

type call struct {
	endpoint string
	payload  []byte
	opts     push.Options
}

func (f *fakeSender) SendWith(_ context.Context, to posts.OwnerPush, payload []byte, o push.Options) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{to.Endpoint, payload, o})
	return f.errs[to.Endpoint]
}

func (f *fakeSender) sentTo(endpoint string) []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if c.endpoint == endpoint {
			out = append(out, c)
		}
	}
	return out
}

type tenv struct {
	t    *testing.T
	pool *pgxpool.Pool
	send *fakeSender
	tag  string
	ids  []string // posts created
	subs []string // subscriptions created
}

func newTEnv(t *testing.T) *tenv {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_DATABASE_URL not set in CI")
		}
		t.Skip("TEST_DATABASE_URL not set (use make test)")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skip("no database")
	}
	if _, err := pool.Exec(ctx, "SELECT alert_due_at FROM posts LIMIT 0"); err != nil {
		pool.Close()
		t.Skip("database not reachable or not migrated")
	}
	e := &tenv{t: t, pool: pool, send: &fakeSender{errs: map[string]error{}}, tag: fmt.Sprintf("%d", time.Now().UnixNano())}
	t.Cleanup(func() {
		for _, id := range e.ids {
			pool.Exec(ctx, `DELETE FROM posts WHERE id = $1`, id)
		}
		for _, id := range e.subs {
			pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE id = $1`, id)
		}
		pool.Close()
	})
	return e
}

func (e *tenv) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

// post inserts an approved, active post at (lat, lon) whose alert job is due now.
func (e *tenv) post(kind, species string, lat, lon float64) string {
	e.t.Helper()
	var id string
	err := e.pool.QueryRow(context.Background(), `
		INSERT INTO posts (kind, species, goes_outside, description, contact, last_seen_point, last_seen_at, manage_token_hash,
			moderation, alert_due_at, expires_at)
		VALUES ($1::post_kind, $2::species, 'yes', 'SECRET-DESCRIPTION chip 941000055500001', 'secret@example.org',
			ST_SetSRID(ST_MakePoint($4, $3), 4326)::geography, now(), '\x01', 'approved', now(), now() + interval '30 days')
		RETURNING id::text`, kind, species, lat, lon).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	e.ids = append(e.ids, id)
	return id
}

// sub registers a subscription with one 2 km place in the cell holding (lat, lon).
func (e *tenv) sub(name string, lat, lon float64, lang string, filter []string) string {
	e.t.Helper()
	var id string
	err := e.pool.QueryRow(context.Background(), `
		INSERT INTO push_subscriptions (transport, endpoint, p256dh, auth, lang, species_filter)
		VALUES ('webpush', $1, 'p', 'a', $2, $3::text[]::species[]) RETURNING id::text`,
		e.ep(name), lang, filter).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	e.subs = append(e.subs, id)
	e.place(id, lat, lon, 2000)
	return id
}

// place adds a place (the cell holding the pin, never the pin) with a radius to a subscription.
func (e *tenv) place(sub string, lat, lon float64, radius int) {
	e.t.Helper()
	e.exec(`INSERT INTO push_subscription_areas (subscription_id, cell, radius_m) VALUES ($1::uuid, $2, $3)`,
		sub, CellOf(lat, lon), radius)
}

func (e *tenv) ep(name string) string { return "https://push.example.com/alerts-" + e.tag + "-" + name }

func (e *tenv) worker(post string) *Worker {
	w := NewWorker(e.pool, e.send, testTopicKey, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w.only = []string{post}
	return w
}

func (e *tenv) tick(w *Worker) []Result {
	e.t.Helper()
	rs, err := w.Tick(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return rs
}

func (e *tenv) stage(post string) (stage string, due bool) {
	e.t.Helper()
	err := e.pool.QueryRow(context.Background(), `SELECT alert_stage::text, alert_due_at IS NOT NULL FROM posts WHERE id = $1`, post).Scan(&stage, &due)
	if err != nil {
		e.t.Fatal(err)
	}
	return
}

// foreign registers a device that belongs to no test of this package, standing in for
// the rows other packages' tests leave in the shared database.
func (e *tenv) foreign(name string, lat, lon float64) {
	e.t.Helper()
	var id string
	err := e.pool.QueryRow(context.Background(), `
		INSERT INTO push_subscriptions (transport, endpoint, p256dh, auth, lang)
		VALUES ('webpush', $1, 'p', 'a', 'en') RETURNING id::text`,
		"https://push.example.com/foreign-"+e.tag+"-"+name).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	e.subs = append(e.subs, id)
	e.place(id, lat, lon, 2000)
}

// sendRows counts the alert_sends rows of a post that belong to this test's own devices.
func (e *tenv) sendRows(post string) int {
	e.t.Helper()
	var n int
	err := e.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM alert_sends s JOIN push_subscriptions p ON p.id = s.subscription_id
		WHERE s.post_id = $1 AND p.endpoint LIKE $2`, post, e.ep("")+"%").Scan(&n)
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *tenv) wantSent(name string, n int) {
	e.t.Helper()
	if got := len(e.send.sentTo(e.ep(name))); got != n {
		e.t.Errorf("%s got %d alerts, want %d", name, got, n)
	}
}

func TestStage1NearbyOnlyWithFiltersAndPayload(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	e.sub("home", bgLat, bgLon, "sr-Latn", nil)
	la, lo := offset(bgLat, bgLon, 300, 90) // a neighbouring cell, inside the 2 km circle
	e.sub("near-en", la, lo, "en", []string{"dog"})
	e.sub("cats-only", bgLat, bgLon, "sr-Latn", []string{"cat"})
	fa, fo := offset(bgLat, bgLon, 5000, 0)
	e.sub("far", fa, fo, "sr-Latn", nil)
	e.sub("owner", bgLat, bgLon, "sr-Latn", nil)
	e.foreign("other-package", bgLat, bgLon) // another package's device in the same area
	e.exec(`INSERT INTO post_owner_push (post_id, transport, endpoint, p256dh, auth) VALUES ($1, 'webpush', $2, 'p', 'a')`, post, e.ep("owner"))

	rs := e.tick(e.worker(post))
	if len(rs) != 1 {
		t.Fatalf("results = %+v", rs)
	}
	e.wantSent("home", 1)
	e.wantSent("near-en", 1)
	e.wantSent("cats-only", 0) // species filter
	e.wantSent("far", 0)       // outside the radius
	e.wantSent("owner", 0)     // never the post's own owner device
	t.Logf("2/5/10 km search: %d cells, matched %d, sent %d", rs[0].Cells, rs[0].Matched, rs[0].Sent)

	c := e.send.sentTo(e.ep("near-en"))[0]
	if c.opts.TTL != 24*time.Hour || c.opts.Urgency != "high" || c.opts.Topic != push.TopicFor(testTopicKey, post) || len(c.opts.Topic) != 32 || !c.opts.Alert {
		t.Errorf("options = %+v", c.opts)
	}
	var p map[string]string
	if err := json.Unmarshal(c.payload, &p); err != nil {
		t.Fatal(err)
	}
	if len(p) != 3 || p["type"] != "alert" || p["post_id"] != post || p["title"] != "Lost dog nearby" {
		t.Errorf("payload = %s", c.payload)
	}
	// Title in the subscription's language (sr-Latn default).
	var h map[string]string
	json.Unmarshal(e.send.sentTo(e.ep("home"))[0].payload, &h)
	if h["title"] != "Nestao pas u blizini" {
		t.Errorf("sr-Latn title = %q", h["title"])
	}
	for _, bad := range []string{"SECRET", "secret@", "941000055500001", "44.8", "20.46"} {
		if strings.Contains(string(c.payload), bad) {
			t.Errorf("payload leaks %q: %s", bad, c.payload)
		}
	}
	if st, _ := e.stage(post); st != "initial" {
		t.Errorf("alert_stage = %s", st)
	}
	if rows := e.sendRows(post); rows != 2 {
		t.Errorf("alert_sends rows = %d, want 2", rows)
	}
}

func TestPayloadTitlesAreShortAndPersonalDataFree(t *testing.T) {
	for lang, m := range titles {
		for k, v := range m {
			if len(v) == 0 || len([]rune(v)) > 40 {
				t.Errorf("%s %s title %q", lang, k, v)
			}
		}
	}
	if Title("de", "found", "cat") != "Pronađena mačka u blizini" || Title("en", "x", "y") != "Pet nearby" {
		t.Error("title fallbacks")
	}
	if DailyCap != 10 {
		t.Errorf("DailyCap = %d", DailyCap)
	}
}

func TestNoiseCapDropsExtraAlerts(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	full := e.sub("full", bgLat, bgLon, "sr-Latn", nil)
	e.sub("fresh", bgLat, bgLon, "sr-Latn", nil)
	for i := 0; i < DailyCap; i++ { // ten earlier alerts today on the "full" device
		old := e.post("lost", "cat", bgLat, bgLon)
		e.exec(`UPDATE posts SET status = 'removed', alert_due_at = NULL WHERE id = $1`, old)
		e.exec(`INSERT INTO alert_sends (subscription_id, post_id) VALUES ($1, $2)`, full, old)
	}
	rs := e.tick(e.worker(post))
	e.wantSent("full", 0)
	e.wantSent("fresh", 1)
	if rs[0].Dropped < 1 {
		t.Errorf("dropped = %d", rs[0].Dropped)
	}
	// An alert that is older than 24 h no longer counts.
	e.exec(`UPDATE alert_sends SET sent_at = now() - interval '25 hours' WHERE subscription_id = $1`, full)
	post2 := e.post("lost", "dog", bgLat, bgLon)
	e.tick(e.worker(post2))
	e.wantSent("full", 1)
}

func TestNoDoubleSendOnRestart(t *testing.T) {
	e := newTEnv(t)
	post := e.post("found", "cat", bgLat, bgLon)
	e.sub("home", bgLat, bgLon, "en", nil)
	e.tick(e.worker(post))
	e.tick(e.worker(post)) // a restarted server picks up the same table
	e.wantSent("home", 1)
	// Found posts get stage 1 only: no stage 2 job is ever due.
	if st, due := e.stage(post); st != "initial" || due {
		t.Errorf("found post: stage %s due %v", st, due)
	}
	// Two workers claiming at once still send once.
	post2 := e.post("lost", "dog", bgLat, bgLon)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); e.worker(post2).Tick(context.Background()) }()
	}
	wg.Wait()
	n := 0
	for _, c := range e.send.sentTo(e.ep("home")) {
		if strings.Contains(string(c.payload), post2) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("post claimed by 4 workers was sent %d times", n)
	}
}

func TestPostRemovedBetweenClaimAndSendIsNotSent(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	e.sub("home", bgLat, bgLon, "sr-Latn", nil)
	w := e.worker(post)
	w.afterClaim = func() { e.exec(`UPDATE posts SET status = 'removed' WHERE id = $1`, post) }
	e.tick(w)
	e.wantSent("home", 0)
	// Pulled back to review (held) after the claim: also not sent.
	post2 := e.post("lost", "dog", bgLat, bgLon)
	w2 := e.worker(post2)
	w2.afterClaim = func() { e.exec(`UPDATE posts SET moderation = 'held' WHERE id = $1`, post2) }
	e.tick(w2)
	e.wantSent("home", 0)
}

func TestUnapprovedPostIsNotClaimed(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	e.exec(`UPDATE posts SET moderation = 'pending' WHERE id = $1`, post)
	e.sub("home", bgLat, bgLon, "sr-Latn", nil)
	if rs := e.tick(e.worker(post)); len(rs) != 0 {
		t.Fatalf("pending post claimed: %+v", rs)
	}
	e.wantSent("home", 0)
}

func TestGoneSubscriptionIsDeletedOthersKept(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	e.sub("gone", bgLat, bgLon, "sr-Latn", nil)
	e.sub("flaky", bgLat, bgLon, "sr-Latn", nil)
	e.send.errs[e.ep("gone")] = posts.ErrPushGone
	e.send.errs[e.ep("flaky")] = fmt.Errorf("push: service answered 503")
	e.sub("refused", bgLat, bgLon, "sr-Latn", nil)
	e.send.errs[e.ep("refused")] = fmt.Errorf("push: request failed: %w", push.ErrDefinite)
	rs := e.tick(e.worker(post))
	if rs[0].Gone < 1 || rs[0].Failed < 2 {
		t.Errorf("result = %+v", rs[0])
	}
	var gone, flaky int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM push_subscriptions WHERE endpoint = $1`, e.ep("gone")).Scan(&gone)
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM push_subscriptions WHERE endpoint = $1`, e.ep("flaky")).Scan(&flaky)
	if gone != 0 || flaky != 1 {
		t.Errorf("gone rows %d, flaky rows %d", gone, flaky)
	}
	// A definite failure gives the slot back; a 5xx/timeout keeps it (the push
	// service may still deliver, so the device must not get a second alert).
	rowsFor := func(name string) (n int) {
		e.pool.QueryRow(context.Background(), `SELECT count(*) FROM alert_sends s JOIN push_subscriptions p ON p.id = s.subscription_id WHERE p.endpoint = $1`, e.ep(name)).Scan(&n)
		return n
	}
	if n := rowsFor("refused"); n != 0 {
		t.Errorf("definite failure kept %d rows", n)
	}
	if n := rowsFor("flaky"); n != 1 {
		t.Errorf("uncertain failure kept %d rows, want 1", n)
	}
}

func TestMaintainSweepsOldRowsAndDeadJobs(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	sub := e.sub("home", bgLat, bgLon, "sr-Latn", nil)
	e.exec(`INSERT INTO alert_sends (subscription_id, post_id, sent_at) VALUES ($1, $2, now() - interval '3 days')`, sub, post)
	late := e.post("lost", "dog", bgLat, bgLon)
	e.exec(`UPDATE posts SET alert_due_at = now() - interval '13 hours' WHERE id = $1`, late)
	gone := e.post("lost", "dog", bgLat, bgLon)
	e.exec(`UPDATE posts SET status = 'removed' WHERE id = $1`, gone)
	if err := e.worker(post).Maintain(context.Background()); err != nil {
		t.Fatal(err)
	}
	var n int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM alert_sends WHERE post_id = $1`, post).Scan(&n)
	if n != 0 {
		t.Error("old alert_sends row not swept")
	}
	if st, due := e.stage(late); st != "initial" || due {
		t.Errorf("late job: %s %v", st, due)
	}
	if _, due := e.stage(gone); due {
		t.Error("removed post keeps a job")
	}
	if _, due := e.stage(post); !due {
		t.Error("a fresh job was dropped")
	}
}

func TestAlertSendsCascade(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	sub := e.sub("home", bgLat, bgLon, "sr-Latn", nil)
	e.tick(e.worker(post))
	e.exec(`DELETE FROM posts WHERE id = $1`, post)
	var n int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM alert_sends WHERE subscription_id = $1`, sub).Scan(&n)
	if n != 0 {
		t.Errorf("%d alert_sends rows survive the post", n)
	}
}

// Two fan-outs for different posts hit the same device at 9 sends: exactly one gets through.
func TestCapHoldsUnderConcurrency(t *testing.T) {
	e := newTEnv(t)
	sub := e.sub("busy", bgLat, bgLon, "sr-Latn", nil)
	for i := 0; i < DailyCap-1; i++ {
		old := e.post("lost", "cat", bgLat, bgLon)
		e.exec(`UPDATE posts SET status = 'removed', alert_due_at = NULL WHERE id = $1`, old)
		e.exec(`INSERT INTO alert_sends (subscription_id, post_id) VALUES ($1, $2)`, sub, old)
	}
	w := e.worker(sub)
	var jobs [2]job
	for i := range jobs {
		jobs[i] = job{id: e.post("lost", "dog", bgLat, bgLon), kind: "lost", species: "dog"}
	}
	s := subRow{id: sub, endpoint: e.ep("busy"), p256dh: "p", auth: "a", lang: "sr-Latn", recent: DailyCap - 1}
	var wg sync.WaitGroup
	gate := make(chan struct{})
	errs := make([]error, len(jobs))
	for i := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			errs[i] = w.deliver(context.Background(), jobs[i], s)
		}()
	}
	close(gate)
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if err != errDropped {
			t.Errorf("unexpected error %v", err)
		}
	}
	if got := len(e.send.sentTo(e.ep("busy"))); ok != 1 || got != 1 {
		t.Errorf("succeeded %d, pushes %d, want 1 and 1", ok, got)
	}
	var n int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM alert_sends WHERE subscription_id = $1`, sub).Scan(&n)
	if n != DailyCap {
		t.Errorf("alert_sends rows = %d, want %d", n, DailyCap)
	}
}

// Claimed, then held before anything was sent: the claim is given back so a
// re-approval queues stage 1 again, and the alert goes out once.
func TestHeldAfterClaimIsRequeuedOnReapproval(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	e.sub("home", bgLat, bgLon, "sr-Latn", nil)
	e.foreign("other-package", bgLat, bgLon)
	w := e.worker(post)
	w.afterClaim = func() { e.exec(`UPDATE posts SET moderation = 'held' WHERE id = $1`, post) }
	e.tick(w)
	e.wantSent("home", 0)
	if stage, due := e.stage(post); stage != "none" || due {
		t.Fatalf("after unclaim: stage %s, due %v", stage, due)
	}
	// Approve hook (admin / moderation worker): stage none -> due now.
	const hook = `UPDATE posts SET moderation = 'approved', alert_due_at = CASE WHEN alert_stage = 'none' THEN now() END WHERE id = $1`
	e.exec(hook, post)
	e.tick(e.worker(post))
	e.wantSent("home", 1)
	// Approved again later: stage 1 already had sends, so nothing is queued.
	e.exec(`UPDATE posts SET moderation = 'held', alert_due_at = NULL WHERE id = $1`, post)
	e.exec(hook, post)
	if _, due := e.stage(post); due {
		t.Error("second approval queued stage 1 again")
	}
	e.tick(e.worker(post))
	e.wantSent("home", 1)
	if n := e.sendRows(post); n != 1 {
		t.Errorf("alert_sends rows = %d", n)
	}
}

// Approved again between the live check and the unclaim: stage 1 is queued, not lost.
func TestUnclaimRequeuesPostApprovedMeanwhile(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	e.exec(`UPDATE posts SET alert_stage = 'initial', alert_due_at = NULL WHERE id = $1`, post)
	e.worker(post).unclaim(context.Background(), post)
	if stage, due := e.stage(post); stage != "none" || !due {
		t.Errorf("stage %s, due %v; want none, queued", stage, due)
	}
}

// Sent to a device, then held before the next batch: the stage stays used.
func TestPostWithSendsKeepsItsStage(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	sub := e.sub("home", bgLat, bgLon, "sr-Latn", nil)
	e.exec(`INSERT INTO alert_sends (subscription_id, post_id) VALUES ($1, $2)`, sub, post)
	w := e.worker(post)
	w.afterClaim = func() { e.exec(`UPDATE posts SET moderation = 'held' WHERE id = $1`, post) }
	e.tick(w)
	if stage, _ := e.stage(post); stage != "initial" {
		t.Errorf("stage = %s, want initial", stage)
	}
}

// Rejected or removed after the claim: the claim is given back but never queued again.
func TestRejectedOrRemovedIsNeverRequeued(t *testing.T) {
	e := newTEnv(t)
	e.sub("home", bgLat, bgLon, "sr-Latn", nil)
	for _, set := range []string{"moderation = 'rejected'", "status = 'removed'"} {
		post := e.post("lost", "dog", bgLat, bgLon)
		w := e.worker(post)
		w.afterClaim = func() { e.exec("UPDATE posts SET "+set+" WHERE id = $1", post) }
		e.tick(w)
		if _, due := e.stage(post); due {
			t.Errorf("%s: job queued again", set)
		}
		if rs := e.tick(e.worker(post)); len(rs) != 0 {
			t.Errorf("%s: claimed again", set)
		}
	}
	e.wantSent("home", 0)
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
