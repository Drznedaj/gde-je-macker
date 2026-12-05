package push

// Alerts web opt-in: devices register one precision-6 geohash cell (never
// coordinates) plus their Web Push endpoint. The endpoint, keys and client
// address are never logged; the limiter keeps a salted hash of the address in
// memory only.

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// SubscriptionMaxAge is how long a subscription may go without a refresh.
	SubscriptionMaxAge = 60 * 24 * time.Hour

	maxEndpointLen = 2048
	maxSubBody     = 8 << 10
	cellLen        = 6
	geohashBase32  = "0123456789bcdefghjkmnpqrstuvwxyz"

	regsPerIPPerHour = 20
	// regsPerNet48PerHour: the per-IPv6-/48 bucket is 4x the per-client limit.
	regsPerNet48PerHour = 4 * regsPerIPPerHour
	regWindow           = time.Hour
	maxLimiterKeys      = 10000

	// MaxPerCell caps the subscriptions in one geohash cell. Registration beyond
	// it answers 429; existing rows are never evicted.
	MaxPerCell = 2000
)

// ErrCellFull is returned by SubStore.Upsert when the cell is at MaxPerCell.
var ErrCellFull = errors.New("push: cell is full")

// Subscription is a validated registration.
type Subscription struct {
	Endpoint      string
	P256dh        string
	Auth          string
	Cell          string
	Lang          string
	SpeciesFilter []string // nil = all species
}

// SubStore persists subscriptions.
type SubStore interface {
	Upsert(ctx context.Context, s Subscription) error
	Delete(ctx context.Context, endpoint string) error
	// DeleteStale removes rows whose last_seen is before cutoff and returns the count.
	DeleteStale(ctx context.Context, cutoff time.Time) (int64, error)
}

// Execer is the part of pgxpool.Pool the store needs.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Begin(ctx context.Context) (pgx.Tx, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

type pgSubStore struct{ db Execer }

// NewSubStore returns the Postgres-backed store.
func NewSubStore(db Execer) SubStore { return pgSubStore{db} }

// Upsert stores the subscription. A subscription that is not yet in the cell is
// refused with ErrCellFull once the cell holds MaxPerCell rows; existing rows
// are never evicted, and one that is already in the cell may always refresh.
// The count and the insert run in one transaction under an advisory lock on the
// cell, so parallel registrations cannot overshoot the cap (story 062).
func (p pgSubStore) Upsert(ctx context.Context, s Subscription) error {
	tx, err := p.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Each statement of a READ COMMITTED transaction takes a fresh snapshot, so the
	// count below sees every registration that committed while we waited for the lock.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('alert-cell:' || $1::text, 0))`, s.Cell); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO push_subscriptions (transport, endpoint, p256dh, auth, cells, lang, species_filter)
SELECT 'webpush', $1::text, $2::text, $3::text, ARRAY[$4::text], $5::text, $6::text[]::species[]
WHERE EXISTS (SELECT 1 FROM push_subscriptions WHERE endpoint = $1::text AND cells @> ARRAY[$4::text])
   OR (SELECT count(*) FROM push_subscriptions WHERE cells @> ARRAY[$4::text]) < $7::int
ON CONFLICT (endpoint) DO UPDATE SET
  p256dh = EXCLUDED.p256dh, auth = EXCLUDED.auth, cells = EXCLUDED.cells,
  lang = EXCLUDED.lang, species_filter = EXCLUDED.species_filter, last_seen = now()`,
		s.Endpoint, s.P256dh, s.Auth, s.Cell, s.Lang, s.SpeciesFilter, MaxPerCell)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCellFull
	}
	return tx.Commit(ctx)
}

// SweepDisallowedSubscriptions deletes alert subscriptions whose endpoint is not
// allowed by allow, and returns how many were removed. endpointPrefix limits the
// scan ("" = every row; tests pass their own prefix). It reads each endpoint
// once and never logs one.
func SweepDisallowedSubscriptions(ctx context.Context, db Execer, allow func(string) bool, endpointPrefix string) (int64, error) {
	rows, err := db.Query(ctx, `SELECT id, endpoint FROM push_subscriptions WHERE transport = 'webpush' AND starts_with(endpoint, $1)`, endpointPrefix)
	if err != nil {
		return 0, err
	}
	var bad []string
	for rows.Next() {
		var id, ep string
		if err := rows.Scan(&id, &ep); err != nil {
			rows.Close()
			return 0, err
		}
		if !allow(ep) {
			bad = append(bad, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(bad) == 0 {
		return 0, nil
	}
	tag, err := db.Exec(ctx, `DELETE FROM push_subscriptions WHERE id = ANY($1::uuid[])`, bad)
	return tag.RowsAffected(), err
}

func (p pgSubStore) Delete(ctx context.Context, endpoint string) error {
	_, err := p.db.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1`, endpoint)
	return err
}

