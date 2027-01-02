package posts

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

// ---- fake S3 (in memory, no signature check) ----

type fakeS3 struct {
	mu   sync.Mutex
	objs map[string][]byte
	mod  time.Time
	hang chan struct{} // when set, PUT blocks until it is closed
}

func newFakeS3(t *testing.T) (*fakeS3, *httptest.Server) {
	f := &fakeS3{objs: map[string][]byte{}, mod: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2) // bucket[/key]
	key := ""
	if len(parts) == 2 {
		key = parts[1]
	}
	if r.Method == http.MethodPut && f.hang != nil {
		select {
		case <-f.hang:
		case <-r.Context().Done():
		}
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && key == "":
		type c struct {
			Key          string
			Size         int
			LastModified string
		}
		var res struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []c
		}
		for k, v := range f.objs {
			res.Contents = append(res.Contents, c{k, len(v), f.mod.Format(time.RFC3339)})
		}
		_ = xml.NewEncoder(w).Encode(res)
	case r.Method == http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		f.objs[key] = b
	case r.Method == http.MethodDelete:
		delete(f.objs, key)
		w.WriteHeader(http.StatusNoContent)
	default: // GET, HEAD
		b, ok := f.objs[key]
		if !ok {
			http.Error(w, "<Error><Code>NoSuchKey</Code></Error>", http.StatusNotFound)
			return
		}
		w.Header().Set("Last-Modified", f.mod.Format(http.TimeFormat))
		w.Header().Set("Content-Type", "image/webp")
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(b)
		}
	}
}

func newS3Store(t *testing.T, endpoint string, putTO, opTO time.Duration) *storage.S3 {
	t.Helper()
	s, err := storage.NewS3(storage.Config{Driver: "s3", Endpoint: endpoint, Region: "r", Bucket: "b",
		AccessKey: "k", SecretKey: "s", PutTimeout: putTO, OpTimeout: opTO})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// ---- storage fake that proves no DB transaction is open during a call ----

type txProbe struct {
	storage.Store
	t    *testing.T
	pool *pgxpool.Pool
	app  string

	mu  sync.Mutex
	ops map[string]int
	// onDelete runs inside Delete, after the check (the post row must be gone by then).
	onDelete func(key string)
}

func (p *txProbe) check(op string) {
	p.t.Helper()
	var open int
	err := p.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM pg_stat_activity WHERE application_name = $1 AND state LIKE 'idle in transaction%'`,
		p.app).Scan(&open)
	if err != nil {
		p.t.Errorf("probe query: %v", err)
	}
	if open != 0 {
		p.t.Errorf("storage %s ran while %d DB transaction(s) were open", op, open)
	}
	p.mu.Lock()
	p.ops[op]++
	p.mu.Unlock()
}

func (p *txProbe) Put(ctx context.Context, key string, r io.Reader, size int64, ct string) error {
	p.check("put")
	return p.Store.Put(ctx, key, r, size, ct)
}
func (p *txProbe) Get(ctx context.Context, key string) (io.ReadCloser, storage.Meta, error) {
	p.check("get")
	return p.Store.Get(ctx, key)
}
func (p *txProbe) Delete(ctx context.Context, key string) error {
	p.check("delete")
	if p.onDelete != nil {
		p.onDelete(key)
	}
	return p.Store.Delete(ctx, key)
}
func (p *txProbe) List(ctx context.Context) ([]storage.Object, error) {
	p.check("list")
	return p.Store.List(ctx)
}

// newEnvStore is newEnv with a caller-chosen storage driver and a tagged pool.
func newEnvStore(t *testing.T, mk func(pool *pgxpool.Pool, app string) storage.Store) *env {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	app := fmt.Sprintf("tx-probe-%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["application_name"] = app
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err == nil {
		err = pool.Ping(ctx)
	}
	if err != nil {
		t.Skip("database not available (run make db-up): integration test skipped")
	}
	t.Cleanup(pool.Close)
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name = 'posts'`).Scan(&n); err != nil || n == 0 {
		t.Skip("migrations not applied (run make db-migrate): integration test skipped")
	}
	h := New(pool, mk(pool, app), quiet)
	h.SetChipKey([]byte(testChipKey))
	srv := httptest.NewServer(httpapi.NewRouter(pool, quiet, h.Mount))
	t.Cleanup(srv.Close)
	return &env{t: t, pool: pool, srv: srv, h: h}
}

