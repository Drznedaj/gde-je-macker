// Package stats counts site usage without tracking anyone (ADR 0010, story 078).
//
// Privacy rules for this package: only daily totals reach the database (day, event, one
// dimension, count). The unique-visitor set holds HMAC(random daily key, address + user agent)
// in memory only; the key and the set are dropped at midnight Europe/Belgrade and only the
// set's size is saved. Addresses and user agents are never stored or logged, and the same
// person cannot be recognised on another day.
package stats

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // the container has no zoneinfo; midnight must be Belgrade midnight
)

const (
	maxBody      = 2 << 10 // bytes
	maxBatch     = 20      // events per request
	maxVisitors  = 500000  // set size cap per day (about 16 MB); beyond it new visitors are not counted
	maxCities    = 300     // distinct city dimensions per day
	perMinute    = 30      // requests per client per minute
	maxClients   = 10000
	flushEvery   = time.Minute
	visitorsName = "visitors"
	// VisitorEvent is the event the client sends once per page load; it also counts the unique visitor.
	VisitorEvent = "page_open"
)

var kinds = []string{"lost", "found"}

// events is the fixed list: event name -> allowed dimensions. A nil slice means "no dimension".
// The city dimension is checked with cityRe (and capped) because the list of cities lives in the web app.
var events = map[string][]string{
	"page_open":   nil,
	"device":      {"phone", "desktop"},
	"lang":        {"sr-Latn", "sr-Cyrl", "en"},
	"source":      {"direct", "google", "instagram", "facebook", "tiktok", "viber", "other"},
	"post_opened": nil, "filter_used": nil, "post_shared": nil, "poster_opened": nil, "message_sent": nil,
	"city_picked": {"*city"},
	// Posting steps, lost and found separately.
	"post_started": kinds, "post_step2": kinds, "post_step3": kinds, "post_published": kinds, "post_failed": kinds,
	// Alerts.
	"alert_dialog_opened": nil, "alert_on": nil, "alert_off": nil, "alert_blocked": nil, "alert_unsupported": nil,
}

var cityRe = regexp.MustCompile(`^[a-z0-9-]{2,40}$`)

// Names returns the fixed event list (event -> allowed dimensions; "*city" means a city id).
func Names() map[string][]string { return events }

var botRe = regexp.MustCompile(`(?i)bot\b|bot/|crawl|spider|slurp|headless|lighthouse|preview|fetch|monitor|uptime|curl|wget|python|java/|go-http|okhttp|httpclient|facebookexternalhit|scrapy|phantom|selenium|puppeteer|playwright`)

// Row is one daily total.
type Row struct {
	Day   string // YYYY-MM-DD, Europe/Belgrade
	Event string
	Dim   string
	N     int64
}

// Store saves daily totals. Rows are added to what is already there.
type Store interface {
	// Save adds the rows. restartDays lists days to mark as "server restarted after counting visitors".
	// Rows the database refuses are skipped and returned (they must not block the rest); any other
	// error means nothing was saved.
	Save(ctx context.Context, rows []Row, restartDays []string) (skipped []Row, err error)
}

type key struct{ day, event, dim string }

// Collector buffers counts in memory and flushes them about once a minute.
type Collector struct {
	store Store
	log   *slog.Logger
	now   func() time.Time
	loc   *time.Location

	trusted []netip.Prefix

	mu       sync.Mutex
	day      string
	hkey     [32]byte // random, thrown away at midnight
	seen     map[[16]byte]struct{}
	flushed  int // set size already saved for the current day
	counts   map[key]int64
	cities   map[string]struct{} // distinct city dims today
	marked   map[string]bool     // days this process already checked for the restart mark
	rl       map[[8]byte][]time.Time
	rlSalt   [16]byte
	flushing sync.Mutex
}

// New creates the collector. store may be nil (counts are then only kept in memory).
func New(store Store, log *slog.Logger) *Collector {
	loc, err := time.LoadLocation("Europe/Belgrade")
	if err != nil {
		loc = time.UTC
	}
	c := &Collector{store: store, log: log, now: time.Now, loc: loc, counts: map[key]int64{}, marked: map[string]bool{},
		rl: map[[8]byte][]time.Time{}, trusted: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}}
	_, _ = rand.Read(c.rlSalt[:])
	return c
}

// SetTrustedProxies sets the proxies whose X-Forwarded-For header is believed.
func (c *Collector) SetTrustedProxies(p []netip.Prefix) { c.trusted = p }

// Mount registers POST /stats on the /api/v1 mux.
func (c *Collector) Mount(v1 *http.ServeMux) {
	v1.HandleFunc("POST /stats", c.handle)
}

// rotate starts a new day when the Belgrade date changed: the old day's visitor total is
// moved into the counts and the key and set are dropped. Caller holds c.mu.
func (c *Collector) rotate(now time.Time) {
	day := now.In(c.loc).Format("2006-01-02")
	if day == c.day && c.seen != nil {
		return
	}
	if c.seen != nil {
		if d := len(c.seen) - c.flushed; d > 0 {
			c.counts[key{c.day, visitorsName, ""}] += int64(d)
		}
	}
	c.day = day
	_, _ = rand.Read(c.hkey[:])
	c.seen = map[[16]byte]struct{}{}
	c.flushed = 0
	c.cities = map[string]struct{}{}
}

// event is one entry of the POST /stats body: e is the event name, d its dimension (or empty).
type event struct {
	E string `json:"e"`
	D string `json:"d"`
}

func validate(ev event) bool {
	dims, ok := events[ev.E]
	if !ok {
		return false
	}
	if dims == nil {
		return ev.D == ""
	}
	if dims[0] == "*city" {
		return cityRe.MatchString(ev.D)
	}
	for _, d := range dims {
		if d == ev.D {
			return true
		}
	}
	return false
}

