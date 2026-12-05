package posts

// Private message box and optional owner push (ADR 0003, story 011).
//
// Privacy rules for this file: the message body is never logged, and nothing
// about the sender (IP, user agent) is stored or logged. The rate limiter keeps
// salted hashes of the client address in memory only.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
)

const (
	maxMessage      = 500
	maxMessagesList = 200
	maxEndpoint     = 2048

	// Defaults for the in-memory rate limits (per window).
	messagesPerPost   = 60
	messagesPerClient = 10
	messageWindow     = time.Hour

	pushTitle   = "Nova poruka o vašem oglasu"
	pushTimeout = 10 * time.Second
)

// ---- rate limiting ----

type msgLimits struct {
	mu                 sync.Mutex
	perPost, perClient int
	window             time.Duration
	salt               [16]byte
	post, client       map[string][]time.Time
	client48           map[string][]time.Time // shared bucket per IPv6 /48
	lastPrune          time.Time
}

func newMsgLimits() *msgLimits {
	l := &msgLimits{perPost: messagesPerPost, perClient: messagesPerClient, window: messageWindow,
		post: map[string][]time.Time{}, client: map[string][]time.Time{}, client48: map[string][]time.Time{}}
	_, _ = rand.Read(l.salt[:])
	return l
}

// newPhotoLimits is a per-client limiter for uploads; the per-post limit is
// unused (effectively unlimited).
func newPhotoLimits() *msgLimits {
	l := newMsgLimits()
	l.perClient, l.perPost = photosPerClient, 1<<30
	return l
}

var defaultTrusted = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	a = a.Unmap()
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// clientAddr is the address the rate limit is keyed on: the peer, or, when
// the peer is a trusted proxy, the rightmost X-Forwarded-For hop that is not
// itself a trusted proxy.
func clientAddr(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || !isTrusted(peer, trusted) {
		return host
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return host // malformed header: fall back to the proxy itself
		}
		if !isTrusted(a, trusted) {
			return a.Unmap().String()
		}
	}
	return host
}

// maxLimiterKeys bounds each limiter map.
const maxLimiterKeys = 10000

// subnet48Factor is how much more the shared bucket of an IPv6 /48 may do than
// one client (an IPv4 address or an IPv6 /64).
const subnet48Factor = 4

// prefixAddr groups IPv6 clients by the first bits of the address and leaves
// IPv4 as the full address. Unparseable input is returned unchanged.
func prefixAddr(addr string, bits int) string {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return addr
	}
	a = a.Unmap()
	if a.Is6() {
		return netip.PrefixFrom(a, bits).Masked().String()
	}
	return a.String()
}

// limiterAddr groups IPv6 clients by their /64 (one subscriber usually owns a
// whole /64, so per-address keys would be trivial to rotate). IPv4 keeps the
// full address.
func limiterAddr(addr string) string { return prefixAddr(addr, 64) }

// reporterAddr is the address a post report is counted by: IPv4 address or
// IPv6 /48, so one site cannot supply the three reporters alone.
func reporterAddr(addr string) string { return prefixAddr(addr, 48) }

func (l *msgLimits) hashKey(s string) string {
	sum := sha256.Sum256(append(l.salt[:], s...))
	return hex.EncodeToString(sum[:8])
}

// clientKey is a salted hash of the client address. It lives in memory only
// and the salt changes on every restart; the address itself is never kept.
func (l *msgLimits) clientKey(r *http.Request, trusted []netip.Prefix) string {
	return l.hashKey(limiterAddr(clientAddr(r, trusted)))
}

// clientKeys returns the per-client key and the key of the shared IPv6 /48
// bucket (empty for IPv4 clients, who have no such bucket).
func (l *msgLimits) clientKeys(r *http.Request, trusted []netip.Prefix) (k64, k48 string) {
	addr := clientAddr(r, trusted)
	k64 = l.hashKey(limiterAddr(addr))
	if a, err := netip.ParseAddr(addr); err == nil && !a.Unmap().Is4() {
		k48 = l.hashKey("48|" + reporterAddr(addr))
	}
	return
}

