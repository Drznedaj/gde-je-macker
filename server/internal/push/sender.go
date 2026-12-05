package push

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
)

const (
	maxAttempts    = 3
	requestTimeout = 10 * time.Second
	baseBackoff    = time.Second
	maxRetryWait   = 30 * time.Second

	// Alert sends (Options.Alert): at most 2 tries, one short backoff, and
	// Retry-After is ignored, so one send takes at most
	// 2*requestTimeout + alertBackoff = 21 s (ADR 0009).
	alertAttempts = 2
	alertBackoff  = time.Second
	// AlertSendBudget bounds one whole alert send; callers use it as the context timeout.
	AlertSendBudget = alertAttempts*requestTimeout + alertBackoff + 4*time.Second
)

// ErrPayloadTooLarge is returned after the push service answered 413. The
// subscription is still valid, so it is not deleted.
var ErrPayloadTooLarge = errors.New("push payload rejected as too large")

// ErrDefinite marks a failure where the message was certainly not delivered:
// a 4xx answer other than 429, or a connection that was refused (or blocked)
// before any bytes were sent. Use IsDefinite to test for it.
var ErrDefinite = errors.New("definite failure")

// IsDefinite reports whether err is a definite failure (nothing was delivered),
// as opposed to a timeout or 5xx where the push service may still deliver.
func IsDefinite(err error) bool {
	return errors.Is(err, ErrDefinite) || errors.Is(err, posts.ErrPushGone) || errors.Is(err, ErrPayloadTooLarge)
}

// errNoConn is returned by post when no connection was made (refused or blocked).
var errNoConn = errors.New("no connection")

// Sender delivers Web Push messages. It implements posts.Pusher.
type Sender struct {
	// TTL is how long the push service may hold an undelivered message.
	TTL time.Duration
	// Urgency is the Urgency header (very-low, low, normal, high).
	Urgency string

	client *http.Client
	signer *signer
	log    *slog.Logger
	// allow vets an endpoint before connecting (nil = no check, tests only).
	allow func(endpoint string) bool
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error
}

var _ posts.Pusher = (*Sender)(nil)

// New returns a Sender with owner-push defaults (TTL 24 h, urgency high). The
// HTTP client refuses to connect to non-public addresses, and the sender only
// connects to known push-service hosts (AllowedEndpoint), because endpoints are
// supplied by clients.
func New(keys Keys, subject string, log *slog.Logger) (*Sender, error) {
	s, err := newSender(keys, subject, log, guardedClient())
	if err != nil {
		return nil, err
	}
	s.allow = AllowedEndpoint
	return s, nil
}

func newSender(keys Keys, subject string, log *slog.Logger, c *http.Client) (*Sender, error) {
	sg, err := newSigner(keys, subject, time.Now)
	if err != nil {
		return nil, err
	}
	c.Timeout = requestTimeout
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Sender{TTL: 24 * time.Hour, Urgency: "high", client: c, signer: sg, log: log, now: time.Now, sleep: sleepCtx}, nil
}

func guardedClient() *http.Client {
	d := &net.Dialer{Timeout: requestTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return errors.New("bad address")
		}
		if !publicAddr(ap.Addr()) {
			return errors.New("non-public address refused")
		}
		return nil
	}}
	return &http.Client{Transport: &http.Transport{
		DialContext:         d.DialContext,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: requestTimeout,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
	}}
}

// blocked lists global-looking ranges that are not public unicast hosts.
// Zero network, CGNAT, IETF assignments, documentation, benchmarking, reserved,
// NAT64, discard, Teredo, 6to4 and site-local ranges.
var blocked = parsePrefixes("0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15",
	"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64",
	"2001::/32", "2001:db8::/32", "2002::/16", "fec0::/10")

func parsePrefixes(s ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(s))
	for i, v := range s {
		out[i] = netip.MustParsePrefix(v)
	}
	return out
}

// publicAddr reports whether ip is a public unicast address.
func publicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Send encrypts payload for the subscription and posts it. It returns
// posts.ErrPushGone when the push service says the subscription is gone (404,
// 410); the caller deletes it then. Other failures keep the subscription.
func (s *Sender) Send(ctx context.Context, to posts.OwnerPush, payload []byte) error {
	return s.SendWith(ctx, to, payload, Options{})
}

// Options overrides the sender defaults for one message. Zero fields keep the defaults.
type Options struct {
	TTL     time.Duration
	Urgency string
	// Topic replaces an undelivered earlier message with the same topic (RFC 8030
	// section 5.4): at most 32 characters of the URL-safe base64 alphabet.
	Topic string
	// Alert marks a lost-pet alert: at most 2 tries, a 1 s backoff, and
	// Retry-After is never waited on. Owner messages leave it false.
	Alert bool
}

// AlertPayload is the whole payload of a lost-pet alert (story 056). It never
// carries coordinates, contact, chip number or description.
type AlertPayload struct {
	Type   string `json:"type"` // always "alert"
	PostID string `json:"post_id"`
	Title  string `json:"title"`
}