func (p pgSubStore) DeleteStale(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := p.db.Exec(ctx, `DELETE FROM push_subscriptions WHERE last_seen < $1`, cutoff)
	return tag.RowsAffected(), err
}

// ---- validation ----

type subRequest struct {
	Transport     string   `json:"transport"`
	Endpoint      string   `json:"endpoint"`
	P256dh        string   `json:"p256dh"`
	Auth          string   `json:"auth"`
	Cells         []string `json:"cells"`
	Lang          string   `json:"lang"`
	SpeciesFilter []string `json:"species_filter"`
}

// ValidEndpoint reports whether a client-supplied endpoint is acceptable:
// https on port 443, no credentials, a DNS name (or a public IP literal), at
// most 2048 chars. Connections are additionally guarded at dial time by the
// sender, which refuses non-public addresses.
func ValidEndpoint(ep string) bool {
	if ep == "" || len(ep) > maxEndpointLen {
		return false
	}
	u, err := url.Parse(ep)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	if p := u.Port(); p != "" && p != "443" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return false
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return publicAddr(a)
	}
	if !strings.Contains(host, ".") {
		return false
	}
	for _, sfx := range []string{".localhost", ".local", ".internal", ".lan", ".home", ".corp", ".intranet"} {
		if strings.HasSuffix(host, sfx) {
			return false
		}
	}
	return true
}

// Rough bounding box of Serbia (same box the posts API uses).
const (
	serbiaMinLat, serbiaMaxLat = 42.2, 46.2
	serbiaMinLon, serbiaMaxLon = 18.8, 23.1
)

// validCell accepts a lowercase precision-6 geohash whose box intersects Serbia.
func validCell(c string) bool {
	if len(c) != cellLen {
		return false
	}
	lat0, lat1, lon0, lon1 := -90.0, 90.0, -180.0, 180.0
	even := true // bits alternate lon, lat
	for i := 0; i < len(c); i++ {
		idx := strings.IndexByte(geohashBase32, c[i])
		if idx < 0 {
			return false
		}
		for b := 4; b >= 0; b-- {
			bit := (idx>>b)&1 == 1
			if even {
				if mid := (lon0 + lon1) / 2; bit {
					lon0 = mid
				} else {
					lon1 = mid
				}
			} else {
				if mid := (lat0 + lat1) / 2; bit {
					lat0 = mid
				} else {
					lat1 = mid
				}
			}
			even = !even
		}
	}
	return lat1 >= serbiaMinLat && lat0 <= serbiaMaxLat && lon1 >= serbiaMinLon && lon0 <= serbiaMaxLon
}

