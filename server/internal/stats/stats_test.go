package stats

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	ua   = "Mozilla/5.0 (Linux; Android 14) Secret-UA-Marker/1.0 Mobile Safari/537.36"
	addr = "203.0.113.77"
)

type fakeStore struct {
	mu      sync.Mutex
	rows    []Row
	restart []string
	fail    bool
	refuse  string // event name the fake "database" refuses
}

func (f *fakeStore) Save(_ context.Context, rows []Row, restart []string) ([]Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return nil, errors.New("db down: host=" + addr)
	}
	var skipped []Row
	for _, r := range rows {
		if f.refuse != "" && r.Event == f.refuse {
			skipped = append(skipped, r)
			continue
		}
		f.rows = append(f.rows, r)
	}
	f.restart = append(f.restart, restart...)
	return skipped, nil
}

func (f *fakeStore) total(day, event, dim string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, r := range f.rows {
		if r.Day == day && r.Event == event && r.Dim == dim {
			n += r.N
		}
	}
	return n
}

type rig struct {
	c    *Collector
	st   *fakeStore
	logs *bytes.Buffer
	now  time.Time
	mux  *http.ServeMux
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{st: &fakeStore{}, logs: &bytes.Buffer{}, mux: http.NewServeMux()}
	r.c = New(r.st, slog.New(slog.NewTextHandler(r.logs, nil)))
	r.now = time.Date(2026, 12, 30, 10, 0, 0, 0, r.c.loc)
	r.c.now = func() time.Time { return r.now }
	r.c.Mount(r.mux)
	return r
}

func (r *rig) post(body string, mod ...func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/stats", strings.NewReader(body))
	req.RemoteAddr = addr + ":5555"
	req.Header.Set("User-Agent", ua)
	for _, m := range mod {
		m(req)
	}
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, req)
	return w
}

func TestFixedListOnly(t *testing.T) {
	r := newRig(t)
	good := []string{
		`{"events":[{"e":"page_open"}]}`,
		`{"events":[{"e":"device","d":"phone"},{"e":"lang","d":"sr-Latn"},{"e":"source","d":"google"}]}`,
		`{"events":[{"e":"city_picked","d":"novi-sad"},{"e":"post_started","d":"lost"},{"e":"alert_on"}]}`,
	}
	for _, b := range good {
		if w := r.post(b); w.Code != 204 {
			t.Errorf("%s: %d", b, w.Code)
		}
	}
	bad := []string{
		``, `{}`, `[]`, `not json`, `{"events":[]}`,
		`{"events":[{"e":"unknown"}]}`,
		`{"events":[{"e":"page_open","d":"x"}]}`,
		`{"events":[{"e":"device","d":"tablet"}]}`,
		`{"events":[{"e":"source","d":"https://evil.example/path?q=1"}]}`,
		`{"events":[{"e":"post_started"}]}`,
		`{"events":[{"e":"post_started","d":"stray"}]}`,
		`{"events":[{"e":"city_picked","d":"Novi Sad"}]}`,
		`{"events":[{"e":"city_picked","d":""}]}`,
		`{"events":[{"e":"visitors"}]}`,
		`{"events":[{"e":"page_open"},{"e":"nope"}]}`,
		`{"events":[{"e":"page_open"}],"x":1}` + strings.Repeat(" ", 3000),
	}
	for _, b := range bad {
		r.c.rl = map[[8]byte][]time.Time{} // the rate limit has its own test
		w := r.post(b)
		if w.Code != 400 && w.Code != 413 {
			t.Errorf("%q: %d, want 400 or 413", b, w.Code)
		}
	}
	// A refused batch counts nothing, not even its valid part.
	r.c.Flush(context.Background())
	if r.st.total("2026-12-30", "page_open", "") != 1 || r.st.total("2026-12-30", "nope", "") != 0 {
		t.Errorf("rows: %+v", r.st.rows)
	}
	big := `{"events":[` + strings.Repeat(`{"e":"page_open"},`, maxBatch) + `{"e":"page_open"}]}`
	if w := r.post(big); w.Code != 400 {
		t.Errorf("batch of %d: %d", maxBatch+1, w.Code)
	}
	if w := r.post(`{"events":[{"e":"page_open"}]}`, func(q *http.Request) { q.Method = "GET" }); w.Code != 405 {
		t.Errorf("GET: %d", w.Code)
	}
}