// TopicFor turns a post id into the Topic header value: the HMAC-SHA256 of the
// id under the server secret PUSH_TOPIC_KEY, base64url, cut to 32 characters.
// It is stable per post, so a newer message replaces an undelivered older one,
// but the push service cannot map it back to a post (ADR 0009).
func TopicFor(key []byte, postID string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(postID))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))[:32]
}

func validTopic(t string) bool {
	if t == "" || len(t) > 32 {
		return false
	}
	for _, c := range t {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// SendWith is Send with per-message options (alerts: TTL 24 h, urgency high, topic = post).
func (s *Sender) SendWith(ctx context.Context, to posts.OwnerPush, payload []byte, o Options) error {
	if o.Topic != "" && !validTopic(o.Topic) {
		return errors.New("push: invalid topic")
	}
	if to.Transport != "webpush" {
		return errors.New("push: transport not supported by this sender")
	}
	u, err := url.Parse(to.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("push: endpoint must be an https URL")
	}
	if s.allow != nil && !s.allow(to.Endpoint) {
		// Definite: nothing was sent. Neither host nor URL is logged or returned.
		s.log.Warn("push endpoint not on the allowlist, not sent")
		return fmt.Errorf("push: endpoint host not allowed: %w", ErrDefinite)
	}
	host := u.Hostname() // the only part of the endpoint that is ever logged
	body, err := Encrypt(payload, to.P256dh, to.Auth)
	if err != nil {
		return fmt.Errorf("push: %w", err)
	}
	auth, err := s.signer.authorization("https://" + u.Host)
	if err != nil {
		return fmt.Errorf("push: %w", err)
	}

	var lastStatus int
	attempts := maxAttempts
	if o.Alert {
		attempts = alertAttempts
	}
	for attempt := 1; attempt <= attempts; attempt++ {
		status, retryAfter, err := s.post(ctx, to.Endpoint, auth, body, o)
		if err != nil {
			// Network errors are not retried: the caller's deadline is short and
			// the next event will try again.
			s.log.Warn("push request failed", "host", host, "reason", err.Error())
			if errors.Is(err, errNoConn) {
				return fmt.Errorf("push: request failed: %w", ErrDefinite)
			}
			return errors.New("push: request failed")
		}
		switch {
		case status >= 200 && status < 300:
			return nil
		case status == http.StatusNotFound || status == http.StatusGone:
			return posts.ErrPushGone
		case status == http.StatusRequestEntityTooLarge:
			s.log.Warn("push payload too large, dropped", "host", host)
			return ErrPayloadTooLarge
		case status == http.StatusTooManyRequests || status >= 500:
			lastStatus = status
			if attempt == attempts {
				break
			}
			wait := baseBackoff << (attempt - 1)
			if o.Alert {
				wait = alertBackoff // Retry-After is ignored for alerts
			} else if retryAfter > 0 {
				wait = retryAfter
			}
			if wait > maxRetryWait {
				wait = maxRetryWait
			}
			if dl, ok := ctx.Deadline(); ok && s.now().Add(wait).After(dl) {
				s.log.Warn("push retry skipped, deadline too close", "host", host, "status", status)
				return fmt.Errorf("push: service answered %d", status)
			}
			if err := s.sleep(ctx, wait); err != nil {
				return errors.New("push: cancelled while waiting to retry")
			}
			continue
		default:
			s.log.Warn("push rejected", "host", host, "status", status)
			if status >= 400 && status < 500 {
				return fmt.Errorf("push: service answered %d: %w", status, ErrDefinite)
			}
			return fmt.Errorf("push: service answered %d", status)
		}
	}
	s.log.Warn("push gave up", "host", host, "status", lastStatus, "tries", attempts)
	return fmt.Errorf("push: service answered %d", lastStatus)
}

// post makes one request. The error never carries the endpoint URL.
func (s *Sender) post(ctx context.Context, endpoint, auth string, body []byte, o Options) (int, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, 0, errors.New("bad request")
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	ttl, urgency := s.TTL, s.Urgency
	if o.TTL > 0 {
		ttl = o.TTL
	}
	if o.Urgency != "" {
		urgency = o.Urgency
	}
	req.Header.Set("TTL", strconv.Itoa(int(ttl/time.Second)))
	if urgency != "" {
		req.Header.Set("Urgency", urgency)
	}
	if o.Topic != "" {
		req.Header.Set("Topic", o.Topic)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drops the URL
		}
		if ctx.Err() != nil {
			return 0, 0, errors.New("timeout or cancelled")
		}
		if strings.Contains(err.Error(), "non-public address refused") {
			return 0, 0, fmt.Errorf("non-public address refused: %w", errNoConn)
		}
		if errors.Is(err, syscall.ECONNREFUSED) {
			return 0, 0, fmt.Errorf("connection refused: %w", errNoConn)
		}
		return 0, 0, errors.New("network error")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, parseRetryAfter(resp.Header.Get("Retry-After"), s.now()), nil
}

// parseRetryAfter reads delta-seconds or an HTTP date; 0 means absent or invalid.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n < 0 {
			return 0
		}
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}