func recent(ts []time.Time, cutoff time.Time) []time.Time {
	i := 0
	for i < len(ts) && !ts[i].After(cutoff) {
		i++
	}
	return ts[i:]
}

// prune drops entries with no attempts inside the window. Caller holds mu.
func (l *msgLimits) prune(cutoff time.Time) {
	for _, m := range []map[string][]time.Time{l.post, l.client, l.client48} {
		for k, ts := range m {
			if ts = recent(ts, cutoff); len(ts) == 0 {
				delete(m, k)
			} else {
				m[k] = ts
			}
		}
	}
}

// makeRoom keeps a map under maxLimiterKeys before key is added. Expired
// entries go first; if the map is still full the key with the oldest last
// attempt is evicted, so a flood of fresh keys can never lock out new clients
// (it can only reset the counters of the least recently active ones).
func (l *msgLimits) makeRoom(m map[string][]time.Time, key string, cutoff time.Time) {
	if _, ok := m[key]; ok || len(m) < maxLimiterKeys {
		return
	}
	l.prune(cutoff)
	if len(m) < maxLimiterKeys {
		return
	}
	oldestKey, oldest, first := "", time.Time{}, true
	for k, ts := range m {
		var last time.Time
		if len(ts) > 0 {
			last = ts[len(ts)-1]
		}
		if first || last.Before(oldest) {
			oldestKey, oldest, first = k, last, false
		}
	}
	delete(m, oldestKey)
}

// allow records an attempt and reports whether both limits still hold.
func (l *msgLimits) allow(postID, clientKey string, now time.Time) bool {
	return l.allowK(postID, clientKey, "", now)
}

// allowK is allow plus the shared bucket of the client's IPv6 /48 (k48 may be
// empty), which holds subnet48Factor times the per-client limit. Nothing is
// recorded unless every limit holds.
func (l *msgLimits) allowK(postID, clientKey, k48 string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-l.window)
	if now.Sub(l.lastPrune) > l.window {
		l.prune(cutoff)
		l.lastPrune = now
	}
	l.makeRoom(l.client, clientKey, cutoff)
	l.makeRoom(l.post, postID, cutoff)
	pt, ct := recent(l.post[postID], cutoff), recent(l.client[clientKey], cutoff)
	l.post[postID], l.client[clientKey] = pt, ct
	if len(pt) >= l.perPost || len(ct) >= l.perClient {
		return false
	}
	if k48 != "" {
		l.makeRoom(l.client48, k48, cutoff)
		bt := recent(l.client48[k48], cutoff)
		l.client48[k48] = bt
		if len(bt) >= l.perClient*subnet48Factor {
			return false
		}
		l.client48[k48] = append(bt, now)
	}
	l.post[postID] = append(pt, now)
	l.client[clientKey] = append(ct, now)
	return true
}

// refund undoes the most recent allow() for these keys, for requests that were
// accepted by the limiter but never got served (e.g. 503 busy).
func (l *msgLimits) refund(postID, clientKey string) { l.refundK(postID, clientKey, "") }

func (l *msgLimits) refundK(postID, clientKey, k48 string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, m := range []struct {
		m map[string][]time.Time
		k string
	}{{l.post, postID}, {l.client, clientKey}, {l.client48, k48}} {
		if ts := m.m[m.k]; m.k != "" && len(ts) > 0 {
			m.m[m.k] = ts[:len(ts)-1]
		}
	}
}

// ---- automated text check ----

var linkRe = regexp.MustCompile(`(?i)(https?://|www\.|[a-z0-9-]+\.(com|net|org|rs|ru|xyz|top|click|info)\b)`)

