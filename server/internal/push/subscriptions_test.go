package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fakeSubStore struct {
	rows     map[string]Subscription
	lastSeen map[string]time.Time
	now      func() time.Time
	err      error
}

func newFakeSubStore(now func() time.Time) *fakeSubStore {
	return &fakeSubStore{rows: map[string]Subscription{}, lastSeen: map[string]time.Time{}, now: now}
}

func (f *fakeSubStore) Upsert(_ context.Context, s Subscription) error {
	if f.err != nil {
		return f.err
	}
	f.rows[s.Endpoint] = s
	f.lastSeen[s.Endpoint] = f.now()
	return nil
}

func (f *fakeSubStore) Delete(_ context.Context, ep string) error {
	delete(f.rows, ep)
	delete(f.lastSeen, ep)
	return nil
}

func (f *fakeSubStore) DeleteStale(_ context.Context, cutoff time.Time) (int64, error) {
	var n int64
	for ep, ts := range f.lastSeen {
		if ts.Before(cutoff) {
			delete(f.rows, ep)
			delete(f.lastSeen, ep)
			n++
		}
	}
	return n, nil
}

func goodBody(t *testing.T) map[string]any {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return map[string]any{
		"transport": "webpush",
		"endpoint":  "https://fcm.googleapis.com/send/abc123secret",
		"p256dh":    base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()),
		"auth":      base64.RawURLEncoding.EncodeToString(auth),
		"cells":     []string{"srywce"},
		"lang":      "en",
	}
}

type alertsEnv struct {
	a     *Alerts
	store *fakeSubStore
	mux   *http.ServeMux
	logs  *bytes.Buffer
	now   time.Time
}

func newAlertsEnv(t *testing.T) *alertsEnv {
	t.Helper()
	e := &alertsEnv{logs: &bytes.Buffer{}, now: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)}
	e.store = newFakeSubStore(func() time.Time { return e.now })
	e.a = NewAlerts(e.store, nil, slog.New(slog.NewJSONHandler(e.logs, nil)))
	e.a.now = func() time.Time { return e.now }
	e.mux = http.NewServeMux()
	MountAlerts(e.mux, "PUBKEY", e.a)
	return e
}

func (e *alertsEnv) do(method string, body any, remote string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/alerts/subscriptions", bytes.NewReader(b))
	if remote != "" {
		r.RemoteAddr = remote
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, r)
	return rec
}

