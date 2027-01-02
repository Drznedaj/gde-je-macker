// Package admin is the owner's review API (story 050): the queue of held posts and
// held private messages, and the approve/reject decisions.
//
// Two locks protect it. Caddy checks a password (basic_auth) in front, and the
// handlers here require an X-Admin-Token header whose SHA-256 matches ADMIN_TOKEN_HASH.
//
// Privacy rules for this package: logs carry only the action, the post or
// message id and the verdict (never post text, notes, tokens or client
// addresses). The queue never includes the contact field, the chip hash, the
// manage-token hash or coordinates.
package admin

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

const (
	// TokenHeader carries the admin token.
	TokenHeader = "X-Admin-Token"

	reqPerMinute = 30
	// Photo loads have their own, higher bucket (a queue of 20 posts with 10 photos each is
	// 200 loads). They still need the token, and wrong tokens still count toward the lockout.
	mediaPerMinute = 600
	failsToBlock   = 5
	failWindow     = 15 * time.Minute
	blockFor       = 15 * time.Minute
	reqWindow      = time.Minute

	maxKeys     = 10000
	maxBodySize = 4 << 10
	maxNote     = 500

	// Same policy as the app (deploy/Caddyfile); the admin API only returns JSON and images.
	csp = "default-src 'none'; img-src 'self' blob:; frame-ancestors 'none'; base-uri 'none'"
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ParseTokenHash reads ADMIN_TOKEN_HASH: the hex SHA-256 (64 characters) of the admin token.
func ParseTokenHash(s string) ([sha256.Size]byte, error) {
	var out [sha256.Size]byte
	s = strings.TrimSpace(s)
	b, err := hex.DecodeString(s)
	if err != nil || len(s) != 2*sha256.Size || len(b) != sha256.Size {
		return out, errors.New("ADMIN_TOKEN_HASH must be 64 hex characters (the SHA-256 of the admin token)")
	}
	if empty := sha256.Sum256(nil); subtle.ConstantTimeCompare(b, empty[:]) == 1 {
		return out, errors.New("ADMIN_TOKEN_HASH is the hash of an empty token; make a real token")
	}
	copy(out[:], b)
	return out, nil
}

// RejectWeakTokenHash refuses the hash of an obvious token. Strength cannot be
// checked from a hash, so this only catches the lazy choices; docs/deploy.md
// documents `openssl rand -hex 24` as the one way to make the token.
func RejectWeakTokenHash(h [sha256.Size]byte) error {
	for _, weak := range []string{"", "admin", "password", "token", "changeme"} {
		sum := sha256.Sum256([]byte(weak))
		if subtle.ConstantTimeCompare(h[:], sum[:]) == 1 {
			return errors.New("ADMIN_TOKEN_HASH is the hash of an obvious token; make one with `openssl rand -hex 24`")
		}
	}
	return nil
}

// Handler serves the admin routes.
type Handler struct {
	pool    *pgxpool.Pool
	files   storage.Store
	log     *slog.Logger
	hash    [sha256.Size]byte
	trusted []netip.Prefix
	now     func() time.Time
	lim     *limiter
	notify  func(postID string)
}

// SetOwnerNotifier sets the function that sends the post owner the "new message"
// push when a held message is approved. Nil (the default) sends nothing.
func (h *Handler) SetOwnerNotifier(f func(postID string)) { h.notify = f }

// New creates the handler. tokenHash is the SHA-256 of the admin token.
func New(pool *pgxpool.Pool, files storage.Store, log *slog.Logger, tokenHash [sha256.Size]byte) *Handler {
	return &Handler{pool: pool, files: files, log: log, hash: tokenHash, now: time.Now,
		trusted: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")},
		lim:     newLimiter()}
}

// SetTrustedProxies sets the proxies whose X-Forwarded-For header is believed.
func (h *Handler) SetTrustedProxies(p []netip.Prefix) { h.trusted = p }

// Mount registers the admin routes on the /api/v1 mux.
func (h *Handler) Mount(v1 *http.ServeMux) {
	v1.Handle("GET /admin/queue", h.guard(false, h.queue))
	v1.Handle("GET /admin/stats", h.guard(false, h.stats))
	v1.Handle("GET /admin/stats.csv", h.guard(false, h.statsCSV))
	v1.Handle("GET /admin/media/{file}", h.guard(true, h.media))
	v1.Handle("GET /admin/posts/{id}", h.guard(false, h.getPost))
	v1.Handle("DELETE /admin/posts/{id}", h.guard(false, h.deletePost))
	v1.Handle("POST /admin/posts/{id}/decision", h.guard(false, h.decidePost))
	v1.Handle("POST /admin/messages/{id}/decision", h.guard(false, h.decideMessage))
}

// ---- access control ----

// limiter keeps salted hashes of client addresses in memory only (never the address).
type limiter struct {
	mu      sync.Mutex
	salt    [16]byte
	reqs    map[string][]time.Time
	fails   map[string][]time.Time
	blocked map[string]time.Time
}

func newLimiter() *limiter {
	l := &limiter{reqs: map[string][]time.Time{}, fails: map[string][]time.Time{}, blocked: map[string]time.Time{}}
	_, _ = rand.Read(l.salt[:])
	return l
}

func within(ts []time.Time, cutoff time.Time) []time.Time {
	i := 0
	for i < len(ts) && !ts[i].After(cutoff) {
		i++
	}
	return ts[i:]
}

func (l *limiter) prune(now time.Time) {
	for k, ts := range l.reqs {
		if ts = within(ts, now.Add(-reqWindow)); len(ts) == 0 {
			delete(l.reqs, k)
		} else {
			l.reqs[k] = ts
		}
	}
	for k, ts := range l.fails {
		if ts = within(ts, now.Add(-failWindow)); len(ts) == 0 {
			delete(l.fails, k)
		} else {
			l.fails[k] = ts
		}
	}
	for k, until := range l.blocked {
		if !until.After(now) {
			delete(l.blocked, k)
		}
	}
}

// admit records a request and returns how long the client must wait (0 = go on).
func (l *limiter) admit(key string, now time.Time, media bool) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if until, ok := l.blocked[key]; ok {
		if d := until.Sub(now); d > 0 {
			return d
		}
		delete(l.blocked, key)
	}
	rkey, limit := key, reqPerMinute
	if media {
		rkey, limit = key+"|media", mediaPerMinute
	}
	if _, ok := l.reqs[rkey]; !ok && len(l.reqs) >= maxKeys {
		l.prune(now)
		if len(l.reqs) >= maxKeys {
			return reqWindow // fail closed rather than evict real clients
		}
	}
	ts := within(l.reqs[rkey], now.Add(-reqWindow))
	if len(ts) >= limit {
		l.reqs[rkey] = ts
		return reqWindow
	}
	l.reqs[rkey] = append(ts, now)
	return 0
}

