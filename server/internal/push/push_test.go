package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
)

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decodeB64(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// RFC 8291 appendix A.
func TestEncryptRFC8291Vector(t *testing.T) {
	const (
		plain   = "When I grow up, I want to be a watermelon"
		asPriv  = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
		uaPub   = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
		auth    = "BTBZMqHH6r4Tts7J_aSIgg"
		salt    = "DGv6ra1nlYgDCS1FRnbzlw"
		wantBod = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	)
	eph, err := ecdh.P256().NewPrivateKey(mustB64(t, asPriv))
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt([]byte(plain), uaPub, auth, eph, mustB64(t, salt))
	if err != nil {
		t.Fatal(err)
	}
	if b64.EncodeToString(got) != wantBod {
		t.Fatalf("body mismatch:\n got %s\nwant %s", b64.EncodeToString(got), wantBod)
	}
}

// decrypt is the user agent side, to prove random-key output is decodable.
func decrypt(t *testing.T, body []byte, uaPriv *ecdh.PrivateKey, auth []byte) []byte {
	t.Helper()
	salt, idlen := body[:16], int(body[20])
	asPub := body[21 : 21+idlen]
	ct := body[21+idlen:]
	pub, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := uaPriv.ECDH(pub)
	info := append([]byte("WebPush: info\x00"), uaPriv.PublicKey().Bytes()...)
	info = append(info, asPub...)
	ikm, _ := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	blk, _ := aes.NewCipher(cek)
	g, _ := cipher.NewGCM(blk)
	pt, err := g.Open(nil, nonce, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pt[len(pt)-1] != 0x02 {
		t.Fatal("missing delimiter")
	}
	return pt[:len(pt)-1]
}

type device struct {
	priv         *ecdh.PrivateKey
	p256dh, auth string
	authRaw      []byte
}

func newDevice(t *testing.T) device {
	t.Helper()
	k, _ := ecdh.P256().GenerateKey(bytes.NewReader(bytes.Repeat([]byte{7, 9, 3, 1}, 64)))
	a := bytes.Repeat([]byte{5}, 16)
	return device{k, b64.EncodeToString(k.PublicKey().Bytes()), b64.EncodeToString(a), a}
}

func TestEncryptRoundTripAndLimits(t *testing.T) {
	d := newDevice(t)
	msg := []byte(`{"type":"new_message"}`)
	body, err := Encrypt(msg, d.p256dh, d.auth)
	if err != nil {
		t.Fatal(err)
	}
	if got := decrypt(t, body, d.priv, d.authRaw); !bytes.Equal(got, msg) {
		t.Fatalf("round trip: %s", got)
	}
	if _, err := Encrypt(make([]byte, MaxPayload), d.p256dh, d.auth); err != nil {
		t.Errorf("max payload: %v", err)
	}
	big := make([]byte, MaxPayload+1)
	for name, f := range map[string]func() error{
		"too large": func() error { _, e := Encrypt(big, d.p256dh, d.auth); return e },
		"bad key":   func() error { _, e := Encrypt(msg, "AAAA", d.auth); return e },
		"bad auth":  func() error { _, e := Encrypt(msg, d.p256dh, "AAAA"); return e },
	} {
		if f() == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestVAPIDJWT(t *testing.T) {
	k, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	sg, err := newSigner(k, "https://example.org/contact", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	h, err := sg.authorization("https://push.example.com")
	if err != nil {
		t.Fatal(err)
	}
	rest, ok := strings.CutPrefix(h, "vapid t=")
	if !ok {
		t.Fatal(h)
	}
	jwt, key, _ := strings.Cut(rest, ", k=")
	if key != k.Public {
		t.Error("k does not carry the public key")
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatal(jwt)
	}
	var hdr map[string]string
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	json.Unmarshal(mustB64(t, parts[0]), &hdr)
	json.Unmarshal(mustB64(t, parts[1]), &claims)
	if hdr["alg"] != "ES256" || hdr["typ"] != "JWT" {
		t.Errorf("header %v", hdr)
	}
	if claims.Aud != "https://push.example.com" || claims.Sub != "https://example.org/contact" {
		t.Errorf("claims %+v", claims)
	}
	if d := time.Unix(claims.Exp, 0).Sub(now); d <= 0 || d > 12*time.Hour {
		t.Errorf("exp is %v ahead, want within 12h", d)
	}
	sig := mustB64(t, parts[2])
	pub := mustB64(t, k.Public)
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	pk, _ := ecdh.P256().NewPublicKey(pub)
	_ = pk
	ec := &ecdsa.PublicKey{Curve: sg.key.Curve, X: new(big.Int).SetBytes(pub[1:33]), Y: new(big.Int).SetBytes(pub[33:])}
	if len(sig) != 64 || !ecdsa.Verify(ec, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("JWT signature does not verify")
	}

	// Reused within its life, renewed near the end.
	h2, _ := sg.authorization("https://push.example.com")
	if h2 != h {
		t.Error("token not reused")
	}
	now = now.Add(10*time.Hour + time.Minute)
	if h3, _ := sg.authorization("https://push.example.com"); h3 == h {
		t.Error("token not renewed")
	}
}

func TestKeyValidation(t *testing.T) {
	a, _ := GenerateKeys()
	b, _ := GenerateKeys()
	for name, k := range map[string]Keys{
		"mismatch": {Public: b.Public, Private: a.Private},
		"short":    {Public: a.Public, Private: "AAAA"},
		"empty":    {},
	} {
		if _, err := ParseKeys(k); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	if _, err := newSigner(a, "http://example.org", time.Now); err == nil {
		t.Error("http subject accepted")
	}
}

// ---- sender against an httptest push service ----

type svc struct {
	mu    sync.Mutex
	codes []int
	hdr   http.Header
	calls int
	body  []byte
	retry string
}

func (s *svc) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.hdr = r.Header.Clone()
	s.body, _ = io.ReadAll(r.Body)
	code := 201
	if len(s.codes) > 0 {
		code, s.codes = s.codes[0], s.codes[1:]
	}
	if s.retry != "" {
		w.Header().Set("Retry-After", s.retry)
	}
	w.WriteHeader(code)
}

type env struct {
	svc    *svc
	sender *Sender
	dev    device
	to     posts.OwnerPush
	logs   *bytes.Buffer
	slept  []time.Duration
	keys   Keys
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{svc: &svc{}, dev: newDevice(t), logs: &bytes.Buffer{}}
	ts := httptest.NewTLSServer(e.svc)
	t.Cleanup(ts.Close)
	e.keys, _ = GenerateKeys()
	log := slog.New(slog.NewTextHandler(e.logs, nil))
	s, err := newSender(e.keys, "https://example.org", log, ts.Client())
	if err != nil {
		t.Fatal(err)
	}
	s.sleep = func(_ context.Context, d time.Duration) error { e.slept = append(e.slept, d); return nil }
	e.sender = s
	e.to = posts.OwnerPush{Transport: "webpush", Endpoint: ts.URL + "/secret-path-TOKEN123", P256dh: e.dev.p256dh, Auth: e.dev.auth}
	return e
}

func TestSendSuccess(t *testing.T) {
	e := newEnv(t)
	msg := []byte(`{"type":"new_message","post_id":"x"}`)
	if err := e.sender.Send(context.Background(), e.to, msg); err != nil {
		t.Fatal(err)
	}
	h := e.svc.hdr
	if h.Get("TTL") != "86400" || h.Get("Urgency") != "high" || h.Get("Content-Encoding") != "aes128gcm" {
		t.Errorf("headers: %v", h)
	}
	if !strings.HasPrefix(h.Get("Authorization"), "vapid t=") || !strings.HasSuffix(h.Get("Authorization"), ", k="+e.keys.Public) {
		t.Errorf("authorization: %s", h.Get("Authorization"))
	}
	if got := decrypt(t, e.svc.body, e.dev.priv, e.dev.authRaw); !bytes.Equal(got, msg) {
		t.Errorf("payload: %s", got)
	}
}

func TestSendWithAlertOptions(t *testing.T) {
	e := newEnv(t)
	id := "0f8fad5b-d9cb-469f-a165-70867728950e"
	key := []byte("test-topic-key-0123456789abcdef-xx")
	if got := TopicFor(key, id); !validTopic(got) || len(got) != 32 {
		t.Fatalf("topic = %q", got)
	}
	if err := e.sender.SendWith(context.Background(), e.to, []byte(`{}`), Options{TTL: time.Hour, Urgency: "low", Topic: TopicFor(key, id)}); err != nil {
		t.Fatal(err)
	}
	h := e.svc.hdr
	if h.Get("TTL") != "3600" || h.Get("Urgency") != "low" || h.Get("Topic") != TopicFor(key, id) {
		t.Errorf("headers: %v", h)
	}
	// Plain Send keeps the owner-push defaults and sends no Topic.
	if err := e.sender.Send(context.Background(), e.to, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if e.svc.hdr.Get("TTL") != "86400" || e.svc.hdr.Get("Urgency") != "high" || e.svc.hdr.Get("Topic") != "" {
		t.Errorf("default headers: %v", e.svc.hdr)
	}
	calls := e.svc.calls
	for _, bad := range []string{id, "bad topic", strings.Repeat("a", 33)} { // a UUID with hyphens is 36 characters
		if err := e.sender.SendWith(context.Background(), e.to, []byte(`{}`), Options{Topic: bad}); err == nil {
			t.Errorf("topic %q accepted", bad)
		}
	}
	if e.svc.calls != calls {
		t.Error("an invalid topic still sent a request")
	}
}

func TestSendStatusHandling(t *testing.T) {
	cases := []struct {
		name  string
		codes []int
		calls int
		check func(error) bool
	}{
		{"404 gone", []int{404}, 1, func(err error) bool { return errors.Is(err, posts.ErrPushGone) }},
		{"410 gone", []int{410}, 1, func(err error) bool { return errors.Is(err, posts.ErrPushGone) }},
		{"413 dropped", []int{413}, 1, func(err error) bool { return errors.Is(err, ErrPayloadTooLarge) }},
		{"400 kept", []int{400}, 1, func(err error) bool { return err != nil && !errors.Is(err, posts.ErrPushGone) }},
		{"429 then ok", []int{429, 201}, 2, func(err error) bool { return err == nil }},
		{"503 503 ok", []int{503, 503, 201}, 3, func(err error) bool { return err == nil }},
		{"5xx forever", []int{500, 502, 503, 503}, 3, func(err error) bool { return err != nil && !errors.Is(err, posts.ErrPushGone) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.svc.codes = c.codes
			err := e.sender.Send(context.Background(), e.to, []byte("{}"))
			if !c.check(err) {
				t.Errorf("error: %v", err)
			}
			if e.svc.calls != c.calls {
				t.Errorf("calls %d, want %d", e.svc.calls, c.calls)
			}
		})
	}
}

func TestRetryAfterAndBackoff(t *testing.T) {
	e := newEnv(t)
	e.svc.codes = []int{429, 503, 201}
	e.svc.retry = "7"
	if err := e.sender.Send(context.Background(), e.to, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if len(e.slept) != 2 || e.slept[0] != 7*time.Second || e.slept[1] != 7*time.Second {
		t.Errorf("Retry-After not honoured: %v", e.slept)
	}
	e = newEnv(t)
	e.svc.codes = []int{500, 500, 201}
	e.sender.Send(context.Background(), e.to, []byte("{}"))
	if len(e.slept) != 2 || e.slept[0] != time.Second || e.slept[1] != 2*time.Second {
		t.Errorf("backoff: %v", e.slept)
	}
	if d := parseRetryAfter("Wed, 21 Oct 2026 07:28:30 GMT", time.Date(2026, 10, 21, 7, 28, 0, 0, time.UTC)); d != 30*time.Second {
		t.Errorf("http date: %v", d)
	}
}

func TestRetrySkippedWhenDeadlineTooClose(t *testing.T) {
	e := newEnv(t)
	e.svc.codes = []int{503, 201}
	e.svc.retry = "20"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.sender.Send(ctx, e.to, []byte("{}")); err == nil || e.svc.calls != 1 {
		t.Errorf("err %v calls %d", err, e.svc.calls)
	}
}

func TestRequestDeadline(t *testing.T) {
	block := make(chan struct{})
	ts := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-block }))
	defer ts.Close()
	defer close(block)
	e := newEnv(t)
	e.to.Endpoint = ts.URL + "/x"
	s, _ := newSender(e.keys, "https://example.org", slog.New(slog.NewTextHandler(io.Discard, nil)), ts.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := s.Send(ctx, e.to, []byte("{}")); err == nil || time.Since(start) > 3*time.Second {
		t.Errorf("err %v after %v", err, time.Since(start))
	}
	if s.client.Timeout != 10*time.Second {
		t.Errorf("client timeout %v", s.client.Timeout)
	}
}

func TestLogsNeverContainEndpointOrKeys(t *testing.T) {
	e := newEnv(t)
	for _, code := range []int{404, 413, 400, 500, 500, 500} {
		e.svc.codes = []int{code}
		e.sender.Send(context.Background(), e.to, []byte("{}"))
	}
	// A refused connection must not leak the URL through the error either.
	g, _ := newSender(e.keys, "https://example.org", slog.New(slog.NewTextHandler(e.logs, nil)), guardedClient())
	err := g.Send(context.Background(), e.to, []byte("{}"))
	if err == nil {
		t.Fatal("guarded client reached a loopback server")
	}
	out := e.logs.String() + err.Error()
	for _, bad := range []string{"secret-path", "TOKEN123", e.keys.Private, e.keys.Public, e.dev.p256dh, e.dev.auth, "/secret"} {
		if strings.Contains(out, bad) {
			t.Errorf("log or error leaks %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(e.logs.String(), "host=127.0.0.1") {
		t.Errorf("expected host in logs:\n%s", e.logs.String())
	}
}

func TestSendRejectsBadInput(t *testing.T) {
	e := newEnv(t)
	for name, to := range map[string]posts.OwnerPush{
		"fcm":  {Transport: "fcm", Endpoint: "tok"},
		"http": {Transport: "webpush", Endpoint: "http://push.example/x", P256dh: e.dev.p256dh, Auth: e.dev.auth},
		"keys": {Transport: "webpush", Endpoint: e.to.Endpoint, P256dh: "x", Auth: "y"},
	} {
		if err := e.sender.Send(context.Background(), to, []byte("{}")); err == nil || errors.Is(err, posts.ErrPushGone) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if e.svc.calls != 0 {
		t.Error("request made for invalid input")
	}
}

func TestVapidKeyEndpoint(t *testing.T) {
	mux := http.NewServeMux()
	MountKey(mux, "PUBKEY")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/push/vapid-key", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"public_key":"PUBKEY"`) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	mux2 := http.NewServeMux()
	MountKey(mux2, "")
	rec = httptest.NewRecorder()
	mux2.ServeHTTP(rec, httptest.NewRequest("GET", "/push/vapid-key", nil))
	if rec.Code != 404 {
		t.Errorf("unconfigured: %d", rec.Code)
	}
}

func TestPublicAddr(t *testing.T) {
	for _, a := range []string{"0.0.0.1", "10.0.0.1", "127.0.0.1", "169.254.1.1", "172.16.0.1", "192.168.1.1", "100.64.0.1", "100.127.255.254",
		"192.88.99.1", "198.18.0.1", "198.19.255.1", "224.0.0.1", "255.255.255.255", "::1", "::", "fe80::1", "fc00::1", "64:ff9b::7f00:1",
		"2002:7f00:1::1", "2001:db8::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "fec0::1", "ff02::1"} {
		if publicAddr(netip.MustParseAddr(a)) {
			t.Errorf("%s accepted", a)
		}
	}
	for _, a := range []string{"8.8.8.8", "93.184.216.34", "2606:4700:4700::1111", "100.63.255.255", "198.20.0.1"} {
		if !publicAddr(netip.MustParseAddr(a)) {
			t.Errorf("%s refused", a)
		}
	}
}
