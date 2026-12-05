package push

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
)

func TestAllowedEndpoint(t *testing.T) {
	ok := []string{
		"https://fcm.googleapis.com/fcm/send/abc",
		"https://FCM.googleapis.com/fcm/send/abc",
		"https://updates.push.services.mozilla.com/wpush/v2/abc",
		"https://autopush.push.services.mozilla.com/x",
		"https://web.push.apple.com/abc",
		"https://db5p.notify.windows.com/?token=abc",
		"https://fcm.googleapis.com:443/x",
	}
	bad := []string{
		"",
		"http://fcm.googleapis.com/x",
		"https://fcm.googleapis.com.evil.tld/x",
		"https://evilfcm.googleapis.com/x",
		"https://xfcm.googleapis.com/x",
		"https://fcm.googleapis.com@evil.tld/x",
		"https://evil.tld@fcm.googleapis.com/x",
		"https://fcm.googleapis.com:8443/x",
		"https://8.8.8.8/x",
		"https://[2001:4860:4860::8888]/x",
		"https://push.services.mozilla.com/x",
		"https://.push.services.mozilla.com/x",
		"https://notify.windows.com/x",
		"https://evil.tld/https://fcm.googleapis.com/x",
		"https://web.push.apple.com.evil.tld/x",
		"https://api.push.apple.com/x",
		"https://fcm.googleapis.com./x",
		"https://evil.tld/#@fcm.googleapis.com",
	}
	for _, ep := range ok {
		if !AllowedEndpoint(ep) {
			t.Errorf("%q refused", ep)
		}
	}
	for _, ep := range bad {
		if AllowedEndpoint(ep) {
			t.Errorf("%q accepted", ep)
		}
	}
}

func TestSenderChecksAllowlistBeforeConnecting(t *testing.T) {
	e := newEnv(t)
	e.sender.allow = AllowedEndpoint // the test server (127.0.0.1) is not on the list
	err := e.sender.Send(context.Background(), e.to, []byte("{}"))
	if err == nil || !IsDefinite(err) || e.svc.calls != 0 {
		t.Fatalf("err %v, calls %d", err, e.svc.calls)
	}
	if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(e.logs.String(), "127.0.0.1") {
		t.Errorf("host or URL leaked:\n%v\n%s", err, e.logs.String())
	}
}

func TestAlertSendNeverWaitsOnRetryAfter(t *testing.T) {
	e := newEnv(t)
	e.svc.codes = []int{503, 503, 201}
	e.svc.retry = "30"
	err := e.sender.SendWith(context.Background(), e.to, []byte("{}"), Options{Alert: true})
	if err == nil || e.svc.calls != 2 {
		t.Fatalf("err %v calls %d, want an error after 2 tries", err, e.svc.calls)
	}
	if len(e.slept) != 1 || e.slept[0] > 2*time.Second {
		t.Errorf("slept %v, want one short backoff", e.slept)
	}
	if IsDefinite(err) {
		t.Error("a 5xx is not a definite failure")
	}
	// An alert that succeeds on the second try works too.
	e = newEnv(t)
	e.svc.codes = []int{429, 201}
	e.svc.retry = "30"
	if err := e.sender.SendWith(context.Background(), e.to, []byte("{}"), Options{Alert: true}); err != nil {
		t.Fatal(err)
	}
	if len(e.slept) != 1 || e.slept[0] != alertBackoff {
		t.Errorf("slept %v", e.slept)
	}
	// Owner messages keep honouring Retry-After.
	e = newEnv(t)
	e.svc.codes = []int{503, 201}
	e.svc.retry = "7"
	if err := e.sender.Send(context.Background(), e.to, []byte("{}")); err != nil || len(e.slept) != 1 || e.slept[0] != 7*time.Second {
		t.Errorf("owner push: %v slept %v", err, e.slept)
	}
}