func TestNoStorageCallInsideTransaction(t *testing.T) {
	var probe *txProbe
	e := newEnvStore(t, func(pool *pgxpool.Pool, app string) storage.Store {
		probe = &txProbe{Store: storage.NewDisk(t.TempDir()), t: t, pool: pool, app: app, ops: map[string]int{}}
		return probe
	})
	two := func() (PostWithToken, []string) {
		var ids []string
		for i := 0; i < 2; i++ {
			code, ref := e.upload(jpegBytes(t))
			if code != http.StatusCreated {
				t.Fatalf("upload: %d", code)
			}
			ids = append(ids, ref.ID)
		}
		p, code := e.create(validPost(ids...))
		if code != http.StatusCreated {
			t.Fatalf("create: %d", code)
		}
		return p, ids
	}

	// Create (reads the photos) and update that drops one (deletes its file).
	p, ids := two()
	if code, b := e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]any{"photo_ids": ids[:1]}); code != 200 {
		t.Fatalf("patch: %d %s", code, b)
	}
	if ok, _ := probe.Store.Exists(context.Background(), ids[1]+".webp"); ok {
		t.Error("dropped photo file still stored")
	}

	// Delete post: the row is already gone (committed) when the file is deleted.
	probe.onDelete = func(key string) {
		var n int
		e.pool.QueryRow(context.Background(), `SELECT count(*) FROM posts WHERE id = $1`, p.ID).Scan(&n)
		if n != 0 {
			t.Errorf("file %s deleted before the post delete was committed", key)
		}
	}
	if code, _ := e.do("DELETE", "/api/v1/posts/"+p.ID, p.ManageToken, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	probe.onDelete = nil

	// Reunite with keep: strips the extra photo.
	q, qids := two()
	if code, b := e.do("POST", "/api/v1/posts/"+q.ID+"/reunite", q.ManageToken, map[string]any{"keep": true}); code != 200 {
		t.Fatalf("reunite: %d %s", code, b)
	}
	if ok, _ := probe.Store.Exists(context.Background(), qids[1]+".webp"); ok {
		t.Error("stripped photo file still stored")
	}

	// Retention sweep.
	r, rids := two()
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE posts SET status = 'expired', created_at = now() - interval '60 days', expires_at = now() - interval '30 days' WHERE id = $1`, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.h.store.SweepRetention(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ok, _ := probe.Store.Exists(context.Background(), rids[0]+".webp"); ok {
		t.Error("retention sweep left the file")
	}

	// Orphan sweep lists and deletes.
	if _, err := e.h.store.SweepOrphanPhotos(context.Background(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"put", "get", "delete", "list"} {
		if probe.ops[op] == 0 {
			t.Errorf("probe saw no %s call", op)
		}
	}
}

// ---- upload deadline ----

func TestS3PutTimeoutIs503AndNotCounted(t *testing.T) {
	f, srv := newFakeS3(t)
	f.hang = make(chan struct{})
	t.Cleanup(func() { close(f.hang) })
	h := &Handler{store: &Store{photos: newS3Store(t, srv.URL, 150*time.Millisecond, time.Second)}, log: quiet, now: time.Now,
		photoLimits: newPhotoLimits(), photoSem: make(chan struct{}, 2), photoWait: 50 * time.Millisecond,
		trusted: defaultTrusted}
	mux := http.NewServeMux()
	h.Mount(mux)
	req := uploadReq(t, jpegBytes(t))
	req.RemoteAddr = "203.0.113.9:1000"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("got %d, retry-after %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	n := 0
	for _, ts := range h.photoLimits.client {
		n += len(ts)
	}
	if n != 0 {
		t.Errorf("timed-out upload counted %d times against the limit", n)
	}
}

// ---- media: Range, ETag, Cache-Control, deleted photo ----

func mediaGet(t *testing.T, e *env, path string, hdr map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func testMedia(t *testing.T, e *env) {
	code, ref := e.upload(jpegBytes(t))
	if code != http.StatusCreated {
		t.Fatalf("upload: %d", code)
	}
	p, code := e.create(validPost(ref.ID))
	if code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	full, body := mediaGet(t, e, ref.URL, nil)
	n := len(body)
	if full.StatusCode != 200 || n < 20 {
		t.Fatalf("full: %d, %d bytes", full.StatusCode, n)
	}
	if got := full.Header.Get("Cache-Control"); got != "public, max-age=300, must-revalidate" {
		t.Errorf("Cache-Control %q", got)
	}
	etag := full.Header.Get("ETag")
	if etag == "" || full.Header.Get("Accept-Ranges") != "bytes" || full.Header.Get("Content-Type") != "image/webp" {
		t.Errorf("etag %q, accept-ranges %q, type %q", etag, full.Header.Get("Accept-Ranges"), full.Header.Get("Content-Type"))
	}

	r, b := mediaGet(t, e, ref.URL, map[string]string{"Range": "bytes=2-9"})
	if r.StatusCode != 206 || r.Header.Get("Content-Range") != fmt.Sprintf("bytes 2-9/%d", n) || string(b) != string(body[2:10]) {
		t.Errorf("range: %d %q %d bytes", r.StatusCode, r.Header.Get("Content-Range"), len(b))
	}
	if r.Header.Get("ETag") != etag {
		t.Errorf("206 ETag %q, want %q", r.Header.Get("ETag"), etag)
	}
	r, b = mediaGet(t, e, ref.URL, map[string]string{"Range": "bytes=10-"})
	if r.StatusCode != 206 || r.Header.Get("Content-Range") != fmt.Sprintf("bytes 10-%d/%d", n-1, n) || string(b) != string(body[10:]) {
		t.Errorf("open-ended: %d %q %d bytes", r.StatusCode, r.Header.Get("Content-Range"), len(b))
	}
	r, _ = mediaGet(t, e, ref.URL, map[string]string{"Range": fmt.Sprintf("bytes=%d-", n+50)})
	if r.StatusCode != 416 || r.Header.Get("Content-Range") != fmt.Sprintf("bytes */%d", n) {
		t.Errorf("invalid range: %d %q", r.StatusCode, r.Header.Get("Content-Range"))
	}
	r, _ = mediaGet(t, e, ref.URL, map[string]string{"If-None-Match": etag})
	if r.StatusCode != 304 {
		t.Errorf("If-None-Match: %d", r.StatusCode)
	}

	if code, _ := e.do("DELETE", "/api/v1/posts/"+p.ID, p.ManageToken, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	r, _ = mediaGet(t, e, ref.URL, map[string]string{"If-None-Match": etag})
	if r.StatusCode != 404 {
		t.Errorf("deleted photo: %d, want 404 (also for a conditional request)", r.StatusCode)
	}
}

func TestMediaDisk(t *testing.T) {
	testMedia(t, newEnvStore(t, func(_ *pgxpool.Pool, _ string) storage.Store { return storage.NewDisk(t.TempDir()) }))
}

func TestMediaS3(t *testing.T) {
	_, srv := newFakeS3(t)
	testMedia(t, newEnvStore(t, func(_ *pgxpool.Pool, _ string) storage.Store {
		return newS3Store(t, srv.URL, 0, 0)
	}))
}