func TestSubscribeValidationTable(t *testing.T) {
	e := newAlertsEnv(t)
	other, _ := ecdh.P256().GenerateKey(rand.Reader)
	cases := []struct {
		name string
		mut  func(m map[string]any)
		ok   bool
	}{
		{"valid", func(m map[string]any) {}, true},
		{"valid no lang", func(m map[string]any) { delete(m, "lang") }, true},
		{"valid species", func(m map[string]any) { m["species_filter"] = []string{"dog", "cat"} }, true},
		{"valid padded key", func(m map[string]any) {
			m["p256dh"] = base64.URLEncoding.EncodeToString(other.PublicKey().Bytes())
		}, true},
		{"fcm", func(m map[string]any) { m["transport"] = "fcm" }, false},
		{"no transport", func(m map[string]any) { delete(m, "transport") }, false},
		{"http endpoint", func(m map[string]any) { m["endpoint"] = "http://fcm.googleapis.com/x" }, false},
		{"empty endpoint", func(m map[string]any) { m["endpoint"] = "" }, false},
		{"endpoint too long", func(m map[string]any) { m["endpoint"] = "https://fcm.googleapis.com/" + strings.Repeat("a", 2048) }, false},
		{"endpoint 2048 ok", func(m map[string]any) {
			m["endpoint"] = "https://fcm.googleapis.com/" + strings.Repeat("a", 2048-len("https://fcm.googleapis.com/"))
		}, true},
		{"loopback ip", func(m map[string]any) { m["endpoint"] = "https://127.0.0.1/x" }, false},
		{"private ip", func(m map[string]any) { m["endpoint"] = "https://10.1.2.3/x" }, false},
		{"v6 loopback", func(m map[string]any) { m["endpoint"] = "https://[::1]/x" }, false},
		{"link local", func(m map[string]any) { m["endpoint"] = "https://169.254.169.254/latest" }, false},
		{"localhost", func(m map[string]any) { m["endpoint"] = "https://localhost/x" }, false},
		{"single label", func(m map[string]any) { m["endpoint"] = "https://intranet/x" }, false},
		{"internal suffix", func(m map[string]any) { m["endpoint"] = "https://svc.internal/x" }, false},
		{"userinfo", func(m map[string]any) { m["endpoint"] = "https://user:pw@fcm.googleapis.com/x" }, false},
		{"odd port", func(m map[string]any) { m["endpoint"] = "https://fcm.googleapis.com:8443/x" }, false},
		{"public ip literal", func(m map[string]any) { m["endpoint"] = "https://8.8.8.8/x" }, false},
		{"unlisted host", func(m map[string]any) { m["endpoint"] = "https://push.example.com/x" }, false},
		{"lookalike suffix", func(m map[string]any) { m["endpoint"] = "https://fcm.googleapis.com.evil.tld/x" }, false},
		{"lookalike prefix", func(m map[string]any) { m["endpoint"] = "https://evilfcm.googleapis.com/x" }, false},
		{"userinfo trick", func(m map[string]any) { m["endpoint"] = "https://fcm.googleapis.com@evil.tld/x" }, false},
		{"firefox", func(m map[string]any) { m["endpoint"] = "https://updates.push.services.mozilla.com/wpush/v2/x" }, true},
		{"windows", func(m map[string]any) { m["endpoint"] = "https://db5p.notify.windows.com/x" }, true},
		{"safari", func(m map[string]any) { m["endpoint"] = "https://web.push.apple.com/x" }, true},
		{"p256dh short", func(m map[string]any) { m["p256dh"] = base64.RawURLEncoding.EncodeToString([]byte{4, 1, 2}) }, false},
		{"p256dh not on curve", func(m map[string]any) {
			b := make([]byte, 65)
			b[0] = 4
			m["p256dh"] = base64.RawURLEncoding.EncodeToString(b)
		}, false},
		{"p256dh garbage", func(m map[string]any) { m["p256dh"] = "!!!" }, false},
		{"p256dh missing", func(m map[string]any) { delete(m, "p256dh") }, false},
		{"auth 15 bytes", func(m map[string]any) { m["auth"] = base64.RawURLEncoding.EncodeToString(make([]byte, 15)) }, false},
		{"auth 17 bytes", func(m map[string]any) { m["auth"] = base64.RawURLEncoding.EncodeToString(make([]byte, 17)) }, false},
		{"auth missing", func(m map[string]any) { delete(m, "auth") }, false},
		{"no cells", func(m map[string]any) { m["cells"] = []string{} }, false},
		{"two cells", func(m map[string]any) { m["cells"] = []string{"srywce", "srywcd"} }, false},
		{"precision 5", func(m map[string]any) { m["cells"] = []string{"srywc"} }, false},
		{"precision 7", func(m map[string]any) { m["cells"] = []string{"srywcek"} }, false},
		{"bad cell char a", func(m map[string]any) { m["cells"] = []string{"srywcа"} }, false},
		{"bad cell char i", func(m map[string]any) { m["cells"] = []string{"srywci"} }, false},
		{"upper cell", func(m map[string]any) { m["cells"] = []string{"SRYWCE"} }, false},
		{"Nis cell", func(m map[string]any) { m["cells"] = []string{"srxw6q"} }, true},
		{"Vienna cell", func(m map[string]any) { m["cells"] = []string{"u2edhw"} }, false},
		{"Paris cell", func(m map[string]any) { m["cells"] = []string{"u09tvk"} }, false},
		{"Tokyo cell", func(m map[string]any) { m["cells"] = []string{"xn76fx"} }, false},
		{"areas ok", func(m map[string]any) { delete(m, "cells"); m["areas"] = areas(a("srywce", 2000), a("srywcg", 10000)) }, true},
		{"areas five", func(m map[string]any) {
			delete(m, "cells")
			m["areas"] = areas(a("srywce", 2000), a("srywcg", 5000), a("srywcd", 5000), a("srywcf", 2000), a("srywc9", 10000))
		}, true},
		{"areas six", func(m map[string]any) {
			delete(m, "cells")
			m["areas"] = areas(a("srywce", 2000), a("srywcg", 5000), a("srywcd", 5000), a("srywcf", 2000), a("srywc9", 10000), a("srywc8", 2000))
		}, false},
		{"areas empty and no cells", func(m map[string]any) { delete(m, "cells"); m["areas"] = []any{} }, false},
		{"areas and cells together", func(m map[string]any) { m["areas"] = areas(a("srywce", 2000)) }, false},
		{"radius 400", func(m map[string]any) { delete(m, "cells"); m["areas"] = areas(a("srywce", 400)) }, false},
		{"radius 3000", func(m map[string]any) { delete(m, "cells"); m["areas"] = areas(a("srywce", 3000)) }, false},
		{"radius 0", func(m map[string]any) { delete(m, "cells"); m["areas"] = areas(a("srywce", 0)) }, false},
		{"area outside Serbia", func(m map[string]any) { delete(m, "cells"); m["areas"] = areas(a("u2edhw", 2000)) }, false},
		{"area bad cell", func(m map[string]any) { delete(m, "cells"); m["areas"] = areas(a("srywc", 2000)) }, false},
		{"bad lang", func(m map[string]any) { m["lang"] = "de" }, false},
		{"bad species", func(m map[string]any) { m["species_filter"] = []string{"bird"} }, false},
	}
	for i, c := range cases {
		m := goodBody(t)
		c.mut(m)
		// Spread over addresses so the rate limit never interferes.
		rec := e.do("POST", m, fmt.Sprintf("198.51.100.%d:1234", i+1))
		want := 400
		if c.ok {
			want = 204
		}
		if rec.Code != want {
			t.Errorf("%s: got %d want %d (%s)", c.name, rec.Code, want, rec.Body)
		}
		if !c.ok {
			if ep, _ := m["endpoint"].(string); ep != "" && strings.Contains(rec.Body.String(), ep) {
				t.Errorf("%s: 400 body echoes endpoint", c.name)
			}
		}
	}
}

