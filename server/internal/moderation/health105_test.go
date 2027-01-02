package moderation

// Story 105: kept posts in the health answer, and an AI answer after a hide.

import (
	"context"
	"testing"
)

// keep turns the test post into a kept found-pet post.
func (e *wenv) keep(t *testing.T, id, state string) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE posts SET status = 'reunited', keep_after_reunion = true, kind = NULL, species = NULL,
		last_seen_point = NULL, last_seen_at = NULL, contact = NULL, chip_hmac = NULL, description = '',
		created_at = now() - interval '90 days', updated_at = now() - interval '60 days', expires_at = now() - interval '30 days',
		moderation = $2::moderation_state WHERE id = $1`, id, state); err != nil {
		t.Fatal(err)
	}
}

func TestHealthKeptPosts(t *testing.T) {
	for _, tc := range []struct {
		name, state, reportAge, heldLogAge string
		want                               int
	}{
		{"kept held long", "held", "", "45 minutes", 503},
		{"kept held just now", "held", "", "5 minutes", 200},
		{"kept approved, report open 45 minutes", "approved", "45 minutes", "", 503},
		{"kept approved, report open 5 minutes", "approved", "5 minutes", "", 200},
		{"kept approved, no report", "approved", "", "", 200},
		{"kept pending is never checked, no alarm", "pending", "", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newWEnv(t, 200, "approve.json")
			id := e.post("Siva macka", 0)
			e.keep(t, id, tc.state)
			if tc.reportAge != "" {
				e.pool.Exec(context.Background(), `INSERT INTO reports (post_id, reason, reporter_hash, created_at)
					VALUES ($1, 'x', decode(repeat('0a', 32), 'hex'), now() - $2::interval)`, id, tc.reportAge)
			}
			if tc.heldLogAge != "" {
				e.pool.Exec(context.Background(), `INSERT INTO moderation_log (post_id, stage, verdict, created_at)
					VALUES ($1, 'human', 'held', now() - $2::interval)`, id, tc.heldLogAge)
			}
			if code, _ := healthBody(t, e.w); code != tc.want {
				t.Errorf("got %d, want %d", code, tc.want)
			}
			// Every alarm can be cleared: a decision (or handled report) ends it.
			if tc.want == 503 {
				e.pool.Exec(context.Background(), `UPDATE posts SET moderation = 'approved' WHERE id = $1`, id)
				e.pool.Exec(context.Background(), `UPDATE reports SET handled_at = now() WHERE post_id = $1`, id)
				e.w.healthAt = e.w.healthAt.AddDate(-1, 0, 0)
				if code, _ := healthBody(t, e.w); code != 200 {
					t.Errorf("after the decision: got %d, want 200", code)
				}
			}
		})
	}
}

func TestHealthReportedVisiblePostRaisesNoAlarm(t *testing.T) {
	e := newWEnv(t, 200, "approve.json")
	id := e.post("Siva macka", 0)
	e.pool.Exec(context.Background(), `UPDATE posts SET moderation = 'approved' WHERE id = $1`, id)
	e.pool.Exec(context.Background(), `INSERT INTO reports (post_id, reason, reporter_hash, created_at)
		VALUES ($1, 'x', decode(repeat('0b', 32), 'hex'), now() - interval '5 hours')`, id)
	if code, _ := healthBody(t, e.w); code != 200 {
		t.Errorf("got %d, want 200", code)
	}
}

// A hide that lands while the AI is still thinking wins: the late answer changes nothing.
func TestAIAnswerAfterHideChangesNothing(t *testing.T) {
	e := newWEnv(t, 200, "approve.json")
	id := e.post("Siva macka", 0)
	e.api.hook = func() {
		e.pool.Exec(context.Background(), `UPDATE posts SET moderation = 'rejected', alert_due_at = NULL WHERE id = $1`, id)
	}
	e.tick()
	if s, _, _ := e.state(id); s != "rejected" {
		t.Errorf("moderation = %s, want rejected", s)
	}
	e.expectLog(id)
	var due bool
	e.pool.QueryRow(context.Background(), `SELECT alert_due_at IS NOT NULL FROM posts WHERE id = $1`, id).Scan(&due)
	if due {
		t.Error("the late answer queued an alert")
	}
}