// validate returns the clean subscription, or false. It never reports which
// value was wrong in a way that echoes input.
func (r subRequest) validate() (Subscription, bool) {
	var s Subscription
	if r.Transport != "webpush" || !AllowedEndpoint(r.Endpoint) {
		return s, false
	}
	pk, err := decodeB64(r.P256dh)
	if err != nil || len(pk) != 65 {
		return s, false
	}
	if _, err := ecdh.P256().NewPublicKey(pk); err != nil {
		return s, false
	}
	au, err := decodeB64(r.Auth)
	if err != nil || len(au) != 16 {
		return s, false
	}
	if len(r.Cells) != 1 || !validCell(r.Cells[0]) {
		return s, false
	}
	lang := r.Lang
	if lang == "" {
		lang = "sr-Latn"
	}
	if lang != "sr-Latn" && lang != "sr-Cyrl" && lang != "en" {
		return s, false
	}
	var species []string
	seen := map[string]bool{}
	for _, v := range r.SpeciesFilter {
		if v != "dog" && v != "cat" {
			return s, false
		}
		if !seen[v] {
			seen[v] = true
			species = append(species, v)
		}
	}
	return Subscription{
		Endpoint: r.Endpoint,
		// Stored as canonical unpadded base64url.
		P256dh: base64.RawURLEncoding.EncodeToString(pk), Auth: base64.RawURLEncoding.EncodeToString(au),
		Cell: r.Cells[0], Lang: lang, SpeciesFilter: species,
	}, true
}

// ---- rate limit ----

type regLimiter struct {
	mu    sync.Mutex
	salt  [16]byte
	limit int // hits per window per key
	hits  map[string][]time.Time
}

func newRegLimiter(limit int) *regLimiter {
	l := &regLimiter{hits: map[string][]time.Time{}, limit: limit}
	_, _ = rand.Read(l.salt[:])
	return l
}

func (l *regLimiter) key(addr string) string { return l.keyBits(addr, 64) }

// key48 buckets an IPv6 address by its /48 (an ISP site); "" for IPv4.
func (l *regLimiter) key48(addr string) string {
	if a, err := netip.ParseAddr(addr); err != nil || a.Unmap().Is4() {
		return ""
	}
	return l.keyBits(addr, 48)
}

func (l *regLimiter) keyBits(addr string, v6bits int) string {
	if a, err := netip.ParseAddr(addr); err == nil {
		a = a.Unmap()
		if a.Is6() {
			addr = netip.PrefixFrom(a, v6bits).Masked().String() // one subscriber usually owns a /64
		} else {
			addr = a.String()
		}
	}
	sum := sha256.Sum256(append(l.salt[:], addr...))
	return hex.EncodeToString(sum[:8])
}

func (l *regLimiter) prune(cutoff time.Time) {
	for k, ts := range l.hits {
		if ts = recentHits(ts, cutoff); len(ts) == 0 {
			delete(l.hits, k)
		} else {
			l.hits[k] = ts
		}
	}
}

// evictOldest drops the key whose latest hit is oldest, so a full table never
// locks out new clients.
func (l *regLimiter) evictOldest() {
	var oldest string
	var at time.Time
	first := true
	for k, ts := range l.hits {
		last := ts[len(ts)-1]
		if first || last.Before(at) {
			oldest, at, first = k, last, false
		}
	}
	if !first {
		delete(l.hits, oldest)
	}
}

func recentHits(ts []time.Time, cutoff time.Time) []time.Time {
	i := 0
	for i < len(ts) && !ts[i].After(cutoff) {
		i++
	}
	return ts[i:]
}

func (l *regLimiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-regWindow)
	if _, ok := l.hits[key]; !ok && len(l.hits) >= maxLimiterKeys {
		l.prune(cutoff)
		if len(l.hits) >= maxLimiterKeys {
			l.evictOldest()
		}
	}
	ts := recentHits(l.hits[key], cutoff)
	if len(ts) >= l.limit {
		l.hits[key] = ts
		return false
	}
	l.hits[key] = append(ts, now)
	return true
}

// ---- trusted proxies ----

var loopback = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}

func trustedAddr(a netip.Addr, trusted []netip.Prefix) bool {
	a = a.Unmap()
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// clientAddr is the peer, or when the peer is a trusted proxy the rightmost
// X-Forwarded-For hop that is not itself trusted.
func clientAddr(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || !trustedAddr(peer, trusted) {
		return host
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return host
		}
		if !trustedAddr(a, trusted) {
			return a.Unmap().String()
		}
	}
	return host
}

// ---- handlers ----

