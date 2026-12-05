package posts

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Story 062: manage-token check, owner-push allowlist, upload spool directory.

func TestManageCheck(t *testing.T) {
	e := newEnv(t)
	p := e.newPost()
	e.msg(p.ID, "hej")
	path := "/api/v1/posts/" + p.ID + "/manage"

	if c, _ := e.do("GET", path, p.ManageToken, nil); c != 204 {
		t.Fatalf("valid token: %d, want 204", c)
	}
	// No side effects: the message stays unread.
	var unread int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM post_messages WHERE post_id = $1 AND read_at IS NULL`, p.ID).Scan(&unread)
	if unread != 1 {
		t.Errorf("manage check marked messages read (%d unread)", unread)
	}
	for name, tok := range map[string]string{"none": "", "wrong": strings.Repeat("a", 43), "slash": "a/b", "encoded": "%2F"} {
		if c, b := e.do("GET", path, tok, nil); c != 401 || strings.Contains(string(b), tok+"\"") && tok != "" {
			t.Errorf("%s token: %d %s, want 401", name, c, b)
		}
	}
	if c, _ := e.do("GET", "/api/v1/posts/"+otherUUID+"/manage", p.ManageToken, nil); c != 401 {
		t.Errorf("unknown post: %d, want 401", c)
	}
}

func TestManageCheckIsRateLimited(t *testing.T) {
	e := newEnv(t)
	e.h.manageLim = newManageCheckLimits()
	p := e.newPost()
	path := "/api/v1/posts/" + p.ID + "/manage"
	for i := 0; i < manageChecksPerHour; i++ {
		if c, _ := e.do("GET", path, "wrong", nil); c != 401 {
			t.Fatalf("check %d: %d", i, c)
		}
	}
	if c, _ := e.do("GET", path, p.ManageToken, nil); c != 429 {
		t.Errorf("check over the limit: %d, want 429", c)
	}
}

func TestOwnerPushChecksAllowlistOnSave(t *testing.T) {
	e := newEnv(t)
	e.h.SetEndpointCheck(func(ep string) bool { return strings.HasPrefix(ep, "https://fcm.googleapis.com/") })
	p := e.newPost()
	path := "/api/v1/posts/" + p.ID + "/owner-push"
	bad := map[string]string{"transport": "webpush", "endpoint": "https://evil.example.com/secret-endpoint", "p256dh": "a", "auth": "b"}
	c, b := e.do("PUT", path, p.ManageToken, bad)
	if c != 400 || strings.Contains(string(b), "evil.example.com") || strings.Contains(string(b), "secret-endpoint") {
		t.Errorf("off-list endpoint: %d %s, want 400 without an echo", c, b)
	}
	ok := map[string]string{"transport": "webpush", "endpoint": "https://fcm.googleapis.com/wp/abc", "p256dh": "a", "auth": "b"}
	if c, _ := e.do("PUT", path, p.ManageToken, ok); c != 204 {
		t.Errorf("allowed endpoint: %d, want 204", c)
	}
	// fcm tokens are not URLs: the host allowlist does not apply.
	if c, _ := e.do("PUT", path, p.ManageToken, map[string]string{"transport": "fcm", "endpoint": "tok"}); c != 204 {
		t.Errorf("fcm token: %d, want 204", c)
	}
}

func TestSweepOwnerPush(t *testing.T) {
	e := newEnv(t)
	good, bad, tok := e.newPost(), e.newPost(), e.newPost()
	tag := "https://sweep-" + good.ID + ".example.com/"
	put := func(p PostWithToken, transport, endpoint string) {
		_, err := e.pool.Exec(context.Background(), `INSERT INTO post_owner_push (post_id, transport, endpoint, p256dh, auth)
			VALUES ($1, $2, $3, 'p', 'a')`, p.ID, transport, endpoint)
		if err != nil {
			t.Fatal(err)
		}
	}
	put(good, "webpush", tag+"ok")
	put(bad, "webpush", tag+"bad")
	put(tok, "fcm", "not-a-url-token")
	n, err := e.h.store.sweepOwnerPush(context.Background(), func(ep string) bool { return strings.HasSuffix(ep, "/ok") }, tag)
	if err != nil || n != 1 {
		t.Fatalf("sweep removed %d (%v), want 1", n, err)
	}
	if count(e, "post_owner_push", good.ID) != 1 || count(e, "post_owner_push", bad.ID) != 0 {
		t.Error("sweep kept the wrong rows")
	}
	if e.h.endpointOK == nil {
		if n, err := e.h.SweepOwnerPush(context.Background()); n != 0 || err != nil {
			t.Errorf("sweep without an allowlist must do nothing: %d %v", n, err)
		}
	}
}

func TestUploadDirRefusesForeignOrSymlink(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	fixed := filepath.Join(os.TempDir(), uploadDirName)

	// A symlink in the shared temp dir is never followed or wiped.
	target := t.TempDir()
	keep := filepath.Join(target, "keep.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, fixed); err != nil {
		t.Fatal(err)
	}
	if err := resetUploadDir(fixed); err == nil {
		t.Fatal("a symlinked spool directory was accepted")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("the symlink target was touched")
	}
	h := New(nil, nil, quiet)
	if h.uploadDir == fixed {
		t.Error("handler used the symlinked directory")
	}
	if st, err := os.Stat(h.uploadDir); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		t.Errorf("fallback directory not private: %v %v", st, err)
	}
	os.Remove(fixed)

	// A fresh directory is mode 0700, whatever the umask; a loose existing one is tightened.
	if err := os.Mkdir(fixed, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := resetUploadDir(fixed); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(fixed); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("spool directory mode: %v %v", st, err)
	}
	// A plain file with that name is refused too.
	os.Remove(fixed)
	if err := os.WriteFile(fixed, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := resetUploadDir(fixed); err == nil {
		t.Error("a regular file was accepted as the spool directory")
	}
}

func TestSpoolErrorGivesBackLimiterSlot(t *testing.T) {
	h := New(nil, nil, quiet)
	h.trusted = defaultTrusted
	mux := http.NewServeMux()
	h.Mount(mux)
	// A multipart body with no "file" part: not a size problem, so the slot comes back.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("note", "no file here")
	mw.Close()
	for i := 0; i < photosPerClient+5; i++ {
		req := httptest.NewRequest("POST", "/photos", bytes.NewReader(buf.Bytes()))
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.RemoteAddr = "203.0.113.9:1000"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("request %d: %d, want 415 every time (the slot is given back)", i, rec.Code)
		}
	}
}

func TestUploadDirRecreatedSafelyAndFailsClosed(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	h := New(nil, nil, quiet)
	dir := h.uploadDir
	// Wiped under us: recreated, mode 0700, through the checks.
	os.RemoveAll(dir)
	req := func() *http.Request {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", "a.jpg")
		fw.Write([]byte("not a jpeg"))
		mw.Close()
		r := httptest.NewRequest("POST", "/photos", &buf)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		return r
	}
	f, err := h.spoolUpload(req())
	if err != nil {
		t.Fatalf("recreate: %v", err)
	}
	f.Close()
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("recreated dir: %v %v", st, err)
	}
	// Replaced by a symlink: refused, the target is not written to.
	target := t.TempDir()
	os.RemoveAll(dir)
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := h.spoolUpload(req()); err == nil {
		t.Error("spooled through a symlink")
	}
	if es, _ := os.ReadDir(target); len(es) != 0 {
		t.Error("a file was written through the symlink")
	}
	// No usable directory at all: fail closed.
	os.Remove(dir)
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	if d, err := privateUploadDir(filepath.Join(os.TempDir(), uploadDirName)); d != "" || err == nil {
		t.Errorf("privateUploadDir = %q, %v; want fail closed", d, err)
	}
	h2 := &Handler{log: quiet, now: time.Now, uploadOff: true, trusted: defaultTrusted}
	mux := http.NewServeMux()
	h2.Mount(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req())
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("upload without a spool dir: %d, want 503", rec.Code)
	}
}