func TestSubscribeBadJSONAndOversize(t *testing.T) {
	e := newAlertsEnv(t)
	r := httptest.NewRequest("POST", "/alerts/subscriptions", strings.NewReader("{nope"))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, r)
	if rec.Code != 400 {
		t.Errorf("bad json: %d", rec.Code)
	}
	r = httptest.NewRequest("POST", "/alerts/subscriptions", strings.NewReader(`{"endpoint":"`+strings.Repeat("a", 20000)+`"}`))
	rec = httptest.NewRecorder()
	e.mux.ServeHTTP(rec, r)
	if rec.Code != 413 {
		t.Errorf("oversize: %d", rec.Code)
	}
}

func TestSubscribeUpsertAndDelete(t *testing.T) {
	e := newAlertsEnv(t)
	m := goodBody(t)
	if rec := e.do("POST", m, ""); rec.Code != 204 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	ep := m["endpoint"].(string)
	if got := e.store.rows[ep]; !got.Legacy || len(got.Areas) != 1 || got.Areas[0] != (Area{"srywce", 2000}) || got.Lang != "en" || got.SpeciesFilter != nil {
		t.Errorf("stored %+v", got)
	}
	m["cells"] = []string{"srywcg"}
	m["lang"] = "sr-Cyrl"
	m["species_filter"] = []string{"cat", "cat"}
	e.now = e.now.Add(time.Hour)
	if rec := e.do("POST", m, ""); rec.Code != 204 {
		t.Fatalf("update: %d", rec.Code)
	}
	got := e.store.rows[ep]
	if len(e.store.rows) != 1 || len(got.Areas) != 1 || got.Areas[0].Cell != "srywcg" || got.Lang != "sr-Cyrl" || len(got.SpeciesFilter) != 1 || got.SpeciesFilter[0] != "cat" {
		t.Errorf("after update %+v (%d rows)", got, len(e.store.rows))
	}
	if !e.store.lastSeen[ep].Equal(e.now) {
		t.Error("last_seen not refreshed")
	}
	if rec := e.do("DELETE", map[string]string{"endpoint": ep}, ""); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if len(e.store.rows) != 0 {
		t.Error("row not deleted")
	}
	// Deleting an unknown endpoint is still 204 (idempotent).
	if rec := e.do("DELETE", map[string]string{"endpoint": ep}, ""); rec.Code != 204 {
		t.Errorf("repeat delete: %d", rec.Code)
	}
	if rec := e.do("DELETE", map[string]string{"endpoint": ""}, ""); rec.Code != 400 {
		t.Errorf("empty delete: %d", rec.Code)
	}
}

func TestSubscribeRateLimit(t *testing.T) {
	e := newAlertsEnv(t)
	for i := 0; i < 20; i++ {
		if rec := e.do("POST", goodBody(t), "192.0.2.50:1"); rec.Code != 204 {
			t.Fatalf("request %d: %d", i, rec.Code)
		}
	}
	if rec := e.do("POST", goodBody(t), "192.0.2.50:2"); rec.Code != 429 {
		t.Errorf("21st: %d", rec.Code)
	}
	if rec := e.do("POST", goodBody(t), "192.0.2.51:2"); rec.Code != 204 {
		t.Errorf("other ip: %d", rec.Code)
	}
	e.now = e.now.Add(61 * time.Minute)
	if rec := e.do("POST", goodBody(t), "192.0.2.50:3"); rec.Code != 204 {
		t.Errorf("after window: %d", rec.Code)
	}
	// The address itself is not kept anywhere in the limiter.
	for k := range e.a.limiter.hits {
		if strings.Contains(k, "192.0.2") {
			t.Error("limiter key contains the IP")
		}
	}
}

