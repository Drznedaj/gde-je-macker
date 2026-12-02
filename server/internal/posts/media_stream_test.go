package posts

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

const streamID = "0b8f2a64-5c3e-4d57-9a41-7e2d1c9b6f30"

// discardWriter counts bytes without buffering them (httptest.ResponseRecorder
// would hold the whole body and hide any allocation by the handler).
type discardWriter struct {
	h    http.Header
	code int
	n    int64
}

func (d *discardWriter) Header() http.Header { return d.h }
func (d *discardWriter) WriteHeader(c int)   { d.code = c }
func (d *discardWriter) Write(p []byte) (int, error) {
	if d.code == 0 {
		d.code = 200
	}
	d.n += int64(len(p))
	return len(p), nil
}

func mediaHandler(st storage.Store) *Handler {
	h := &Handler{store: &Store{photos: st}, log: quiet, now: time.Now, mediaWait: 50 * time.Millisecond}
	h.SetMediaConcurrency(4)
	return h
}

func streamTo(h *Handler, hdr map[string]string) (*httptest.ResponseRecorder, *http.Request) {
	req := httptest.NewRequest("GET", "/media/"+streamID+".webp", nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return httptest.NewRecorder(), req
}

// blockingStore blocks Open until release is closed and reports when it is entered.
type blockingStore struct {
	storage.Store
	entered chan struct{}
	release chan struct{}
}

func (b *blockingStore) Open(ctx context.Context, key string) (io.ReadSeekCloser, storage.Meta, error) {
	b.entered <- struct{}{}
	<-b.release
	return b.Store.Open(ctx, key)
}

func TestMediaSemaphoreSecondRequestGets503(t *testing.T) {
	disk := storage.NewDisk(t.TempDir())
	if err := disk.Put(context.Background(), streamID+".webp", strings.NewReader("hello"), 5, ""); err != nil {
		t.Fatal(err)
	}
	b := &blockingStore{Store: disk, entered: make(chan struct{}, 2), release: make(chan struct{})}
	h := mediaHandler(b)
	h.SetMediaConcurrency(1)

	done := make(chan int)
	go func() {
		rec, req := streamTo(h, nil)
		h.streamPhoto(rec, req, streamID)
		done <- rec.Code
	}()
	<-b.entered // the first request holds the only slot

	rec, req := streamTo(h, nil)
	h.streamPhoto(rec, req, streamID)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("second request: %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}

	close(b.release)
	if code := <-done; code != 200 {
		t.Errorf("first request: %d", code)
	}
	// The slot is free again.
	rec, req = streamTo(h, nil)
	h.streamPhoto(rec, req, streamID)
	if rec.Code != 200 {
		t.Errorf("after release: %d", rec.Code)
	}
}

func TestMediaMaxConcurrentEnv(t *testing.T) {
	t.Setenv("MEDIA_MAX_CONCURRENT", "7")
	if n := cap(New(nil, storage.NewDisk(t.TempDir()), quiet).mediaSem); n != 7 {
		t.Errorf("cap %d, want 7", n)
	}
	t.Setenv("MEDIA_MAX_CONCURRENT", "zero")
	if n := cap(New(nil, storage.NewDisk(t.TempDir()), quiet).mediaSem); n != defaultMediaConcurrency {
		t.Errorf("cap %d, want default %d", n, defaultMediaConcurrency)
	}
}

// rangeS3 is a minimal S3 that honours Range and records the Range headers of GETs.
type rangeS3 struct {
	mu     sync.Mutex
	body   []byte
	ranges []string
}

func (f *rangeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		f.mu.Lock()
		f.ranges = append(f.ranges, r.Header.Get("Range"))
		f.mu.Unlock()
	}
	w.Header().Set("Content-Type", "image/webp")
	http.ServeContent(w, r, "", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), bytes.NewReader(f.body))
}

func bigBody(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * 31)
	}
	return b
}

func newStreamStores(t *testing.T, body []byte) (disk, s3 storage.Store, f *rangeS3) {
	t.Helper()
	d := storage.NewDisk(t.TempDir())
	if err := d.Put(context.Background(), streamID+".webp", bytes.NewReader(body), int64(len(body)), ""); err != nil {
		t.Fatal(err)
	}
	f = &rangeS3{body: body}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s, err := storage.NewS3(storage.Config{Driver: "s3", Endpoint: srv.URL, Region: "r", Bucket: "b", AccessKey: "k", SecretKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	return d, s, f
}

func TestMediaRangeStreams(t *testing.T) {
	body := bigBody(1 << 20)
	disk, s3, f := newStreamStores(t, body)
	for name, st := range map[string]storage.Store{"disk": disk, "s3": s3} {
		t.Run(name, func(t *testing.T) {
			h := mediaHandler(st)
			rec, req := streamTo(h, map[string]string{"Range": "bytes=1000-1999"})
			h.streamPhoto(rec, req, streamID)
			if rec.Code != 206 || rec.Header().Get("Content-Range") != fmt.Sprintf("bytes 1000-1999/%d", len(body)) ||
				!bytes.Equal(rec.Body.Bytes(), body[1000:2000]) {
				t.Errorf("range: %d %q %d bytes", rec.Code, rec.Header().Get("Content-Range"), rec.Body.Len())
			}
			rec, req = streamTo(h, map[string]string{"Range": fmt.Sprintf("bytes=%d-", len(body)+5)})
			h.streamPhoto(rec, req, streamID)
			if rec.Code != 416 {
				t.Errorf("invalid range: %d", rec.Code)
			}
			rec, req = streamTo(h, nil)
			h.streamPhoto(rec, req, streamID)
			if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), body) || rec.Header().Get("ETag") == "" {
				t.Errorf("full: %d, %d bytes", rec.Code, rec.Body.Len())
			}
		})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.ranges) == 0 || f.ranges[0] != "bytes=1000-" {
		t.Errorf("S3 saw Range headers %q, want the first to be bytes=1000-", f.ranges)
	}
}

func TestMediaMissingObjectIs404(t *testing.T) {
	h := mediaHandler(storage.NewDisk(t.TempDir()))
	rec, req := streamTo(h, nil)
	h.streamPhoto(rec, req, streamID)
	if rec.Code != 404 {
		t.Errorf("missing: %d", rec.Code)
	}
}

func TestMediaStreamingDoesNotBufferObject(t *testing.T) {
	const size = 5 << 20
	body := bigBody(size)
	disk, s3, _ := newStreamStores(t, body)
	for name, st := range map[string]storage.Store{"disk": disk, "s3": s3} {
		t.Run(name, func(t *testing.T) {
			h := mediaHandler(st)
			_, req := streamTo(h, nil)
			w := &discardWriter{h: http.Header{}}
			h.streamPhoto(w, req, streamID) // warm up (connections, pools)
			w = &discardWriter{h: http.Header{}}
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			h.streamPhoto(w, req, streamID)
			runtime.ReadMemStats(&after)
			if w.code != 200 || w.n != size {
				t.Fatalf("served %d, %d bytes", w.code, w.n)
			}
			if got := after.TotalAlloc - before.TotalAlloc; got > size/4 {
				t.Errorf("allocated %d bytes serving a %d byte object", got, size)
			}
		})
	}
}