func (c *Collector) handle(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	now := c.now()
	addr := clientAddr(r, c.trusted)
	if !c.allow(addr, now) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "", http.StatusTooManyRequests)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		http.Error(w, "", http.StatusRequestEntityTooLarge)
		return
	}
	var req struct {
		Events []event `json:"events"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.Events) == 0 || len(req.Events) > maxBatch {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	for _, ev := range req.Events {
		if !validate(ev) {
			http.Error(w, "", http.StatusBadRequest)
			return
		}
	}
	ua := r.UserAgent()
	// Opt-outs and bots are answered like everyone else but never counted.
	if r.Header.Get("Sec-GPC") == "1" || r.Header.Get("DNT") == "1" || ua == "" || botRe.MatchString(ua) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c.record(req.Events, addr, ua, now)
	w.WriteHeader(http.StatusNoContent)
}

// allow is a per-client fixed-window limit; clients are kept as salted hashes, in memory only.
func (c *Collector) allow(addr string, now time.Time) bool {
	sum := sha256.Sum256(append(c.rlSalt[:], addr...))
	var k [8]byte
	copy(k[:], sum[:8])
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.rl[k]; !ok && len(c.rl) >= maxClients {
		for kk, ts := range c.rl {
			if len(ts) == 0 || !ts[len(ts)-1].After(now.Add(-time.Minute)) {
				delete(c.rl, kk)
			}
		}
		if len(c.rl) >= maxClients {
			return false // fail closed
		}
	}
	ts := c.rl[k]
	i := 0
	for i < len(ts) && !ts[i].After(now.Add(-time.Minute)) {
		i++
	}
	ts = ts[i:]
	if len(ts) >= perMinute {
		c.rl[k] = ts
		return false
	}
	c.rl[k] = append(ts, now)
	return true
}

func (c *Collector) record(evs []event, addr, ua string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rotate(now)
	for _, ev := range evs {
		if ev.E == "city_picked" {
			if _, ok := c.cities[ev.D]; !ok {
				if len(c.cities) >= maxCities {
					continue
				}
				c.cities[ev.D] = struct{}{}
			}
		}
		c.counts[key{c.day, ev.E, ev.D}]++
		if ev.E == VisitorEvent {
			m := hmac.New(sha256.New, c.hkey[:])
			m.Write([]byte(addr))
			m.Write([]byte{0})
			m.Write([]byte(ua))
			var id [16]byte
			copy(id[:], m.Sum(nil))
			if _, ok := c.seen[id]; !ok && len(c.seen) < maxVisitors {
				c.seen[id] = struct{}{}
			}
		}
	}
}

// Run flushes every minute until ctx is done, then once more (the shutdown flush).
func (c *Collector) Run(ctx context.Context) {
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			c.Flush(sctx)
			cancel()
			return
		case <-t.C:
			c.Flush(ctx)
		}
	}
}

// Flush writes the buffered totals. On a database failure the totals are put back and tried
// again next time (a crash before that loses only statistics). Only counts are logged, never anything about a visitor.
func (c *Collector) Flush(ctx context.Context) {
	c.flushing.Lock()
	defer c.flushing.Unlock()
	c.mu.Lock()
	c.rotate(c.now())
	if d := len(c.seen) - c.flushed; d > 0 {
		c.counts[key{c.day, visitorsName, ""}] += int64(d)
		c.flushed = len(c.seen)
	}
	snap := c.counts
	c.counts = map[key]int64{}
	var restart []string
	for k := range snap {
		if k.event == visitorsName && !c.marked[k.day] {
			c.marked[k.day] = true
			restart = append(restart, k.day)
		}
	}
	c.mu.Unlock()
	if len(snap) == 0 || c.store == nil {
		return
	}
	rows := make([]Row, 0, len(snap))
	for k, n := range snap {
		rows = append(rows, Row{k.day, k.event, k.dim, n})
	}
	skipped, err := c.store.Save(ctx, rows, restart)
	if len(skipped) > 0 {
		// Event names come from the fixed list; nothing about a visitor is logged.
		names := map[string]struct{}{}
		for _, r := range skipped {
			names[r.Event] = struct{}{}
		}
		list := make([]string, 0, len(names))
		for n := range names {
			list = append(list, n)
		}
		sort.Strings(list)
		c.log.Warn("stats rows refused by the database and skipped", "rows", len(skipped), "events", strings.Join(list, ","))
	}
	if err != nil {
		c.log.Warn("stats flush failed", "rows", len(rows), "reason", safeErr(err))
		c.mu.Lock()
		for k, n := range snap {
			c.counts[k] += n
		}
		for _, d := range restart {
			delete(c.marked, d)
		}
		c.mu.Unlock()
	}
}

// safeErr is the error text without anything that could carry data (the type name only).
func safeErr(err error) string {
	if err == context.DeadlineExceeded || err == context.Canceled {
		return err.Error()
	}
	return "database error"
}

// clientAddr is the peer, or, when the peer is a trusted proxy, the rightmost
// X-Forwarded-For hop that is not itself trusted. IPv6 clients are grouped by /64.
func clientAddr(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr := host
	isTrusted := func(a netip.Addr) bool {
		a = a.Unmap()
		for _, p := range trusted {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	if peer, err := netip.ParseAddr(host); err == nil && isTrusted(peer) {
		hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		for i := len(hops) - 1; i >= 0; i-- {
			a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
			if err != nil {
				break
			}
			if !isTrusted(a) {
				addr = a.Unmap().String()
				break
			}
		}
	}
	if a, err := netip.ParseAddr(addr); err == nil {
		if a = a.Unmap(); a.Is6() {
			return netip.PrefixFrom(a, 64).Masked().String()
		}
		return a.String()
	}
	return addr
}