func TestUnsubscribeRateLimit(t *testing.T) {
	e := newAlertsEnv(t)
	body := map[string]string{"endpoint": "https://fcm.googleapis.com/x"}
	for i := 0; i < 20; i++ {
		if rec := e.do("DELETE", body, "192.0.2.60:1"); rec.Code != 204 {
			t.Fatalf("request %d: %d", i, rec.Code)
		}
	}
	if rec := e.do("DELETE", body, "192.0.2.60:2"); rec.Code != 429 {
		t.Errorf("21st: %d", rec.Code)
	}
	if rec := e.do("DELETE", body, "192.0.2.61:2"); rec.Code != 204 {
		t.Errorf("other ip: %d", rec.Code)
	}
	for k := range e.a.delLimiter.hits {
		if strings.Contains(k, "192.0.2") {
			t.Error("limiter key contains the IP")
		}
	}
}

func TestLimiterFullTableDoesNotLockOut(t *testing.T) {
	l := newRegLimiter(regsPerIPPerHour)
	now := time.Now()
	for i := 0; i < maxLimiterKeys; i++ {
		l.hits["k"+strconv.Itoa(i)] = []time.Time{now.Add(time.Duration(i) * time.Millisecond)}
	}
	if !l.allow("new", now.Add(time.Minute)) {
		t.Fatal("new client refused while table is full of live entries")
	}
	if _, ok := l.hits["k0"]; ok {
		t.Error("oldest entry was not evicted")
	}
	if len(l.hits) > maxLimiterKeys {
		t.Errorf("table grew to %d", len(l.hits))
	}
}

func TestRateLimitForwardedFor(t *testing.T) {
	e := newAlertsEnv(t)
	send := func(xff string) int {
		b, _ := json.Marshal(goodBody(t))
		r := httptest.NewRequest("POST", "/alerts/subscriptions", bytes.NewReader(b))
		r.RemoteAddr = "127.0.0.1:9"
		r.Header.Set("X-Forwarded-For", xff)
		rec := httptest.NewRecorder()
		e.mux.ServeHTTP(rec, r)
		return rec.Code
	}
	for i := 0; i < 20; i++ {
		send("198.51.100.7")
	}
	if c := send("198.51.100.7"); c != 429 {
		t.Errorf("same client behind proxy: %d", c)
	}
	if c := send("198.51.100.8"); c != 204 {
		t.Errorf("different client behind proxy: %d", c)
	}
}

func TestAlertsFlagOff(t *testing.T) {
	mux := http.NewServeMux()
	MountAlerts(mux, "PUBKEY", nil)
	for _, m := range []string{"POST", "DELETE"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(m, "/alerts/subscriptions", strings.NewReader("{}")))
		if rec.Code != 404 && rec.Code != 405 {
			t.Errorf("%s with flag off: %d", m, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/push/vapid-key", nil))
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 200 || got["alerts_opt_in"] != false || got["public_key"] != "PUBKEY" {
		t.Errorf("vapid-key flag off: %d %s", rec.Code, rec.Body)
	}
}

func TestVapidKeyReportsOptIn(t *testing.T) {
	e := newAlertsEnv(t)
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/push/vapid-key", nil))
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 200 || got["alerts_opt_in"] != true || got["public_key"] != "PUBKEY" {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestSubscribeStoreErrorAndLogs(t *testing.T) {
	e := newAlertsEnv(t)
	e.store.err = context.DeadlineExceeded
	m := goodBody(t)
	if rec := e.do("POST", m, ""); rec.Code != 500 {
		t.Fatalf("store error: %d", rec.Code)
	}
	for _, s := range []string{m["endpoint"].(string), "abc123secret", m["p256dh"].(string), m["auth"].(string), "srywce"} {
		if strings.Contains(e.logs.String(), s) {
			t.Errorf("log contains %q", s)
		}
	}
}

func TestSweepDeletesStaleWithFakeClock(t *testing.T) {
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	st := newFakeSubStore(func() time.Time { return now })
	st.rows["old"], st.lastSeen["old"] = Subscription{Endpoint: "old"}, now.Add(-61*24*time.Hour)
	st.rows["edge"], st.lastSeen["edge"] = Subscription{Endpoint: "edge"}, now.Add(-60*24*time.Hour+time.Minute)
	st.rows["new"], st.lastSeen["new"] = Subscription{Endpoint: "new"}, now.Add(-time.Hour)
	sw := &Sweeper{Store: st, Log: slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), Now: func() time.Time { return now }}
	n, err := sw.Once(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if _, ok := st.rows["old"]; ok || len(st.rows) != 2 {
		t.Errorf("rows %v", st.rows)
	}
	now = now.Add(2 * 24 * time.Hour) // clock moves: "edge" is now stale
	if n, _ := sw.Once(context.Background()); n != 1 {
		t.Errorf("second sweep n=%d", n)
	}
	if _, ok := st.rows["edge"]; ok {
		t.Error("edge not swept")
	}
}
