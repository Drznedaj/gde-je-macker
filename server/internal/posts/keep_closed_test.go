package posts

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// A reunited post accepts no new owner push endpoint and no edits; the owner
// view of a kept post works and shows only the minimal shape.
func TestReunitedPostsAreClosedToPushAndEdits(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	push := map[string]string{"transport": "fcm", "endpoint": "late-token"}

	plain, _ := e.fullPost(1, "Plain")
	kept, _ := e.fullPost(2, "Kept")
	e.reunite(plain, map[string]any{"keep": false})
	e.reunite(kept, map[string]any{"keep": true})
	for name, p := range map[string]PostWithToken{"reunited": plain, "kept": kept} {
		if c, _ := e.do("PUT", "/api/v1/posts/"+p.ID+"/owner-push", p.ManageToken, push); c != 409 {
			t.Errorf("%s: owner push registered: %d", name, c)
		}
		if c := e.msg(p.ID, "late"); c != 404 {
			t.Errorf("%s: message accepted: %d", name, c)
		}
		if _, _, err := e.h.store.AddMessage(ctx, p.ID, "late", "approved", nil); !errors.Is(err, errNotFound) {
			t.Errorf("%s: AddMessage after reunite: %v", name, err)
		}
		if n := e.count(`SELECT count(*) FROM post_messages WHERE post_id = $1`, p.ID); n != 0 {
			t.Errorf("%s: %d messages", name, n)
		}
		if n := e.count(`SELECT count(*) FROM post_owner_push WHERE post_id = $1`, p.ID); n != 0 {
			t.Errorf("%s: %d owner push rows", name, n)
		}
		if c, _ := e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]any{"contact": "064 111 2222"}); c < 400 {
			t.Errorf("%s: edit allowed: %d", name, c)
		}
	}
	if n := e.count(`SELECT count(*) FROM posts WHERE id = $1 AND contact IS NOT NULL`, plain.ID); n != 0 {
		t.Errorf("contact put back on a reunited post")
	}
	exp, _ := e.fullPost(1, "Exp")
	e.pool.Exec(ctx, `UPDATE posts SET status = 'expired' WHERE id = $1`, exp.ID)
	if c, _ := e.do("PUT", "/api/v1/posts/"+exp.ID+"/owner-push", exp.ManageToken, push); c != 409 {
		t.Errorf("expired: %d", c)
	}

	// Owner view of the kept post (store level: there is no owner GET route).
	got, err := e.h.store.Get(ctx, kept.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != kept.ID || got.Status != "reunited" || !got.Keep || got.Name != "Kept" || len(got.Photos) != 1 ||
		got.Point != nil || got.LastSeenAt != nil || got.Kind != "" || got.Species != "" || got.Contact != "" {
		t.Errorf("owner view of kept post: %+v", got)
	}
	b, _ := json.Marshal(got)
	var m map[string]any
	json.Unmarshal(b, &m)
	for _, k := range []string{"last_seen_point", "last_seen_at", "kind", "species", "sex", "contact", "radius_m"} {
		if _, ok := m[k]; ok {
			t.Errorf("kept owner view exposes %s", k)
		}
	}
}