func TestEveryEventIsAccepted(t *testing.T) {
	r := newRig(t)
	for name, dims := range events {
		switch {
		case dims == nil:
			if w := r.post(fmt.Sprintf(`{"events":[{"e":%q}]}`, name)); w.Code != 204 {
				t.Errorf("%s: %d", name, w.Code)
			}
		case dims[0] == "*city":
		default:
			for _, d := range dims {
				if w := r.post(fmt.Sprintf(`{"events":[{"e":%q,"d":%q}]}`, name, d)); w.Code != 204 {
					t.Errorf("%s/%s: %d", name, d, w.Code)
				}
			}
		}
		r.c.rl = map[[8]byte][]time.Time{} // not what this test is about
	}
}

func TestCountsAndUniqueVisitors(t *testing.T) {
	r := newRig(t)
	other := func(q *http.Request) { q.RemoteAddr = "198.51.100.9:1" }
	r.post(`{"events":[{"e":"page_open"},{"e":"device","d":"phone"}]}`)
	r.post(`{"events":[{"e":"page_open"}]}`)         // same visitor again
	r.post(`{"events":[{"e":"page_open"}]}`, other) // a second visitor
	r.c.Flush(context.Background())
	if n := r.st.total("2026-12-30", "page_open", ""); n != 3 {
		t.Errorf("page opens %d", n)
	}
	if n := r.st.total("2026-12-30", "visitors", ""); n != 2 {
		t.Errorf("visitors %d", n)
	}
	if n := r.st.total("2026-12-30", "device", "phone"); n != 1 {
		t.Errorf("device %d", n)
	}
	// A flush adds only the new visitors, so repeated flushes do not double count.
	r.post(`{"events":[{"e":"page_open"}]}`, func(q *http.Request) { q.RemoteAddr = "198.51.100.10:1" })
	r.c.Flush(context.Background())
	r.c.Flush(context.Background())
	if n := r.st.total("2026-12-30", "visitors", ""); n != 3 {
		t.Errorf("visitors after second flush %d", n)
	}
}

func TestIPv6IsGroupedBy64(t *testing.T) {
	r := newRig(t)
	a := func(q *http.Request) { q.RemoteAddr = "[2001:db8:1:2:aaaa::1]:1" }
	b := func(q *http.Request) { q.RemoteAddr = "[2001:db8:1:2:bbbb::9]:1" }
	r.post(`{"events":[{"e":"page_open"}]}`, a)
	r.post(`{"events":[{"e":"page_open"}]}`, b)
	r.c.Flush(context.Background())
	if n := r.st.total("2026-12-30", "visitors", ""); n != 1 {
		t.Errorf("same /64 counted %d visitors", n)
	}
}