// evictOldestBlock drops the block that ends soonest (the oldest one).
func (l *limiter) evictOldestBlock() {
	var oldest string
	var at time.Time
	first := true
	for k, until := range l.blocked {
		if first || until.Before(at) {
			oldest, at, first = k, until, false
		}
	}
	if !first {
		delete(l.blocked, oldest)
	}
}

// fail records a wrong token and reports whether the client is now blocked.
func (l *limiter) fail(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.fails[key]; !ok && len(l.fails) >= maxKeys {
		l.prune(now)
	}
	ts := append(within(l.fails[key], now.Add(-failWindow)), now)
	l.fails[key] = ts
	if len(ts) >= failsToBlock {
		if _, ok := l.blocked[key]; !ok && len(l.blocked) >= maxKeys {
			l.prune(now)
			if len(l.blocked) >= maxKeys {
				l.evictOldestBlock() // never let a new offender through unblocked
			}
		}
		l.blocked[key] = now.Add(blockFor)
		delete(l.fails, key)
		return true
	}
	return false
}

func (l *limiter) ok(key string) {
	l.mu.Lock()
	delete(l.fails, key)
	l.mu.Unlock()
}

func (h *Handler) clientKey(r *http.Request) string {
	sum := sha256.Sum256(append(h.lim.salt[:], clientAddr(r, h.trusted)...))
	return hex.EncodeToString(sum[:8])
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	a = a.Unmap()
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// clientAddr is the peer, or, when the peer is a trusted proxy, the rightmost
// X-Forwarded-For hop that is not itself trusted. IPv6 clients are grouped by /64.
func clientAddr(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr := host
	if peer, err := netip.ParseAddr(host); err == nil && isTrusted(peer, trusted) {
		hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		for i := len(hops) - 1; i >= 0; i-- {
			a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
			if err != nil {
				break
			}
			if !isTrusted(a, trusted) {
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

// guard adds the response headers, the rate limits and the token check.
func (h *Handler) guard(media bool, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Robots-Tag", "noindex, nofollow")
		hd.Set("Cache-Control", "no-store")
		hd.Set("Content-Security-Policy", csp)
		hd.Set("X-Content-Type-Options", "nosniff")

		key, now := h.clientKey(r), h.now()
		if wait := h.lim.admit(key, now, media); wait > 0 {
			hd.Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			h.log.Warn("admin request limited")
			writeErr(w, http.StatusTooManyRequests, "rate_limited")
			return
		}
		tok := r.Header.Get(TokenHeader)
		if tok == "" {
			// No token at all is not a guess: refuse it without counting toward the lockout.
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		sum := sha256.Sum256([]byte(tok))
		if subtle.ConstantTimeCompare(sum[:], h.hash[:]) != 1 {
			blocked := h.lim.fail(key, now)
			h.log.Warn("admin auth failed", "action", "auth", "blocked", blocked)
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		h.lim.ok(key)
		next(w, r)
	})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func (h *Handler) internal(w http.ResponseWriter, action string, err error) {
	h.log.Error("admin action failed", "action", action, "reason", httpapi.SafeErr(err))
	writeErr(w, http.StatusInternalServerError, "internal_error")
}
