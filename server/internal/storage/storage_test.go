package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// contract runs against every driver.
func contract(t *testing.T, st Store) {
	ctx := context.Background()
	data := []byte("RIFF....WEBPfake-photo-bytes")

	if ok, err := st.Exists(ctx, "a.webp"); err != nil || ok {
		t.Fatalf("Exists on empty store: %v, %v", ok, err)
	}
	if _, _, err := st.Get(ctx, "a.webp"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing: %v", err)
	}
	if _, err := st.Stat(ctx, "a.webp"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Stat missing: %v", err)
	}
	if err := st.Delete(ctx, "a.webp"); err != nil {
		t.Fatalf("Delete missing must succeed: %v", err)
	}

	if err := st.Put(ctx, "a.webp", bytes.NewReader(data), int64(len(data)), "image/webp"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if ok, err := st.Exists(ctx, "a.webp"); err != nil || !ok {
		t.Fatalf("Exists after Put: %v, %v", ok, err)
	}
	rc, meta, err := st.Get(ctx, "a.webp")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, data) || meta.Size != int64(len(data)) {
		t.Fatalf("Get returned %q, size %d", got, meta.Size)
	}
	if meta.ContentType != "image/webp" {
		t.Errorf("content type %q", meta.ContentType)
	}
	if d := time.Since(meta.ModTime); meta.ModTime.IsZero() || d > time.Hour || d < -time.Hour {
		t.Errorf("mod time %v", meta.ModTime)
	}
	if m, err := st.Stat(ctx, "a.webp"); err != nil || m.Size != int64(len(data)) {
		t.Errorf("Stat: %+v, %v", m, err)
	}

	// Overwrite.
	if err := st.Put(ctx, "a.webp", strings.NewReader("new"), 3, "image/webp"); err != nil {
		t.Fatal(err)
	}
	rc, _, _ = st.Get(ctx, "a.webp")
	got, _ = io.ReadAll(rc)
	rc.Close()
	if string(got) != "new" {
		t.Errorf("overwrite: %q", got)
	}

	// Size mismatch is rejected and leaves nothing behind.
	if err := st.Put(ctx, "b.webp", strings.NewReader("abcdef"), 3, "image/webp"); err == nil {
		t.Error("Put with wrong size succeeded")
	}
	if ok, _ := st.Exists(ctx, "b.webp"); ok {
		t.Error("failed Put left an object")
	}

	// Bad keys.
	for _, k := range []string{"", "..", "a/b.webp", "../x", `a\b`} {
		if err := st.Put(ctx, k, strings.NewReader("x"), 1, "image/webp"); err == nil {
			t.Errorf("Put accepted key %q", k)
		}
		if _, _, err := st.Get(ctx, k); err == nil {
			t.Errorf("Get accepted key %q", k)
		}
	}

	// A key that needs escaping round-trips (signature covers the encoding).
	odd := "w x$y+z~.webp"
	if err := st.Put(ctx, odd, strings.NewReader("odd"), 3, "image/webp"); err != nil {
		t.Fatalf("Put odd key: %v", err)
	}
	if ok, err := st.Exists(ctx, odd); err != nil || !ok {
		t.Fatalf("odd key exists: %v %v", ok, err)
	}

	list, err := st.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, o := range list {
		keys[o.Key] = true
	}
	if !keys["a.webp"] || !keys[odd] || len(keys) != 2 {
		t.Errorf("List = %v", keys)
	}

	for _, k := range []string{"a.webp", odd} {
		if err := st.Delete(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	if ok, _ := st.Exists(ctx, "a.webp"); ok {
		t.Error("still exists after Delete")
	}
	if list, _ := st.List(ctx); len(list) != 0 {
		t.Errorf("List after delete: %v", list)
	}
}

func TestDiskContract(t *testing.T) {
	contract(t, NewDisk(t.TempDir()))
}

func TestDiskRejectsTraversalOnDelete(t *testing.T) {
	d := NewDisk(t.TempDir())
	if err := d.Delete(context.Background(), "../x"); err == nil {
		t.Error("Delete accepted ../x")
	}
}

// minioConfig is the docker-compose.minio.yml service.
func minioConfig() Config {
	get := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return def
	}
	return Config{
		Driver:    "s3",
		Endpoint:  get("S3_TEST_ENDPOINT", "http://127.0.0.1:9000"),
		Region:    "us-east-1",
		AccessKey: get("S3_TEST_ACCESS_KEY", "minioadmin"),
		SecretKey: get("S3_TEST_SECRET_KEY", "minioadmin"),
	}
}

func TestS3Contract(t *testing.T) {
	c := minioConfig()
	host := strings.TrimPrefix(strings.TrimPrefix(c.Endpoint, "http://"), "https://")
	conn, err := net.DialTimeout("tcp", host, time.Second)
	if err != nil {
		t.Skipf("MinIO not running at %s (docker compose -f docker-compose.minio.yml up -d): s3 contract test skipped", c.Endpoint)
	}
	conn.Close()

	b := make([]byte, 6)
	rand.Read(b)
	c.Bucket = "test-" + hex.EncodeToString(b)
	s, err := NewS3(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.bucketOp(ctx, http.MethodPut); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	t.Cleanup(func() {
		objs, _ := s.List(ctx)
		for _, o := range objs {
			s.Delete(ctx, o.Key)
		}
		s.bucketOp(ctx, http.MethodDelete)
	})
	contract(t, s)
}

func (s *S3) bucketOp(ctx context.Context, method string) error {
	req, err := s.newRequest(ctx, method, "", nil, nil)
	if err != nil {
		return err
	}
	resp, err := s.do(req, emptySHA)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return apiError("bucket", resp)
	}
	return nil
}

func TestS3GetMissingAgainstFakeServer(t *testing.T) {
	// A server error must surface as an error, not as "not found".
	srv := newFake(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) })
	defer srv.Close()
	s, err := NewS3(Config{Endpoint: srv.URL, Region: "r", Bucket: "b", AccessKey: "k", SecretKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(context.Background(), "a.webp"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("500 gave %v", err)
	}
	if err := s.Delete(context.Background(), "a.webp"); err == nil {
		t.Error("Delete swallowed a 500")
	}
}

func TestLoadConfig(t *testing.T) {
	look := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	c, err := LoadConfig(look(nil), "./photos")
	if err != nil || c.Driver != "disk" || c.Dir != "./photos" {
		t.Fatalf("default: %+v %v", c, err)
	}
	if _, err := LoadConfig(look(map[string]string{"PHOTO_STORAGE": "ftp"}), "x"); err == nil {
		t.Error("bad driver accepted")
	}
	_, err = LoadConfig(look(map[string]string{"PHOTO_STORAGE": "s3", "S3_ENDPOINT": "e", "S3_SECRET_KEY": "TOPSECRET"}), "x")
	if err == nil {
		t.Fatal("incomplete s3 config accepted")
	}
	for _, want := range []string{"S3_REGION", "S3_BUCKET", "S3_ACCESS_KEY"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
	if strings.Contains(err.Error(), "TOPSECRET") || strings.Contains(err.Error(), "S3_ENDPOINT") {
		t.Errorf("error leaks or misreports: %q", err)
	}
	full := map[string]string{"PHOTO_STORAGE": "S3", "S3_ENDPOINT": "fsn1.your-objectstorage.com", "S3_REGION": "fsn1",
		"S3_BUCKET": "b", "S3_ACCESS_KEY": "a", "S3_SECRET_KEY": "s"}
	c, err = LoadConfig(look(full), "x")
	if err != nil || c.Driver != "s3" {
		t.Fatalf("full: %+v %v", c, err)
	}
	st, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	if s3, ok := st.(*S3); !ok || s3.base.String() != "https://fsn1.your-objectstorage.com" {
		t.Errorf("driver %T", st)
	}
}

func TestLoadConfigRefusesPlainHTTP(t *testing.T) {
	base := map[string]string{"PHOTO_STORAGE": "s3", "S3_ENDPOINT": "http://127.0.0.1:9000", "S3_REGION": "r",
		"S3_BUCKET": "b", "S3_ACCESS_KEY": "a", "S3_SECRET_KEY": "TOPSECRET"}
	with := func(env string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			if k == "ENV" && env != "" {
				return env, true
			}
			v, ok := base[k]
			return v, ok
		}
	}
	for _, env := range []string{"", "production", "dryrun", "staging"} {
		_, err := LoadConfig(with(env), "x")
		if err == nil || strings.Contains(err.Error(), "TOPSECRET") {
			t.Errorf("ENV=%q: http endpoint accepted or error leaks: %v", env, err)
		}
	}
	for _, env := range []string{"development", "test"} {
		if _, err := LoadConfig(with(env), "x"); err != nil {
			t.Errorf("ENV=%s: %v", env, err)
		}
	}
	base["S3_ENDPOINT"] = "https://s3.example.test"
	if _, err := LoadConfig(with("production"), "x"); err != nil {
		t.Errorf("https in production: %v", err)
	}
}

func TestEndpointValidation(t *testing.T) {
	for _, ep := range []string{"https://h.example/path", "ftp://h", "https://u:p@h", "https://h?x=1"} {
		if _, err := NewS3(Config{Endpoint: ep, Region: "r", Bucket: "b", AccessKey: "k", SecretKey: "s"}); err == nil {
			t.Errorf("endpoint %q accepted", ep)
		}
	}
}
