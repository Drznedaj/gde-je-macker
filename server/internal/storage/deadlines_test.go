package storage

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// hangingS3 answers nothing until the client gives up or the test ends.
func hangingS3(t *testing.T, putTO, opTO time.Duration) *S3 {
	t.Helper()
	done := make(chan struct{})
	srv := newFake(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done:
		}
	})
	t.Cleanup(func() { close(done); srv.Close() })
	s, err := NewS3(Config{Endpoint: srv.URL, Region: "r", Bucket: "b", AccessKey: "k", SecretKey: "s",
		PutTimeout: putTO, OpTimeout: opTO})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestS3RequestsHaveDeadlines(t *testing.T) {
	s := hangingS3(t, 100*time.Millisecond, 100*time.Millisecond)
	ctx := context.Background()
	check := func(name string, err error, start time.Time) {
		t.Helper()
		if !IsTimeout(err) {
			t.Errorf("%s: got %v, want a timeout", name, err)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("%s took %v", name, d)
		}
	}
	start := time.Now()
	check("put", s.Put(ctx, "a.webp", strings.NewReader("xx"), 2, "image/webp"), start)
	start = time.Now()
	_, _, err := s.Get(ctx, "a.webp")
	check("get", err, start)
	start = time.Now()
	check("delete", s.Delete(ctx, "a.webp"), start)
	start = time.Now()
	_, err = s.List(ctx)
	check("list", err, start)
	start = time.Now()
	_, err = s.Stat(ctx, "a.webp")
	check("stat", err, start)
}

func TestS3GetDeadlineCoversBody(t *testing.T) {
	// Headers arrive, the body stalls: reading must fail at the deadline.
	done := make(chan struct{})
	srv := newFake(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-done:
		}
	})
	t.Cleanup(func() { close(done); srv.Close() })
	s, _ := NewS3(Config{Endpoint: srv.URL, Region: "r", Bucket: "b", AccessKey: "k", SecretKey: "s", OpTimeout: 150 * time.Millisecond})
	rc, _, err := s.Get(context.Background(), "a.webp")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	buf := make([]byte, 10)
	if _, err := rc.Read(buf); !IsTimeout(err) {
		t.Errorf("stalled body gave %v, want a timeout", err)
	}
}

func TestS3DefaultDeadlines(t *testing.T) {
	s, err := NewS3(Config{Endpoint: "http://127.0.0.1:1", Region: "r", Bucket: "b", AccessKey: "k", SecretKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if s.putTO != 30*time.Second || s.otherTO != 10*time.Second {
		t.Errorf("defaults: put %v, other %v", s.putTO, s.otherTO)
	}
}

func TestLoadConfigTimeouts(t *testing.T) {
	env := map[string]string{"PHOTO_STORAGE": "s3", "S3_ENDPOINT": "h", "S3_REGION": "r", "S3_BUCKET": "b",
		"S3_ACCESS_KEY": "k", "S3_SECRET_KEY": "s"}
	look := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	c, err := LoadConfig(look, "")
	if err != nil || c.PutTimeout != 0 || c.OpTimeout != 0 {
		t.Fatalf("unset: %+v %v", c, err)
	}
	env["S3_PUT_TIMEOUT"], env["S3_TIMEOUT"] = "45s", "3s"
	c, err = LoadConfig(look, "")
	if err != nil || c.PutTimeout != 45*time.Second || c.OpTimeout != 3*time.Second {
		t.Fatalf("set: %+v %v", c, err)
	}
	for _, bad := range []string{"abc", "-1s", "0"} {
		env["S3_TIMEOUT"] = bad
		if _, err := LoadConfig(look, ""); err == nil {
			t.Errorf("S3_TIMEOUT=%q accepted", bad)
		}
	}
}