// checkMessage is the automated text check. It is deliberately simple and
// deterministic: messages with links are held for a human, everything else
// stays pending (visible to the owner).
func checkMessage(body string) string {
	if linkRe.MatchString(body) {
		return "held"
	}
	return "pending"
}

// ---- owner push ----

// OwnerPush is the stored push endpoint of a post.
type OwnerPush struct {
	Transport, Endpoint, P256dh, Auth string
}

// ErrPushGone means the endpoint is expired or unknown to the push service.
var ErrPushGone = errors.New("push endpoint gone")

// Pusher delivers one push. Only ErrPushGone makes the endpoint be deleted;
// other errors keep it, so a push service outage does not drop registrations.
type Pusher interface {
	Send(ctx context.Context, to OwnerPush, payload []byte) error
}

// pushPayload is the whole payload. It never contains message text.
func pushPayload(postID string) []byte {
	b, _ := json.Marshal(map[string]string{"type": "new_message", "title": pushTitle, "post_id": postID})
	return b
}

// NotifyOwner sends the owner the "new message" push for a post (used by the admin
// page when a held message is approved). It never carries message text.
func (h *Handler) NotifyOwner(postID string) { h.notifyOwner(postID) }

func (h *Handler) notifyOwner(postID string) {
	if h.push == nil {
		return
	}
	spawn := h.spawn
	if spawn == nil {
		spawn = func(f func()) { go f() }
	}
	spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
		defer cancel()
		h.pushTo(ctx, postID, pushPayload(postID))
	})
}

// pushTo sends one payload to the post's owner endpoint, if there is one. A
// failed delivery removes the endpoint.
func (h *Handler) pushTo(ctx context.Context, postID string, payload []byte) {
	to, err := h.store.GetOwnerPush(ctx, postID)
	if err != nil {
		if !errors.Is(err, errNotFound) {
			h.log.Warn("owner push lookup failed", "reason", httpapi.SafeErr(err))
		}
		return
	}
	if err := h.push.Send(ctx, to, payload); err != nil {
		if !errors.Is(err, ErrPushGone) {
			h.log.Warn("owner push delivery failed, endpoint kept")
			return
		}
		if derr := h.store.DeleteOwnerPushIf(ctx, postID, to.Endpoint); derr != nil {
			h.log.Warn("owner push cleanup failed", "reason", httpapi.SafeErr(derr))
		}
		h.log.Info("owner push endpoint removed after failed delivery")
	}
}

// ---- store ----

// Message is what the owner sees. ReadAt is the state before this request
// marked the message read, so the UI can highlight new ones.
type Message struct {
	ID        string     `json:"id"`
	Body      string     `json:"body"`
	CreatedAt time.Time  `json:"created_at"`
	ReadAt    *time.Time `json:"read_at"`
	// ChipVerified is true when the sender gave the post's microchip number.
	// Only this boolean is stored, never the number (ADR 0006).
	ChipVerified bool `json:"chip_verified"`
}

// IsPublic reports whether the post is visible to the public.
func (s *Store) IsPublic(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM posts WHERE id = $1 AND `+publicPredicate+`)`, id).Scan(&ok)
	return ok, err
}

// PublicKind returns the kind of a publicly visible post; ok is false when the
// post is missing or hidden.
func (s *Store) PublicKind(ctx context.Context, id string) (kind string, ok bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT kind::text FROM posts WHERE id = $1 AND `+publicPredicate, id).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return kind, err == nil, err
}

// AddMessage stores a message in the given moderation state. claim is the HMAC
// of a chip number the sender gave (nil = none); only whether it equals the
// post's chip is stored.
func (s *Store) AddMessage(ctx context.Context, postID, body, state string, claim []byte) (id string, created time.Time, err error) {
	// FOR SHARE blocks on a concurrent reunite/delete (which locks the row) and then
	// re-reads the post, so no message can be added once the post stopped being public.
	err = s.pool.QueryRow(ctx, `INSERT INTO post_messages (post_id, body, moderation, chip_verified)
		SELECT id, $2, $3::moderation_state, coalesce(chip_hmac = $4::bytea, false) FROM posts WHERE id = $1 AND `+publicPredicate+` FOR SHARE
		RETURNING id::text, created_at`, postID, body, state, claim).Scan(&id, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNotFound
	}
	return
}

