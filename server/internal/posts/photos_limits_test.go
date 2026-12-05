package posts

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

func photoHandler(t *testing.T) (*Handler, *http.ServeMux) {
	t.Helper()
	h := &Handler{store: &Store{photos: storage.NewDisk(t.TempDir())}, log: quiet, now: time.Now,
		photoLimits: newPhotoLimits(), photoSem: make(chan struct{}, 2), photoWait: 50 * time.Millisecond,
		readSem: make(chan struct{}, maxUploadReads), uploadDir: t.TempDir(), trusted: defaultTrusted}
	mux := http.NewServeMux()
	h.Mount(mux)
	return h, mux
}

func uploadReq(t *testing.T, data []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "cat.jpg")
	fw.Write(data)
	mw.Close()
	req := httptest.NewRequest("POST", "/photos", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestPhotoDecodeIsCappedBySemaphore(t *testing.T) {
	h, mux := photoHandler(t)
	h.SetPhotoConcurrency(1)
	h.photoWait = 30 * time.Millisecond
	data := jpegBytes(t)

	// All slots taken: the upload waits, then gets 503 with Retry-After.
	h.photoSem <- struct{}{}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, uploadReq(t, data))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("got %d, retry-after %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	<-h.photoSem

	// Parallel uploads queue behind the single slot and all succeed.
	h.photoWait = 10 * time.Second
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, uploadReq(t, data))
			codes[i] = rec.Code
		}()
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusCreated {
			t.Errorf("upload %d: got %d", i, c)
		}
	}
	if len(h.photoSem) != 0 {
		t.Errorf("%d slots leaked", len(h.photoSem))
	}
}

func TestPhotoUploadRateLimitPerClient(t *testing.T) {
	h, mux := photoHandler(t)
	h.photoLimits.perClient = 2
	data := jpegBytes(t)
	do := func(remote string) *httptest.ResponseRecorder {
		req := uploadReq(t, data)
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < 2; i++ {
		if rec := do("203.0.113.5:1000"); rec.Code != http.StatusCreated {
			t.Fatalf("upload %d: %d", i, rec.Code)
		}
	}
	if rec := do("203.0.113.5:1001"); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("third upload: %d", rec.Code)
	}
	if rec := do("203.0.113.6:1000"); rec.Code != http.StatusCreated {
		t.Fatalf("other client blocked: %d", rec.Code)
	}
	for k := range h.photoLimits.client {
		if k == "203.0.113.5" || len(k) != 16 {
			t.Errorf("limiter key is not a hash: %q", k)
		}
	}
}

func TestBusy503DoesNotCountAgainstLimit(t *testing.T) {
	h, mux := photoHandler(t)
	h.SetPhotoConcurrency(1)
	h.photoWait = 20 * time.Millisecond
	data := jpegBytes(t)
	do := func() *httptest.ResponseRecorder {
		req := uploadReq(t, data)
		req.RemoteAddr = "203.0.113.5:1000"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	count := func() int {
		n := 0
		for _, ts := range h.photoLimits.client {
			n += len(ts)
		}
		return n
	}
	h.photoSem <- struct{}{}
	for i := 0; i < 3; i++ {
		if rec := do(); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
			t.Fatalf("got %d, retry-after %q", rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	if n := count(); n != 0 {
		t.Fatalf("counter after 503s = %d", n)
	}
	<-h.photoSem
	if rec := do(); rec.Code != http.StatusCreated {
		t.Fatalf("retry: %d", rec.Code)
	}
	if n := count(); n != 1 {
		t.Fatalf("counter after retry = %d, want 1", n)
	}
}

func TestLimiterGroupsIPv6By64(t *testing.T) {
	l := newPhotoLimits()
	key := func(remote string) string {
		req := httptest.NewRequest("POST", "/photos", nil)
		req.RemoteAddr = remote
		return l.clientKey(req, nil)
	}
	if key("[2001:db8:1:2::1]:1") != key("[2001:db8:1:2:ffff::9]:2") {
		t.Error("same /64 must share a key")
	}
	if key("[2001:db8:1:2::1]:1") == key("[2001:db8:1:3::1]:1") {
		t.Error("different /64 must not share a key")
	}
	if key("192.0.2.1:1") == key("192.0.2.2:1") {
		t.Error("IPv4 addresses must stay distinct")
	}
}

func TestLimiterMapIsCapped(t *testing.T) {
	l := newPhotoLimits()
	now := time.Now()
	for i := 0; i < maxLimiterKeys; i++ {
		if !l.allow("photos", "k"+strconv.Itoa(i), now.Add(time.Duration(i)*time.Microsecond)) {
			t.Fatalf("key %d rejected before the cap", i)
		}
	}
	// A full table evicts the oldest key instead of locking out new clients.
	if !l.allow("photos", "overflow", now.Add(time.Second)) { // later than every key
		t.Fatal("new client refused by a full table")
	}
	if len(l.client) > maxLimiterKeys {
		t.Fatalf("map grew to %d", len(l.client))
	}
	if _, ok := l.client["k0"]; ok {
		t.Error("oldest key was not the one evicted")
	}
	if _, ok := l.client["overflow"]; !ok {
		t.Error("new key not recorded")
	}
	if !l.allow("photos", "k1", now) {
		t.Error("known client must still be served")
	}
}

func TestMediaRejectsBadNamesAndTraversal(t *testing.T) {
	srv := noDBRouter()
	for _, name := range []string{
		"..%2f..%2fetc%2fpasswd", "..%2f..%2fetc%2fpasswd.webp", "%2e%2e%2fsecret.webp", "..", "..%5csecret.webp",
		"x.webp", "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000001.png",
		"00000000-0000-4000-8000-000000000001.webp.tmp", "00000000-0000-4000-8000-00000000000G.webp",
		"upload-123.tmp", "%00.webp",
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/media/"+name, nil))
		// The mux may also redirect a path with ".." to its cleaned form; that
		// target is checked by the same handler. Never a 200.
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest && rec.Code != http.StatusTemporaryRedirect {
			t.Errorf("%q: got %d", name, rec.Code)
		}
	}
}

func TestSweepOrphanPhotos(t *testing.T) {
	e := newEnv(t)
	_, ref := e.upload(jpegBytes(t))
	_, kept := e.upload(jpegBytes(t))
	_, fresh := e.upload(jpegBytes(t))
	p, code := e.create(validPost(kept.ID))
	if code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	_ = p
	old := time.Now().Add(-2 * time.Hour)
	tmp := filepath.Join(e.dir, "upload-stale.tmp")
	if err := os.WriteFile(tmp, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(e.dir, "notes.txt")
	if err := os.WriteFile(unrelated, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{
		filepath.Join(e.dir, ref.ID+".webp"), filepath.Join(e.dir, kept.ID+".webp"), tmp, unrelated,
	} {
		if err := os.Chtimes(f, old, old); err != nil {
			t.Fatal(err)
		}
	}

	n, err := e.h.store.SweepOrphanPhotos(t.Context(), time.Now().Add(-OrphanPhotoAge))
	if err != nil || n != 2 {
		t.Fatalf("swept %d, err %v", n, err)
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	if exists(filepath.Join(e.dir, ref.ID+".webp")) || exists(tmp) {
		t.Error("old orphan not deleted")
	}
	if !exists(filepath.Join(e.dir, kept.ID+".webp")) {
		t.Error("attached photo deleted")
	}
	if !exists(filepath.Join(e.dir, fresh.ID+".webp")) {
		t.Error("recent upload deleted")
	}
	if !exists(unrelated) {
		t.Error("unrelated file deleted")
	}
}