func TestDefiniteFailures(t *testing.T) {
	for code, want := range map[int]bool{400: true, 403: true, 404: true, 410: true, 413: true, 429: false, 500: false, 503: false} {
		e := newEnv(t)
		e.svc.codes = []int{code, code, code}
		err := e.sender.SendWith(context.Background(), e.to, []byte("{}"), Options{Alert: true})
		if err == nil || IsDefinite(err) != want {
			t.Errorf("status %d: err %v, definite %v, want %v", code, err, IsDefinite(err), want)
		}
	}
	// Connection refused: nothing was sent, so it is definite.
	ts := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	e := newEnv(t)
	e.to.Endpoint = ts.URL + "/x"
	ts.Close()
	s, _ := newSender(e.keys, "https://example.org", slog.New(slog.NewTextHandler(io.Discard, nil)), ts.Client())
	if err := s.SendWith(context.Background(), e.to, []byte("{}"), Options{Alert: true}); err == nil || !IsDefinite(err) {
		t.Errorf("refused connection: %v", err)
	}
	// A timeout is not.
	block := make(chan struct{})
	slow := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-block }))
	defer slow.Close()
	defer close(block)
	e.to.Endpoint = slow.URL + "/x"
	s, _ = newSender(e.keys, "https://example.org", slog.New(slog.NewTextHandler(io.Discard, nil)), slow.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := s.SendWith(ctx, e.to, []byte("{}"), Options{Alert: true}); err == nil || IsDefinite(err) {
		t.Errorf("timeout: %v (definite=%v)", err, IsDefinite(err))
	}
	if !IsDefinite(posts.ErrPushGone) || !IsDefinite(ErrPayloadTooLarge) || IsDefinite(errors.New("x")) {
		t.Error("IsDefinite sentinels")
	}
}

func TestTopicIsStableOpaqueAndKeyed(t *testing.T) {
	key := []byte("test-topic-key-0123456789abcdef-xx")
	id := "0f8fad5b-d9cb-469f-a165-70867728950e"
	a, b := TopicFor(key, id), TopicFor(key, id)
	if a != b || len(a) != 32 || !validTopic(a) {
		t.Fatalf("topic %q %q", a, b)
	}
	if strings.Contains(a, strings.ReplaceAll(id, "-", "")[:8]) || strings.Contains(a, id[:8]) {
		t.Errorf("topic %q contains the id", a)
	}
	if TopicFor(key, "00000000-0000-0000-0000-000000000000") == a {
		t.Error("different posts share a topic")
	}
	if TopicFor([]byte("another-topic-key-0123456789abcdef"), id) == a {
		t.Error("topic does not depend on the key")
	}
}

func TestCellFullAnswers429AndNeverEchoes(t *testing.T) {
	e := newAlertsEnv(t)
	e.store.err = ErrCellFull
	body := goodBody(t)
	rec := e.do("POST", body, "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), body["endpoint"].(string)) {
		t.Error("body echoes the endpoint")
	}
}

func TestIPv6Net48Bucket(t *testing.T) {
	e := newAlertsEnv(t)
	// Different /64s inside one /48: each gets its own per-client bucket, but they
	// share the /48 bucket (4x the client limit).
	ok, limited := 0, 0
	for i := 0; i < regsPerNet48PerHour+10; i++ {
		addr := "[2001:db8:1:" + hex4(i) + "::1]:1000"
		switch rec := e.do("POST", goodBody(t), addr); rec.Code {
		case 204:
			ok++
		case 429:
			limited++
		default:
			t.Fatalf("status %d", rec.Code)
		}
	}
	if ok != regsPerNet48PerHour || limited != 10 {
		t.Errorf("ok %d limited %d, want %d and 10", ok, limited, regsPerNet48PerHour)
	}
	// A different /48 is unaffected.
	if rec := e.do("POST", goodBody(t), "[2001:db8:2::1]:1000"); rec.Code != 204 {
		t.Errorf("other /48: %d", rec.Code)
	}
}

func hex4(i int) string {
	const d = "0123456789abcdef"
	return string([]byte{d[(i>>12)&15], d[(i>>8)&15], d[(i>>4)&15], d[i&15]})
}