// ListMessages returns the owner-visible messages, newest first, and marks them read.
func (s *Store) ListMessages(ctx context.Context, postID string) ([]Message, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id::text, body, created_at, read_at, chip_verified FROM post_messages
		WHERE post_id = $1 AND moderation IN ('pending', 'approved')
		ORDER BY created_at DESC, id DESC LIMIT $2`, postID, maxMessagesList)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Message, error) {
		var m Message
		return m, r.Scan(&m.ID, &m.Body, &m.CreatedAt, &m.ReadAt, &m.ChipVerified)
	})
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE post_messages SET read_at = now()
		WHERE post_id = $1 AND read_at IS NULL AND moderation IN ('pending', 'approved')`, postID); err != nil {
		return nil, err
	}
	return out, tx.Commit(ctx)
}

// DeleteMessage deletes one message of the given post. A message of another
// post counts as not found, and so does a held or rejected one: those rows are
// moderation evidence and the owner cannot remove them.
func (s *Store) DeleteMessage(ctx context.Context, postID, mid string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM post_messages WHERE id = $1 AND post_id = $2 AND moderation IN ('pending', 'approved')`, mid, postID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	return nil
}

// ReportMessage holds one message of the given post for a human. The row is
// kept for moderation and disappears from the owner list. Reporting again, or
// reporting a message that is already held or rejected, is a no-op.
func (s *Store) ReportMessage(ctx context.Context, postID, mid string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE post_messages
		SET moderation = CASE WHEN moderation = 'rejected' THEN moderation ELSE 'held' END
		WHERE id = $1 AND post_id = $2`, mid, postID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	return nil
}

// SetOwnerPush stores the one endpoint of a post, replacing any earlier one.
func (s *Store) SetOwnerPush(ctx context.Context, postID string, p OwnerPush) error {
	tag, err := s.pool.Exec(ctx, `INSERT INTO post_owner_push (post_id, transport, endpoint, p256dh, auth)
		SELECT id, $2, $3, $4, $5 FROM posts WHERE id = $1 AND status = 'active' FOR SHARE
		ON CONFLICT (post_id) DO UPDATE SET transport = EXCLUDED.transport, endpoint = EXCLUDED.endpoint,
			p256dh = EXCLUDED.p256dh, auth = EXCLUDED.auth, created_at = now()`,
		postID, p.Transport, p.Endpoint, nilIfEmpty(p.P256dh), nilIfEmpty(p.Auth))
	if err == nil && tag.RowsAffected() == 0 {
		return errNotActive // reunited, expired or gone: no endpoint may outlive an active post
	}
	return err
}

// sweepOwnerPush deletes webpush endpoints (whose URL starts with prefix; "" = all) that allow refuses.
func (s *Store) sweepOwnerPush(ctx context.Context, allow func(string) bool, prefix string) (int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT post_id::text, endpoint FROM post_owner_push WHERE transport = 'webpush' AND starts_with(endpoint, $1)`, prefix)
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
	tag, err := s.pool.Exec(ctx, `DELETE FROM post_owner_push WHERE post_id = ANY($1::uuid[])`, bad)
	return tag.RowsAffected(), err
}

func (s *Store) DeleteOwnerPush(ctx context.Context, postID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM post_owner_push WHERE post_id = $1`, postID)
	return err
}

