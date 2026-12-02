package posts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

const otherUUID = "00000000-0000-4000-8000-0000000000bb"

func (e *env) newPost() PostWithToken {
	e.t.Helper()
	p, code := e.create(validPost())
	if code != 201 {
		e.t.Fatalf("create post: %d", code)
	}
	return p
}

func (e *env) msg(postID, body string) int {
	e.t.Helper()
	c, _ := e.do("POST", "/api/v1/posts/"+postID+"/messages", "", map[string]string{"body": body})
	return c
}

func (e *env) messages(p PostWithToken) []Message {
	e.t.Helper()
	c, b := e.do("GET", "/api/v1/posts/"+p.ID+"/messages", p.ManageToken, nil)
	if c != 200 {
		e.t.Fatalf("list messages: %d", c)
	}
	var ms []Message
	if err := json.Unmarshal(b, &ms); err != nil {
		e.t.Fatal(err)
	}
	return ms
}

func count(e *env, table, postID string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM `+table+` WHERE post_id = $1`, postID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// ---- no database ----

func TestRateLimiter(t *testing.T) {
	l := newMsgLimits()
	l.perPost, l.perClient = 3, 2
	now := time.Now()
	if !l.allow("p1", "c1", now) || !l.allow("p1", "c1", now) {
		t.Fatal("first two must pass")
	}
	if l.allow("p1", "c1", now) {
		t.Error("per-client limit not enforced")
	}
	if !l.allow("p1", "c2", now) {
		t.Error("another client must still pass")
	}
	if l.allow("p1", "c3", now) {
		t.Error("per-post limit not enforced")
	}
	if !l.allow("p1", "c1", now.Add(l.window+time.Second)) {
		t.Error("limit must reset after the window")
	}
}

func TestClientAddrBehindTrustedProxy(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8")}
	req := func(remote string, xff ...string) *http.Request {
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = remote
		for _, v := range xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		return r
	}
	for name, c := range map[string]struct {
		r    *http.Request
		want string
	}{
		"no proxy":                  {req("203.0.113.5:1000"), "203.0.113.5"},
		"untrusted peer spoofs xff": {req("203.0.113.5:1000", "1.2.3.4"), "203.0.113.5"},
		"trusted proxy":             {req("127.0.0.1:1000", "198.51.100.7"), "198.51.100.7"},
		"rightmost untrusted":       {req("127.0.0.1:1000", "1.1.1.1, 198.51.100.7, 10.0.0.2"), "198.51.100.7"},
		"spoofed left entry":        {req("127.0.0.1:1000", "9.9.9.9", "198.51.100.7"), "198.51.100.7"},
		"malformed header":          {req("127.0.0.1:1000", "garbage"), "127.0.0.1"},
		"only trusted hops":         {req("127.0.0.1:1000", "10.0.0.9"), "127.0.0.1"},
		"ipv6 client":               {req("[::1]:1000", "2001:db8::1"), "2001:db8::1"},
	} {
		if got := clientAddr(c.r, append(trusted, netip.MustParsePrefix("::1/128"))); got != c.want {
			t.Errorf("%s: got %s want %s", name, got, c.want)
		}
	}
	l := newMsgLimits()
	a := l.clientKey(req("127.0.0.1:1", "198.51.100.7"), trusted)
	b := l.clientKey(req("127.0.0.1:2", "198.51.100.8"), trusted)
	if a == b || strings.Contains(a, "198.51") {
		t.Errorf("keys: %s %s", a, b)
	}
}

func TestValidWebPushEndpoint(t *testing.T) {
	for u, want := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc":    true,
		"https://updates.push.services.mozilla.com/": true,
		"http://push.example.com/x":                  false,
		"https://127.0.0.1/x":                        false,
		"https://[::1]/x":                            false,
		"https://10.0.0.5/x":                         false,
		"https://2130706433/x":                       false,
		"https://localhost/x":                        false,
		"https://intranet/x":                         false,
		"https://foo.localhost/x":                    false,
		"https://db.internal/x":                      false,
		"https://user:pw@push.example.com/x":         false,
		"https://0x7f.1/x":                           false,
	} {
		if got := validWebPushEndpoint(u); got != want {
			t.Errorf("%s: got %v want %v", u, got, want)
		}
	}
}

func TestCheckMessage(t *testing.T) {
	for body, want := range map[string]string{
		"Videla sam macu u parku, zovite 064 111 222": "pending",
		"kupite na http://spam.example/x":             "held",
		"www.spam.example":                            "held",
		"pogledaj spam.xyz":                           "held",
	} {
		if got := checkMessage(body); got != want {
			t.Errorf("%q: got %s want %s", body, got, want)
		}
	}
}

func TestPushPayloadHasNoMessageText(t *testing.T) {
	b := string(pushPayload("00000000-0000-4000-8000-000000000001"))
	if !strings.Contains(b, "Nova poruka o vašem oglasu") {
		t.Errorf("payload %s", b)
	}
}

// ---- integration ----

func TestMessagesFlow(t *testing.T) {
	e := newEnv(t)
	p, other := e.newPost(), e.newPost()

	// Public post, body only; limits give 422.
	if c := e.msg(p.ID, "  Videla sam vasu macu  "); c != 201 {
		t.Fatalf("post message: %d", c)
	}
	if c := e.msg(p.ID, "   "); c != 422 {
		t.Errorf("blank: %d", c)
	}
	if c := e.msg(p.ID, strings.Repeat("ž", 501)); c != 422 {
		t.Errorf("501 chars: %d", c)
	}
	if c := e.msg(p.ID, strings.Repeat("ž", 500)); c != 201 {
		t.Errorf("500 chars: %d", c)
	}
	if c, _ := e.do("POST", "/api/v1/posts/"+p.ID+"/messages", "", map[string]string{}); c != 422 {
		t.Errorf("missing body: %d", c)
	}

	// Wrong or missing token: 401 on every protected route.
	wrong := strings.Repeat("A", 43)
	for _, call := range []struct{ method, path string }{
		{"GET", "/messages"}, {"DELETE", "/messages/" + otherUUID}, {"POST", "/messages/" + otherUUID + "/report"}, {"PUT", "/owner-push"}, {"DELETE", "/owner-push"},
	} {
		for _, tok := range []string{"", wrong, other.ManageToken} {
			if c, _ := e.do(call.method, "/api/v1/posts/"+p.ID+call.path, tok, map[string]string{}); c != 401 {
				t.Errorf("%s %s token %.4q: %d", call.method, call.path, tok, c)
			}
		}
	}

	// Newest first; second read shows they were marked read.
	ms := e.messages(p)
	if len(ms) != 2 || ms[0].CreatedAt.Before(ms[1].CreatedAt) {
		t.Fatalf("order/len: %+v", ms)
	}
	if ms[1].Body != "Videla sam vasu macu" || ms[0].ReadAt != nil {
		t.Errorf("unexpected: %+v", ms)
	}
	for _, m := range e.messages(p) {
		if m.ReadAt == nil {
			t.Error("message not marked read")
		}
	}

	// Cross-post message id is 404, and the message survives.
	e.msg(other.ID, "za drugi oglas")
	om := e.messages(other)[0]
	if c, _ := e.do("DELETE", "/api/v1/posts/"+p.ID+"/messages/"+om.ID, p.ManageToken, nil); c != 404 {
		t.Errorf("cross-post delete: %d", c)
	}
	if len(e.messages(other)) != 1 {
		t.Error("cross-post delete removed the message")
	}
	if c, _ := e.do("DELETE", "/api/v1/posts/"+p.ID+"/messages/not-a-uuid", p.ManageToken, nil); c != 404 {
		t.Errorf("bad mid: %d", c)
	}
	if c, _ := e.do("DELETE", "/api/v1/posts/"+p.ID+"/messages/"+ms[0].ID, p.ManageToken, nil); c != 204 {
		t.Errorf("delete: %d", c)
	}
	if len(e.messages(p)) != 1 {
		t.Error("message not deleted")
	}
}

func TestMessageToUnavailablePosts404(t *testing.T) {
	e := newEnv(t)
	p := e.newPost()
	set := func(q string) {
		if _, err := e.pool.Exec(context.Background(), q, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	for name, q := range map[string]string{
		"held":     `UPDATE posts SET moderation = 'held' WHERE id = $1`,
		"rejected": `UPDATE posts SET moderation = 'rejected' WHERE id = $1`,
		"expired":  `UPDATE posts SET moderation = 'approved', status = 'expired' WHERE id = $1`,
		"removed":  `UPDATE posts SET status = 'removed' WHERE id = $1`,
		"reunited": `UPDATE posts SET status = 'reunited' WHERE id = $1`,
		"lapsed":   `UPDATE posts SET status = 'active', created_at = now() - interval '40 days', expires_at = now() - interval '1 day' WHERE id = $1`,
	} {
		set(q)
		e.h.limits = newMsgLimits()
		if c := e.msg(p.ID, "hej"); c != 404 {
			t.Errorf("%s: %d", name, c)
		}
	}
	if c := e.msg(otherUUID, "hej"); c != 404 {
		t.Errorf("unknown post: %d", c)
	}
	if c := e.msg("nope", "hej"); c != 404 {
		t.Errorf("bad id: %d", c)
	}
	if n := count(e, "post_messages", p.ID); n != 0 {
		t.Errorf("%d messages stored", n)
	}
}

func TestHeldMessagesStayHiddenFromOwner(t *testing.T) {
	e := newEnv(t)
	p := e.newPost()
	e.msg(p.ID, "ok poruka")
	if c := e.msg(p.ID, "kupi na http://spam.example"); c != 201 { // same response, no hint
		t.Fatalf("held message: %d", c)
	}
	if ms := e.messages(p); len(ms) != 1 || ms[0].Body != "ok poruka" {
		t.Fatalf("owner sees %+v", ms)
	}
	e.pool.Exec(context.Background(), `UPDATE post_messages SET moderation = 'approved' WHERE post_id = $1`, p.ID)
	if ms := e.messages(p); len(ms) != 2 {
		t.Fatalf("approved message hidden: %+v", ms)
	}
	// Owner view also works on a held post (token is enough).
	e.pool.Exec(context.Background(), `UPDATE posts SET moderation = 'held' WHERE id = $1`, p.ID)
	if c, _ := e.do("GET", "/api/v1/posts/"+p.ID+"/messages", p.ManageToken, nil); c != 200 {
		t.Errorf("owner list on held post: %d", c)
	}
}

func TestReportMessage(t *testing.T) {
	e := newEnv(t)
	p, other := e.newPost(), e.newPost()
	e.msg(p.ID, "prva")
	e.msg(p.ID, "druga")
	e.msg(other.ID, "tudja")
	om := e.messages(other)[0]
	ms := e.messages(p)
	base := "/api/v1/posts/" + p.ID + "/messages/"
	if c, _ := e.do("POST", base+om.ID+"/report", p.ManageToken, nil); c != 404 {
		t.Errorf("cross-post report: %d", c)
	}
	if c, _ := e.do("POST", base+"not-a-uuid/report", p.ManageToken, nil); c != 404 {
		t.Errorf("bad mid: %d", c)
	}
	if c, _ := e.do("POST", base+otherUUID+"/report", p.ManageToken, nil); c != 404 {
		t.Errorf("unknown mid: %d", c)
	}
	for i := 0; i < 2; i++ { // idempotent
		if c, _ := e.do("POST", base+ms[0].ID+"/report", p.ManageToken, nil); c != 204 {
			t.Fatalf("report #%d: %d", i, c)
		}
	}
	if got := e.messages(p); len(got) != 1 || got[0].ID != ms[1].ID {
		t.Fatalf("owner still sees reported message: %+v", got)
	}
	if len(e.messages(other)) != 1 {
		t.Error("other post affected")
	}
	var state string
	if err := e.pool.QueryRow(context.Background(), `SELECT moderation::text FROM post_messages WHERE id = $1`, ms[0].ID).Scan(&state); err != nil || state != "held" {
		t.Errorf("reported message state %q err %v", state, err)
	}
	if c, _ := e.do("DELETE", base+ms[0].ID, p.ManageToken, nil); c != 404 {
		t.Errorf("delete held message: %d", c)
	}
	if err := e.pool.QueryRow(context.Background(), `SELECT moderation::text FROM post_messages WHERE id = $1`, ms[0].ID).Scan(&state); err != nil || state != "held" {
		t.Errorf("held row lost after delete: %q err %v", state, err)
	}
}

func TestMessageRateLimit(t *testing.T) {
	e := newEnv(t)
	p, q := e.newPost(), e.newPost()
	e.h.limits.perClient, e.h.limits.perPost = 3, 100
	for i := 0; i < 3; i++ {
		if c := e.msg(p.ID, "hej"); c != 201 {
			t.Fatalf("message %d: %d", i, c)
		}
	}
	if c := e.msg(p.ID, "hej"); c != 429 {
		t.Errorf("per-client limit: %d", c)
	}
	if c := e.msg(q.ID, "hej"); c != 429 {
		t.Errorf("per-client limit spans posts: %d", c)
	}

	e.h.limits = newMsgLimits()
	e.h.limits.perPost, e.h.limits.perClient = 2, 100
	e.msg(p.ID, "a")
	e.msg(p.ID, "b")
	if c := e.msg(p.ID, "c"); c != 429 {
		t.Errorf("per-post limit: %d", c)
	}
	if c := e.msg(q.ID, "c"); c != 201 {
		t.Errorf("other post unaffected: %d", c)
	}
	if n := count(e, "post_messages", p.ID); n != 3+2 {
		t.Errorf("stored %d", n)
	}
}

func TestInvalidRequestsDoNotUseRateLimit(t *testing.T) {
	e := newEnv(t)
	p := e.newPost()
	e.h.limits.perClient, e.h.limits.perPost = 2, 2
	for i := 0; i < 5; i++ {
		if c := e.msg(p.ID, "  "); c != 422 {
			t.Fatalf("blank: %d", c)
		}
		if c := e.msg(otherUUID, "hej"); c != 404 {
			t.Fatalf("unknown post: %d", c)
		}
	}
	if c := e.msg(p.ID, "hej"); c != 201 {
		t.Errorf("valid message blocked by invalid ones: %d", c)
	}
}

func TestRateLimitUsesForwardedClient(t *testing.T) {
	e := newEnv(t)
	p := e.newPost()
	e.h.limits.perClient, e.h.limits.perPost = 1, 100
	send := func(xff string) int {
		b, _ := json.Marshal(map[string]string{"body": "hej"})
		req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/posts/"+p.ID+"/messages", bytes.NewReader(b))
		req.Header.Set("X-Forwarded-For", xff)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	// The test client connects from loopback, the default trusted proxy.
	if c := send("198.51.100.1"); c != 201 {
		t.Fatalf("first client: %d", c)
	}
	if c := send("198.51.100.2"); c != 201 {
		t.Errorf("second client shares the proxy's key: %d", c)
	}
	if c := send("198.51.100.1"); c != 429 {
		t.Errorf("same client again: %d", c)
	}
	// With no trusted proxies, X-Forwarded-For is ignored: everyone is loopback.
	e.h.limits = newMsgLimits()
	e.h.limits.perClient = 1
	e.h.SetTrustedProxies(nil)
	send("198.51.100.1")
	if c := send("198.51.100.2"); c != 429 {
		t.Errorf("spoofed header honoured without trusted proxy: %d", c)
	}
}

func TestCascadeOnDeleteAndRetentionSweep(t *testing.T) {
	e := newEnv(t)
	put := func(p PostWithToken) {
		c, _ := e.do("PUT", "/api/v1/posts/"+p.ID+"/owner-push", p.ManageToken,
			map[string]string{"transport": "fcm", "endpoint": "tok-" + p.ID})
		if c != 204 {
			t.Fatalf("put owner push: %d", c)
		}
	}
	del, sweep := e.newPost(), e.newPost()
	for _, p := range []PostWithToken{del, sweep} {
		e.msg(p.ID, "hej")
		put(p)
		if count(e, "post_messages", p.ID) != 1 || count(e, "post_owner_push", p.ID) != 1 {
			t.Fatal("setup failed")
		}
	}
	if c, _ := e.do("DELETE", "/api/v1/posts/"+del.ID, del.ManageToken, nil); c != 204 {
		t.Fatalf("delete post: %d", c)
	}
	e.pool.Exec(context.Background(), `UPDATE posts SET status = 'expired', created_at = now() - interval '60 days',
		expires_at = now() - interval '15 days' WHERE id = $1`, sweep.ID)
	if n, err := e.h.store.SweepRetention(context.Background()); err != nil || n < 1 {
		t.Fatalf("sweep: %d %v", n, err)
	}
	for _, p := range []PostWithToken{del, sweep} {
		if count(e, "post_messages", p.ID) != 0 || count(e, "post_owner_push", p.ID) != 0 {
			t.Errorf("rows left behind for %s", p.ID)
		}
	}

	// A recently expired post is kept.
	keep := e.newPost()
	e.msg(keep.ID, "hej")
	e.pool.Exec(context.Background(), `UPDATE posts SET status = 'expired', created_at = now() - interval '40 days',
		expires_at = now() - interval '2 days' WHERE id = $1`, keep.ID)
	e.h.store.SweepRetention(context.Background())
	if count(e, "post_messages", keep.ID) != 1 {
		t.Error("sweep removed a post inside the retention period")
	}
}

type fakePusher struct {
	mu       sync.Mutex
	payloads []string
	err      error
}

func (f *fakePusher) Send(_ context.Context, _ OwnerPush, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.payloads = append(f.payloads, string(payload))
	return f.err
}

func TestOwnerPush(t *testing.T) {
	e := newEnv(t)
	e.h.spawn = func(f func()) { f() }
	fp := &fakePusher{}
	e.h.SetPusher(fp)
	p := e.newPost()
	path := "/api/v1/posts/" + p.ID + "/owner-push"

	for name, body := range map[string]map[string]string{
		"bad transport":  {"transport": "sms", "endpoint": "x"},
		"no endpoint":    {"transport": "fcm"},
		"webpush no key": {"transport": "webpush", "endpoint": "https://push.example/x"},
		"webpush http":   {"transport": "webpush", "endpoint": "http://push.example/x", "p256dh": "a", "auth": "b"},
	} {
		if c, _ := e.do("PUT", path, p.ManageToken, body); c != 422 {
			t.Errorf("%s: %d", name, c)
		}
	}
	e.do("PUT", path, p.ManageToken, map[string]string{"transport": "fcm", "endpoint": "old"})
	e.do("PUT", path, p.ManageToken, map[string]string{"transport": "webpush", "endpoint": "https://push.example/x", "p256dh": "k", "auth": "a"})
	if n := count(e, "post_owner_push", p.ID); n != 1 {
		t.Fatalf("one endpoint per post, got %d", n)
	}

	const secret = "SECRET-MESSAGE-TEXT-77"
	e.msg(p.ID, secret)
	e.msg(p.ID, "http://spam.example held, no push")
	if len(fp.payloads) != 1 {
		t.Fatalf("pushes: %d (held messages must not notify)", len(fp.payloads))
	}
	if strings.Contains(fp.payloads[0], secret) || !strings.Contains(fp.payloads[0], "Nova poruka o vašem oglasu") {
		t.Errorf("payload: %s", fp.payloads[0])
	}

	// A transient failure keeps the endpoint.
	fp.err = errors.New("push service answered 503")
	e.msg(p.ID, "dva")
	if n := count(e, "post_owner_push", p.ID); n != 1 {
		t.Fatalf("endpoint deleted after a transient error")
	}
	// A gone endpoint is deleted; the message is still stored.
	fp.err = ErrPushGone
	e.msg(p.ID, "tri")
	if n := count(e, "post_owner_push", p.ID); n != 0 {
		t.Errorf("failed endpoint kept")
	}
	if len(e.messages(p)) != 3 {
		t.Error("message lost after push failure")
	}

	e.do("PUT", path, p.ManageToken, map[string]string{"transport": "fcm", "endpoint": "again"})
	if c, _ := e.do("DELETE", path, p.ManageToken, nil); c != 204 || count(e, "post_owner_push", p.ID) != 0 {
		t.Errorf("delete owner push: %d", c)
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func TestLogsNeverContainMessageBody(t *testing.T) {
	e := newEnv(t)
	buf := &syncBuf{}
	log := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h := New(e.pool, storage.NewDisk(e.dir), log)
	h.spawn = func(f func()) { f() }
	h.SetPusher(&fakePusher{err: errors.New("boom SECRET-LOG-BODY-91")})
	srv := httptest.NewServer(httpapi.NewRouter(e.pool, log, h.Mount))
	t.Cleanup(srv.Close)
	e.srv = srv

	p := e.newPost()
	e.do("PUT", "/api/v1/posts/"+p.ID+"/owner-push", p.ManageToken, map[string]string{"transport": "fcm", "endpoint": "tok"})
	const secret = "SECRET-LOG-BODY-91"
	for _, body := range []string{secret, "http://x.example " + secret, strings.Repeat(secret, 100)} {
		e.msg(p.ID, body)
	}
	e.msg(otherUUID, secret)
	e.do("GET", "/api/v1/posts/"+p.ID+"/messages", p.ManageToken, nil)

	logs := buf.String()
	if !strings.Contains(logs, "request") {
		t.Fatal("expected request logs")
	}
	if strings.Contains(logs, secret) || strings.Contains(logs, "127.0.0.1") || strings.Contains(strings.ToLower(logs), "user-agent") || strings.Contains(logs, p.ManageToken) {
		t.Errorf("logs leak message body, address, user agent or token:\n%s", logs)
	}
}

func TestOptionalContact(t *testing.T) {
	e := newEnv(t)
	body := validPost()
	delete(body, "contact")
	c, b := e.do("POST", "/api/v1/posts", "", body)
	var p PostWithToken
	json.Unmarshal(b, &p)
	if c != 201 {
		t.Fatalf("create without contact: %d %s", c, b)
	}
	e.t.Cleanup(func() { e.pool.Exec(context.Background(), `DELETE FROM posts WHERE id = $1`, p.ID) })
	if strings.Contains(string(b), `"contact"`) {
		t.Errorf("contact key present: %s", b)
	}
	_, b = e.do("GET", "/api/v1/posts/"+p.ID, "", nil)
	if strings.Contains(string(b), `"contact"`) {
		t.Errorf("contact key present on get: %s", b)
	}
	// Add, then clear again.
	if c, b := e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]string{"contact": "064 111 2222"}); c != 200 || !strings.Contains(string(b), "064 111 2222") {
		t.Fatalf("add contact: %d %s", c, b)
	}
	if c, b := e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]string{"contact": ""}); c != 200 || strings.Contains(string(b), `"contact"`) {
		t.Fatalf("clear contact: %d %s", c, b)
	}
}