// Alerts serves POST/DELETE /alerts/subscriptions.
type Alerts struct {
	store   SubStore
	log     *slog.Logger
	limiter *regLimiter
	// net48Limiter is the per-IPv6-/48 bucket for registration (4x the client limit).
	net48Limiter *regLimiter
	// delLimiter is a separate per-address bucket for DELETE.
	delLimiter *regLimiter
	trusted    []netip.Prefix
	now        func() time.Time
}

// NewAlerts builds the handler. trusted may be nil (loopback only).
func NewAlerts(store SubStore, trusted []netip.Prefix, log *slog.Logger) *Alerts {
	if trusted == nil {
		trusted = loopback
	}
	return &Alerts{store: store, log: log, limiter: newRegLimiter(regsPerIPPerHour), net48Limiter: newRegLimiter(regsPerNet48PerHour),
		delLimiter: newRegLimiter(regsPerIPPerHour), trusted: trusted, now: time.Now}
}

// Mount registers the routes. Without it (flag off) the paths answer 404.
func (a *Alerts) Mount(v1 *http.ServeMux) {
	v1.HandleFunc("POST /alerts/subscriptions", a.register)
	v1.HandleFunc("DELETE /alerts/subscriptions", a.unregister)
}

// MountAlerts registers the VAPID key route (with the opt-in flag) and, when
// alerts is non-nil, the subscription routes.
func MountAlerts(v1 *http.ServeMux, publicKey string, alerts *Alerts) {
	mountKey(v1, publicKey, alerts != nil)
	if alerts != nil {
		alerts.Mount(v1)
	}
}

func writeCode(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func readBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSubBody)).Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeCode(w, http.StatusRequestEntityTooLarge, "too_large")
		} else {
			writeCode(w, http.StatusBadRequest, "invalid_json")
		}
		return false
	}
	return true
}

func (a *Alerts) register(w http.ResponseWriter, r *http.Request) {
	var in subRequest
	if !readBody(w, r, &in) {
		return
	}
	sub, ok := in.validate()
	if !ok {
		writeCode(w, http.StatusBadRequest, "invalid_subscription")
		return
	}
	addr := clientAddr(r, a.trusted)
	if !a.limiter.allow(a.limiter.key(addr), a.now()) {
		writeCode(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if k := a.net48Limiter.key48(addr); k != "" && !a.net48Limiter.allow(k, a.now()) {
		writeCode(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if err := a.store.Upsert(r.Context(), sub); err != nil {
		if errors.Is(err, ErrCellFull) {
			writeCode(w, http.StatusTooManyRequests, "cell_full")
			return
		}
		a.log.Error("alert subscription save failed", "reason", httpapi.SafeErr(err))
		writeCode(w, http.StatusInternalServerError, "internal_error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Alerts) unregister(w http.ResponseWriter, r *http.Request) {
	if !a.delLimiter.allow(a.delLimiter.key(clientAddr(r, a.trusted)), a.now()) {
		writeCode(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var in struct {
		Endpoint string `json:"endpoint"`
	}
	if !readBody(w, r, &in) {
		return
	}
	if in.Endpoint == "" || len(in.Endpoint) > maxEndpointLen {
		writeCode(w, http.StatusBadRequest, "invalid_subscription")
		return
	}
	if err := a.store.Delete(r.Context(), in.Endpoint); err != nil {
		a.log.Error("alert subscription delete failed", "reason", httpapi.SafeErr(err))
		writeCode(w, http.StatusInternalServerError, "internal_error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- sweep ----

// Sweeper deletes subscriptions that have not refreshed for SubscriptionMaxAge.
type Sweeper struct {
	Store SubStore
	Log   *slog.Logger
	Now   func() time.Time
}

// Once runs one sweep and returns how many rows were removed.
func (s *Sweeper) Once(ctx context.Context) (int64, error) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	return s.Store.DeleteStale(ctx, now().Add(-SubscriptionMaxAge))
}

// Run sweeps now and then every interval until ctx ends.
func (s *Sweeper) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if n, err := s.Once(ctx); err != nil && ctx.Err() == nil {
			s.Log.Warn("alert subscription sweep failed", "reason", httpapi.SafeErr(err))
		} else if n > 0 {
			s.Log.Info("stale alert subscriptions deleted", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