func TestDayChangeDropsKeyAndSet(t *testing.T) {
	r := newRig(t)
	r.now = time.Date(2026, 12, 30, 23, 59, 0, 0, r.c.loc)
	r.post(`{"events":[{"e":"page_open"}]}`)
	oldKey := r.c.hkey
	if len(r.c.seen) != 1 {
		t.Fatal("set empty")
	}
	r.now = time.Date(2026, 12, 31, 0, 1, 0, 0, r.c.loc) // after Belgrade midnight
	r.post(`{"events":[{"e":"page_open"}]}`)
	if r.c.hkey == oldKey {
		t.Error("key not replaced at midnight")
	}
	if len(r.c.seen) != 1 {
		t.Errorf("set has %d entries, want 1 (the same person counts again the next day)", len(r.c.seen))
	}
	r.c.Flush(context.Background())
	if r.st.total("2026-12-30", "visitors", "") != 1 || r.st.total("2026-12-31", "visitors", "") != 1 {
		t.Errorf("rows: %+v", r.st.rows)
	}
	if r.st.total("2026-12-30", "page_open", "") != 1 || r.st.total("2026-12-31", "page_open", "") != 1 {
		t.Errorf("rows: %+v", r.st.rows)
	}
	// Midnight is Belgrade midnight, not UTC: 23:30 UTC on 30 Dec is already 31 Dec in Belgrade.
	r2 := newRig(t)
	r2.now = time.Date(2026, 12, 30, 23, 30, 0, 0, time.UTC)
	r2.post(`{"events":[{"e":"page_open"}]}`)
	r2.c.Flush(context.Background())
	if r2.st.total("2026-12-31", "page_open", "") != 1 {
		t.Errorf("rows: %+v", r2.st.rows)
	}
}

func TestNoQuietDayChangeWithoutTraffic(t *testing.T) {
	r := newRig(t)
	r.post(`{"events":[{"e":"page_open"}]}`)
	r.now = r.now.AddDate(0, 0, 2)
	r.c.Flush(context.Background()) // flush alone rotates and saves the old day
	if r.st.total("2026-12-30", "visitors", "") != 1 || len(r.c.seen) != 0 {
		t.Errorf("rows %+v, set %d", r.st.rows, len(r.c.seen))
	}
}

func TestRestartDayMark(t *testing.T) {
	r := newRig(t)
	r.post(`{"events":[{"e":"page_open"}]}`)
	r.c.Flush(context.Background())
	r.post(`{"events":[{"e":"page_open"}]}`, func(q *http.Request) { q.RemoteAddr = "198.51.100.9:1" })
	r.c.Flush(context.Background())
	if len(r.st.restart) != 1 { // asked once per process and day; the store marks it only if the day already had visitors
		t.Errorf("restart checks: %v", r.st.restart)
	}
}

func TestFlushFailureKeepsTotals(t *testing.T) {
	r := newRig(t)
	r.post(`{"events":[{"e":"page_open"}]}`)
	r.st.fail = true
	r.c.Flush(context.Background())
	r.st.fail = false
	r.c.Flush(context.Background())
	if r.st.total("2026-12-30", "page_open", "") != 1 || r.st.total("2026-12-30", "visitors", "") != 1 {
		t.Errorf("rows: %+v", r.st.rows)
	}
	if strings.Contains(r.logs.String(), addr) {
		t.Errorf("log leaked the address: %s", r.logs)
	}
}

func TestRateLimit(t *testing.T) {
	r := newRig(t)
	for i := 0; i < perMinute; i++ {
		if w := r.post(`{"events":[{"e":"post_opened"}]}`); w.Code != 204 {
			t.Fatalf("request %d: %d", i, w.Code)
		}
	}
	if w := r.post(`{"events":[{"e":"post_opened"}]}`); w.Code != 429 {
		t.Errorf("over the limit: %d", w.Code)
	}
	if w := r.post(`{"events":[{"e":"post_opened"}]}`, func(q *http.Request) { q.RemoteAddr = "198.51.100.9:1" }); w.Code != 204 {
		t.Errorf("another client: %d", w.Code)
	}
	r.now = r.now.Add(61 * time.Second)
	if w := r.post(`{"events":[{"e":"post_opened"}]}`); w.Code != 204 {
		t.Errorf("after the window: %d", w.Code)
	}
}

func TestBodyLimit(t *testing.T) {
	r := newRig(t)
	body := `{"events":[{"e":"page_open"}],"pad":"` + strings.Repeat("a", maxBody) + `"}`
	if w := r.post(body); w.Code != 413 {
		t.Errorf("big body: %d", w.Code)
	}
}