// DeleteOwnerPushIf deletes the endpoint only if it is still the one that failed.
func (s *Store) DeleteOwnerPushIf(ctx context.Context, postID, endpoint string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM post_owner_push WHERE post_id = $1 AND endpoint = $2`, postID, endpoint)
	return err
}

func (s *Store) GetOwnerPush(ctx context.Context, postID string) (OwnerPush, error) {
	var p OwnerPush
	err := s.pool.QueryRow(ctx, `SELECT transport, endpoint, coalesce(p256dh, ''), coalesce(auth, '')
		FROM post_owner_push WHERE post_id = $1`, postID).Scan(&p.Transport, &p.Endpoint, &p.P256dh, &p.Auth)
	if errors.Is(err, pgx.ErrNoRows) {
		return OwnerPush{}, errNotFound
	}
	return p, err
}

// validWebPushEndpoint is a simple, DNS-free SSRF guard: https only, no
// credentials, and a dotted host name that is not an IP literal or an
// obviously local name.
func validWebPushEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if h == "" || !strings.Contains(h, ".") {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return false
	}
	for _, suffix := range []string{".localhost", ".local", ".internal", ".lan", ".home", ".corp", ".intranet", ".private"} {
		if strings.HasSuffix(h, suffix) {
			return false
		}
	}
	// A purely numeric last label (2130706433, 0x7f.1) is an IP trick.
	last := h[strings.LastIndexByte(h, '.')+1:]
	return strings.IndexFunc(last, func(r rune) bool { return r >= 'a' && r <= 'z' }) >= 0 && !strings.HasPrefix(last, "0x")
}

func isFKViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// ---- handlers ----

type messageInput struct {
	Body *string `json:"body"`
	// ChipNumber is an optional claim on a found pet (15 digits, spaces allowed).
	ChipNumber *string `json:"chip_number"`
}

// postMessage is public: anyone may leave a message on a visible post.
func (h *Handler) postMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	kind, public, err := h.store.PublicKind(r.Context(), id)
	if err != nil {
		h.internal(w, "message post lookup failed", err)
		return
	}
	if !public {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	var in messageInput
	if !decode(w, r, &in) {
		return
	}
	body := ""
	if in.Body != nil {
		body = strings.TrimSpace(*in.Body)
	}
	if n := utf8.RuneCountInString(body); n < 1 || n > maxMessage || hasNUL(body) {
		writeValidation(w, fieldErrors{"body": "must be 1-500 characters"})
		return
	}
	var claim []byte
	claimKey, claimKey48 := "", ""
	if in.ChipNumber != nil && strings.TrimSpace(*in.ChipNumber) != "" {
		if kind != "found" {
			writeValidation(w, fieldErrors{"chip_number": "only allowed on found posts"})
			return
		}
		digits, problem := normalizeChip(*in.ChipNumber)
		if problem != "" {
			writeValidation(w, fieldErrors{"chip_number": problem})
			return
		}
		if len(h.store.chipKey) == 0 {
			h.internal(w, "message chip check failed", errNoChipKey)
			return
		}
		claim = chipHash(h.store.chipKey, digits)
		if h.chipLimits != nil {
			k64, k48 := h.chipLimits.clientKeys(r, h.trusted)
			claimKey = chipAttemptKey(id, k64)
			if k48 != "" {
				claimKey48 = chipAttemptKey(id, k48)
			}
		}
	}
	// Only well-formed requests for a visible post use up rate-limit slots, so
	// invalid requests cannot exhaust a post's message box.
	if h.limits != nil && !h.allowMessage(r, id) {
		w.Header().Set("Retry-After", "3600")
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if claim != nil && h.chipLimits != nil && !h.chipLimits.allowK(id, claimKey, claimKey48, h.now()) {
		w.Header().Set("Retry-After", "86400")
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	state := checkMessage(body)
	mid, created, err := h.store.AddMessage(r.Context(), id, body, state, claim)
	if err != nil {
		// A post deleted or reunited between the check and the insert is a plain 404.
		if errors.Is(err, errNotFound) || isFKViolation(err) {
			writeErr(w, http.StatusNotFound, "not_found")
			return
		}
		h.internal(w, "add message failed", err)
		return
	}
	if state != "held" {
		h.notifyOwner(id)
	}
	// The response is identical for held and visible messages.
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{"id": mid, "created_at": created})
}

// allowMessage takes one message slot for the post and the client.
func (h *Handler) allowMessage(r *http.Request, postID string) bool {
	k64, k48 := h.limits.clientKeys(r, h.trusted)
	return h.limits.allowK(postID, k64, k48, h.now())
}

func (h *Handler) listMessages(w http.ResponseWriter, r *http.Request) {
	id, ok := h.authorize(w, r)
	if !ok {
		return
	}
	ms, err := h.store.ListMessages(r.Context(), id)
	if err != nil {
		h.internal(w, "list messages failed", err)
		return
	}
	if ms == nil {
		ms = []Message{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, ms)
}

func (h *Handler) deleteMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := h.authorize(w, r)
	if !ok {
		return
	}
	mid := r.PathValue("mid")
	if !uuidRe.MatchString(mid) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	switch err := h.store.DeleteMessage(r.Context(), id, mid); {
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusNotFound, "not_found")
	case err != nil:
		h.internal(w, "delete message failed", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) reportMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := h.authorize(w, r)
	if !ok {
		return
	}
	mid := r.PathValue("mid")
	if !uuidRe.MatchString(mid) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	switch err := h.store.ReportMessage(r.Context(), id, mid); {
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusNotFound, "not_found")
	case err != nil:
		h.internal(w, "report message failed", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

type ownerPushInput struct {
	Transport string `json:"transport"`
	Endpoint  string `json:"endpoint"`
	P256dh    string `json:"p256dh"`
	Auth      string `json:"auth"`
}

func (h *Handler) putOwnerPush(w http.ResponseWriter, r *http.Request) {
	id, ok := h.authorize(w, r)
	if !ok {
		return
	}
	var in ownerPushInput
	if !decode(w, r, &in) {
		return
	}
	errs := fieldErrors{}
	validateEnum("transport", in.Transport, map[string]bool{"fcm": true, "webpush": true}, errs)
	if n := len(in.Endpoint); n < 1 || n > maxEndpoint {
		errs["endpoint"] = "must be 1-2048 characters"
	}
	if in.Transport == "webpush" {
		if !validWebPushEndpoint(in.Endpoint) {
			errs["endpoint"] = "must be an https URL with a public host name"
		}
		if in.P256dh == "" || in.Auth == "" {
			errs["p256dh"] = "p256dh and auth are required for webpush"
		}
	}
	if len(in.P256dh) > 256 || len(in.Auth) > 256 {
		errs["p256dh"] = "too long"
	}
	if hasNUL(in.Transport) || hasNUL(in.Endpoint) || hasNUL(in.P256dh) || hasNUL(in.Auth) {
		errs["endpoint"] = "contains an invalid character"
	}
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	// A well-formed endpoint on a host that is not on the push allowlist: 400, and the value is not echoed.
	if in.Transport == "webpush" && h.endpointOK != nil && !h.endpointOK(in.Endpoint) {
		writeErr(w, http.StatusBadRequest, "invalid_endpoint")
		return
	}
	err := h.store.SetOwnerPush(r.Context(), id, OwnerPush{in.Transport, in.Endpoint, in.P256dh, in.Auth})
	if errors.Is(err, errNotActive) {
		writeErr(w, http.StatusConflict, "not_active")
		return
	}
	if err != nil {
		h.internal(w, "set owner push failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) deleteOwnerPush(w http.ResponseWriter, r *http.Request) {
	id, ok := h.authorize(w, r)
	if !ok {
		return
	}
	if err := h.store.DeleteOwnerPush(r.Context(), id); err != nil {
		h.internal(w, "delete owner push failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
