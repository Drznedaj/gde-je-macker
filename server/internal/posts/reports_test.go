package posts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// report sends POST /report as if from the given client address (the test
// server's peer is loopback, which is a trusted proxy, so X-Forwarded-For counts).
func (e *env) report(id, ip, reason string) int {
	e.t.Helper()
	b, _ := json.Marshal(map[string]string{"reason": reason})
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/posts/"+id+"/report", bytes.NewReader(b))
	req.Header.Set("X-Forwarded-For", ip)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (e *env) modState(id string) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(context.Background(), `SELECT moderation::text FROM posts WHERE id = $1`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func TestThreeDifferentReportersHoldThePost(t *testing.T) {
	e := newEnv(t)
	p, _ := e.create(validPost())
	for i, ip := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3"} {
		if c := e.report(p.ID, ip, "spam"); c != http.StatusAccepted {
			t.Fatalf("report %d: %d", i, c)
		}
		want := "pending"
		if i == 2 {
			want = "held"
		}
		if s := e.modState(p.ID); s != want {
			t.Fatalf("after report %d: moderation = %s, want %s", i+1, s, want)
		}
	}
	if n := e.count(`SELECT count(*) FROM moderation_log WHERE post_id = $1 AND stage = 'human' AND verdict = 'held' AND reason = '3 reports'`, p.ID); n != 1 {
		t.Errorf("human log rows = %d", n)
	}
	if code, _ := e.do("GET", "/api/v1/posts/"+p.ID, "", nil); code != http.StatusNotFound {
		t.Errorf("held post still public: %d", code)
	}
	// A held post cannot be reported further (not visible).
	if c := e.report(p.ID, "198.51.100.4", "again"); c != http.StatusNotFound {
		t.Errorf("report on held post: %d", c)
	}
}

func TestSameReporterThreeTimesIsOneReport(t *testing.T) {
	e := newEnv(t)
	p, _ := e.create(validPost())
	for i := 0; i < 3; i++ {
		if c := e.report(p.ID, "198.51.100.9", fmt.Sprintf("spam %d", i)); c != http.StatusAccepted {
			t.Fatal(c)
		}
	}
	if n := e.count(`SELECT count(*) FROM reports WHERE post_id = $1`, p.ID); n != 1 {
		t.Errorf("reports = %d, want 1", n)
	}
	if s := e.modState(p.ID); s != "pending" {
		t.Errorf("moderation = %s", s)
	}
	// Only a hash is stored, never the address.
	var h []byte
	e.pool.QueryRow(context.Background(), `SELECT reporter_hash FROM reports WHERE post_id = $1`, p.ID).Scan(&h)
	if len(h) != 32 || strings.Contains(string(h), "198.51.100.9") {
		t.Errorf("reporter_hash = %x", h)
	}
}

func TestReportOutsideWindowOrHandledDoesNotCount(t *testing.T) {
	e := newEnv(t)
	p, _ := e.create(validPost())
	e.report(p.ID, "198.51.100.1", "spam")
	e.report(p.ID, "198.51.100.2", "spam")
	e.pool.Exec(context.Background(), `UPDATE reports SET created_at = now() - interval '25 hours' WHERE post_id = $1`, p.ID)
	e.report(p.ID, "198.51.100.3", "spam")
	if s := e.modState(p.ID); s != "pending" {
		t.Errorf("old reports counted: %s", s)
	}
}

func TestReportValidationAndRateLimit(t *testing.T) {
	e := newEnv(t)
	p, _ := e.create(validPost())
	if c := e.report(p.ID, "198.51.100.1", "  "); c != http.StatusUnprocessableEntity {
		t.Errorf("blank reason: %d", c)
	}
	if c := e.report(p.ID, "198.51.100.1", strings.Repeat("x", 501)); c != http.StatusUnprocessableEntity {
		t.Errorf("long reason: %d", c)
	}
	if c := e.report("00000000-0000-4000-8000-000000000000", "198.51.100.1", "spam"); c != http.StatusNotFound {
		t.Errorf("unknown post: %d", c)
	}
	for i := 0; i < 10; i++ {
		if c := e.report(p.ID, "198.51.100.50", "spam"); c != http.StatusAccepted {
			t.Fatalf("report %d: %d", i, c)
		}
	}
	if c := e.report(p.ID, "198.51.100.50", "spam"); c != http.StatusTooManyRequests {
		t.Errorf("11th report: %d", c)
	}
	if c := e.report(p.ID, "198.51.100.51", "spam"); c != http.StatusAccepted {
		t.Errorf("other client: %d", c)
	}
}

func (e *env) setMod(id, state string) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE posts SET moderation = $2, moderation_attempts = 3, moderation_next_at = now() + interval '1 hour' WHERE id = $1`, id, state); err != nil {
		e.t.Fatal(err)
	}
}

func TestEditedTextOrPhotosGoBackToPending(t *testing.T) {
	e := newEnv(t)
	code, a := e.upload(jpegBytes(t))
	if code != 201 {
		t.Fatal(code)
	}
	code, b := e.upload(jpegBytes(t))
	if code != 201 {
		t.Fatal(code)
	}
	p, _ := e.create(validPost(a.ID))
	patch := func(body map[string]any) {
		t.Helper()
		if c, _ := e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, body); c != 200 {
			t.Fatalf("patch: %d", c)
		}
	}
	for _, tc := range []struct {
		name  string
		body  map[string]any
		state string
	}{
		{"same description", map[string]any{"description": "Siva macka"}, "approved"},
		{"chip-free edit of chipped only", map[string]any{"chipped": "no"}, "approved"},
		{"new description", map[string]any{"description": "Siva macka sa belom šapom"}, "pending"},
		{"new contact", map[string]any{"contact": "063 555 1212"}, "pending"},
		{"same contact", map[string]any{"contact": "063 555 1212"}, "approved"},
		{"new photos", map[string]any{"photo_ids": []string{b.ID}}, "pending"},
		{"same photos", map[string]any{"photo_ids": []string{b.ID}}, "approved"},
	} {
		e.setMod(p.ID, "approved")
		patch(tc.body)
		if s := e.modState(p.ID); s != tc.state {
			t.Errorf("%s: moderation = %s, want %s", tc.name, s, tc.state)
		}
		if tc.state == "pending" {
			var attempts int
			var next *string
			e.pool.QueryRow(context.Background(), `SELECT moderation_attempts, moderation_next_at::text FROM posts WHERE id = $1`, p.ID).Scan(&attempts, &next)
			if attempts != 0 || next != nil {
				t.Errorf("%s: retry state not reset (%d, %v)", tc.name, attempts, next)
			}
		}
	}
	// A held or rejected post stays that way when its owner edits it: a human decides.
	for _, s := range []string{"held", "rejected"} {
		e.setMod(p.ID, s)
		patch(map[string]any{"description": "Drugi opis " + s})
		if got := e.modState(p.ID); got != s {
			t.Errorf("%s post became %s after an edit", s, got)
		}
	}
}