func TestOptOutAndBotsAreAnsweredButNotCounted(t *testing.T) {
	r := newRig(t)
	body := `{"events":[{"e":"page_open"}]}`
	cases := map[string]func(*http.Request){
		"gpc":       func(q *http.Request) { q.Header.Set("Sec-GPC", "1") },
		"dnt":       func(q *http.Request) { q.Header.Set("DNT", "1") },
		"googlebot": func(q *http.Request) { q.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Googlebot/2.1)") },
		"headless":  func(q *http.Request) { q.Header.Set("User-Agent", "Mozilla/5.0 HeadlessChrome/120") },
		"curl":      func(q *http.Request) { q.Header.Set("User-Agent", "curl/8.4.0") },
		"empty":     func(q *http.Request) { q.Header.Del("User-Agent") },
	}
	for name, m := range cases {
		r.c.rl = map[[8]byte][]time.Time{}
		if w := r.post(body, m); w.Code != 204 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	r.c.Flush(context.Background())
	if len(r.st.rows) != 0 {
		t.Errorf("counted: %+v", r.st.rows)
	}
	// Do Not Track "0" and a normal browser are counted.
	r.post(body, func(q *http.Request) { q.Header.Set("DNT", "0"); q.Header.Set("Sec-GPC", "0") })
	r.c.Flush(context.Background())
	if r.st.total("2026-12-30", "page_open", "") != 1 {
		t.Errorf("rows: %+v", r.st.rows)
	}
}

func TestNoAddressOrUserAgentInRowsOrLogs(t *testing.T) {
	r := newRig(t)
	r.post(`{"events":[{"e":"page_open"},{"e":"device","d":"phone"}]}`, func(q *http.Request) {
		q.Header.Set("X-Forwarded-For", addr)
		q.Header.Set("Referer", "https://www.example.org/secret?x=1")
	})
	r.post(`not json`)
	r.c.Flush(context.Background())
	r.st.fail = true
	r.post(`{"events":[{"e":"page_open"}]}`, func(q *http.Request) { q.RemoteAddr = "198.51.100.9:1" })
	r.c.Flush(context.Background())
	for _, row := range r.st.rows {
		s := fmt.Sprintf("%+v", row)
		for _, secret := range []string{addr, "198.51.100", "Secret-UA-Marker", "Mozilla", "example.org"} {
			if strings.Contains(s, secret) {
				t.Errorf("row %s contains %q", s, secret)
			}
		}
	}
	for _, secret := range []string{addr, "198.51.100", "Secret-UA-Marker", "Mozilla", "example.org"} {
		if strings.Contains(r.logs.String(), secret) {
			t.Errorf("log contains %q: %s", secret, r.logs)
		}
	}
	// The visitor id is not kept anywhere but the set; it is a 16-byte HMAC, not the input.
	for id := range r.c.seen {
		if strings.Contains(string(id[:]), addr) {
			t.Error("raw address in the set")
		}
	}
}

func TestTrustedProxyForwardedFor(t *testing.T) {
	r := newRig(t)
	fwd := func(ip string) func(*http.Request) {
		return func(q *http.Request) { q.RemoteAddr = "127.0.0.1:1"; q.Header.Set("X-Forwarded-For", ip) }
	}
	r.post(`{"events":[{"e":"page_open"}]}`, fwd("203.0.113.1"))
	r.post(`{"events":[{"e":"page_open"}]}`, fwd("203.0.113.2"))
	r.c.Flush(context.Background())
	if n := r.st.total("2026-12-30", "visitors", ""); n != 2 {
		t.Errorf("visitors %d", n)
	}
}

func TestCityCap(t *testing.T) {
	r := newRig(t)
	for i := 0; i < maxCities+10; i++ {
		r.c.rl = map[[8]byte][]time.Time{}
		r.post(fmt.Sprintf(`{"events":[{"e":"city_picked","d":"city-%d"}]}`, i))
	}
	if len(r.c.cities) != maxCities {
		t.Errorf("distinct cities %d", len(r.c.cities))
	}
}
