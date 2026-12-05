package posts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func reqFrom(remote string) *http.Request {
	r := httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = remote
	return r
}

func TestCreateLimitPerClientHourAndDay(t *testing.T) {
	c := newCreateLimits()
	now := time.Now()
	r := reqFrom("203.0.113.5:1")
	for i := 0; i < createPerHour; i++ { // under and at the limit
		if _, ok := c.allow(r, nil, now); !ok {
			t.Fatalf("post %d refused", i+1)
		}
	}
	if retry, ok := c.allow(r, nil, now); ok || retry != "3600" { // over
		t.Fatalf("6th post: ok=%v retry=%q", ok, retry)
	}
	if _, ok := c.allow(reqFrom("203.0.113.6:1"), nil, now); !ok {
		t.Error("another client must not be blocked")
	}
	// Daily cap: 5 per hour for 4 hours is 20; the next hour is over the day.
	for h := 1; h < 4; h++ {
		for i := 0; i < createPerHour; i++ {
			if _, ok := c.allow(r, nil, now.Add(time.Duration(h)*time.Hour+time.Minute)); !ok {
				t.Fatalf("hour %d post %d refused", h, i+1)
			}
		}
	}
	if retry, ok := c.allow(r, nil, now.Add(4*time.Hour+time.Minute)); ok || retry != "86400" {
		t.Fatalf("21st post in a day: ok=%v retry=%q", ok, retry)
	}
	// A refusal by the day limit must not eat the hour budget of the next day.
	if _, ok := c.allow(r, nil, now.Add(25*time.Hour)); !ok {
		t.Error("limit must reset after the window")
	}
}

func TestCreateGlobalCap(t *testing.T) {
	c := newCreateLimits()
	now := time.Now()
	for i := 0; i < createGlobal; i++ {
		r := reqFrom(fmt.Sprintf("10.%d.%d.1:1", i/250, i%250))
		if _, ok := c.allow(r, nil, now); !ok {
			t.Fatalf("post %d refused before the global cap", i+1)
		}
	}
	retry, ok := c.allow(reqFrom("198.51.100.1:1"), nil, now)
	if ok || retry == "" {
		t.Fatalf("over the global cap: ok=%v retry=%q", ok, retry)
	}
	// The refused request gave its client slot back.
	if n := len(c.hour.client[c.hour.clientKey(reqFrom("198.51.100.1:1"), nil)]); n != 0 {
		t.Errorf("refused request still counted: %d", n)
	}
	if _, ok := c.allow(reqFrom("198.51.100.1:1"), nil, now.Add(time.Hour+time.Second)); !ok {
		t.Error("global cap must reset after an hour")
	}
}

func TestCreateOverLimitIs429AndStoresNothing(t *testing.T) {
	h := &Handler{log: quiet, now: time.Now, trusted: defaultTrusted, createLim: newCreateLimits()} // nil store: any DB access panics
	mux := http.NewServeMux()
	h.Mount(mux)
	r0 := reqFrom("203.0.113.9:1")
	for i := 0; i < createPerHour; i++ {
		h.createLim.allow(r0, nil, time.Now())
	}
	b, _ := json.Marshal(validPost())
	req := httptest.NewRequest("POST", "/posts", bytes.NewReader(b))
	req.RemoteAddr = "203.0.113.9:2"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("got %d, retry-after %q", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestIPv6Subnet48Bucket(t *testing.T) {
	l := newMsgLimits()
	l.perClient = 2
	a1, a48 := l.clientKeys(reqFrom("[2001:db8:1:1::1]:1"), nil)
	b1, b48 := l.clientKeys(reqFrom("[2001:db8:1:2::1]:1"), nil)
	_, c48 := l.clientKeys(reqFrom("[2001:db8:2:1::1]:1"), nil)
	if a1 == b1 || a48 != b48 || a48 == c48 || a48 == "" {
		t.Fatalf("grouping wrong: %s %s / %s %s / %s", a1, a48, b1, b48, c48)
	}
	if _, k48 := l.clientKeys(reqFrom("192.0.2.1:1"), nil); k48 != "" {
		t.Error("IPv4 must have no /48 bucket")
	}
	now := time.Now()
	// 8 = 4 x the per-client limit of 2, spread over different /64s of one /48.
	for i := 0; i < 2*subnet48Factor; i++ {
		k64, k48 := l.clientKeys(reqFrom(fmt.Sprintf("[2001:db8:1:%x::1]:1", i+1)), nil)
		if !l.allowK("p", k64, k48, now) {
			t.Fatalf("request %d refused before the /48 limit", i+1)
		}
	}
	k64, k48 := l.clientKeys(reqFrom("[2001:db8:1:ff::1]:1"), nil)
	if l.allowK("p", k64, k48, now) {
		t.Fatal("/48 bucket not enforced")
	}
	if n := len(l.client[k64]); n != 0 {
		t.Errorf("refused request was counted for the /64: %d", n)
	}
	k64, k48 = l.clientKeys(reqFrom("[2001:db8:9:1::1]:1"), nil)
	if !l.allowK("p", k64, k48, now) {
		t.Error("another /48 must not be affected")
	}
}

func TestEditLimitPerPostPerDay(t *testing.T) {
	l := newEditLimits()
	now := time.Now()
	for i := 0; i < editsPerPostDay; i++ {
		if !l.allow("p1", "-", now) {
			t.Fatalf("edit %d refused", i+1)
		}
	}
	if l.allow("p1", "-", now) {
		t.Error("11th edit must be refused")
	}
	if !l.allow("p2", "-", now) {
		t.Error("another post must not be affected")
	}
	if !l.allow("p1", "-", now.Add(25*time.Hour)) {
		t.Error("limit must reset after a day")
	}
	// Handler level: 429 with Retry-After.
	h := &Handler{now: func() time.Time { return now }, editLim: newEditLimits()}
	for i := 0; i < editsPerPostDay; i++ {
		h.editLim.allow("p3", "-", now)
	}
	rec := httptest.NewRecorder()
	if h.allowEdit(rec, "p3") || rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("got %d", rec.Code)
	}
}

func TestMessagesPerPostCapIs60(t *testing.T) {
	l := newMsgLimits()
	now := time.Now()
	for i := 0; i < 60; i++ {
		if !l.allow("p", fmt.Sprintf("c%d", i), now) {
			t.Fatalf("message %d refused", i+1)
		}
	}
	if l.allow("p", "new", now) {
		t.Error("61st message on a post must be refused")
	}
}

func TestPhotoCheapChecksDoNotTakeALimiterSlot(t *testing.T) {
	h, mux := photoHandler(t)
	slots := func() int {
		n := 0
		for _, ts := range h.photoLimits.client {
			n += len(ts)
		}
		return n
	}
	req := httptest.NewRequest("POST", "/photos", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType || slots() != 0 {
		t.Fatalf("bad content type: %d, slots %d", rec.Code, slots())
	}
	req = httptest.NewRequest("POST", "/photos", strings.NewReader("x"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	req.ContentLength = 1 << 30
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || slots() != 0 {
		t.Fatalf("big content length: %d, slots %d", rec.Code, slots())
	}
}

func TestStalledUploadBodiesDoNotTakeSlots(t *testing.T) {
	h, mux := photoHandler(t)
	h.SetPhotoConcurrency(4)
	h.photoLimits.perClient = 100
	srv := httptest.NewServer(mux)
	defer srv.Close()
	var pipes []*io.PipeWriter
	defer func() {
		for _, pw := range pipes {
			pw.Close()
		}
	}()
	for i := 0; i < 4; i++ {
		pr, pw := io.Pipe()
		pipes = append(pipes, pw)
		req, _ := http.NewRequest("POST", srv.URL+"/photos", pr)
		req.Header.Set("Content-Type", "multipart/form-data; boundary=xx")
		go func() {
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
			}
		}()
		pw.Write([]byte("--xx\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.jpg\"\r\n\r\npartial"))
	}
	time.Sleep(100 * time.Millisecond) // the four handlers are now blocked reading their bodies
	if len(h.photoSem) != 0 {
		t.Fatalf("%d slots held by stalled bodies", len(h.photoSem))
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "cat.jpg")
	fw.Write(jpegBytes(t))
	mw.Close()
	resp, err := http.Post(srv.URL+"/photos", mw.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("5th upload while 4 bodies stall: %d", resp.StatusCode)
	}
}

func TestThirtyThirdConcurrentReadGets503(t *testing.T) {
	h, mux := photoHandler(t)
	if cap(New(nil, nil, quiet).readSem) != 32 {
		t.Fatal("default read cap is not 32")
	}
	for i := 0; i < cap(h.readSem); i++ {
		h.readSem <- struct{}{}
	}
	start := time.Now()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, uploadReq(t, jpegBytes(t)))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("got %d, retry-after %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if time.Since(start) > time.Second {
		t.Error("full read cap must answer at once")
	}
	for _, ts := range h.photoLimits.client {
		if len(ts) != 0 {
			t.Error("503 burned the client's quota")
		}
	}
	<-h.readSem
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, uploadReq(t, jpegBytes(t)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("after a slot freed: %d", rec.Code)
	}
}

func TestUploadsSpoolInOwnDirAndAreRemoved(t *testing.T) {
	h, mux := photoHandler(t)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	files := func() int {
		es, err := os.ReadDir(h.uploadDir)
		if err != nil {
			t.Fatal(err)
		}
		return len(es)
	}
	pr, pw := io.Pipe()
	req, _ := http.NewRequest("POST", srv.URL+"/photos", pr)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=xx")
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	pw.Write([]byte("--xx\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.jpg\"\r\n\r\npartial"))
	deadline := time.Now().Add(2 * time.Second)
	for files() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if files() != 1 {
		t.Fatalf("spool files while reading = %d, want 1 in the handler directory", files())
	}
	pw.Close() // truncated body: the request fails, the file must go
	<-done
	for files() != 0 && time.Now().Before(deadline.Add(2*time.Second)) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := files(); n != 0 {
		t.Fatalf("%d spool files left after a failed upload", n)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, uploadReq(t, jpegBytes(t)))
	if rec.Code != http.StatusCreated || files() != 0 {
		t.Fatalf("successful upload: %d, %d spool files left", rec.Code, files())
	}
}

func TestUploadDirIsWipedAtConstruction(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	dir := filepath.Join(os.TempDir(), uploadDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "upload-stale.tmp")
	if err := os.WriteFile(stale, []byte("raw photo with EXIF"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := New(nil, nil, quiet)
	if h.uploadDir != dir {
		t.Fatalf("uploadDir = %q", h.uploadDir)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale spool file survived construction")
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Error("spool directory not recreated")
	}
}

func TestRefusedPostGivesBackCreateSlots(t *testing.T) {
	h := &Handler{log: quiet, now: time.Now, trusted: defaultTrusted, createLim: newCreateLimits(), chipSets: newChipSetLimits()}
	mux := http.NewServeMux()
	h.Mount(mux)
	for i := 0; i < chipAttemptsPerDay; i++ {
		h.chipSets.allow(reqFrom("203.0.113.7:1"), nil, "", time.Now())
	}
	p := validPost()
	p["chipped"], p["chip_number"] = "yes", "123456789012345"
	b, _ := json.Marshal(p)
	req := httptest.NewRequest("POST", "/posts", bytes.NewReader(b))
	req.RemoteAddr = "203.0.113.7:2"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("got %d", rec.Code)
	}
	k := h.createLim.hour.clientKey(reqFrom("203.0.113.7:1"), nil)
	if n := len(h.createLim.hour.client[k]) + len(h.createLim.day.client[k]) + len(h.createLim.global.post["global"]); n != 0 {
		t.Errorf("create slots not given back: %d", n)
	}
}

func TestUploadSemaphoreIsFourAndHeldOnlyForDecode(t *testing.T) {
	if n := cap(New(nil, nil, quiet).photoSem); n != 4 {
		t.Fatalf("default concurrency = %d, want 4", n)
	}
	h, mux := photoHandler(t)
	h.SetPhotoConcurrency(4)
	for i := 0; i < 4; i++ {
		h.photoSem <- struct{}{}
	}
	// A valid upload header with a body that would not parse: with every slot
	// taken the answer is 503, so nothing was parsed.
	req := uploadReq(t, []byte("not an image"))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("got %d, retry-after %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	for i := 0; i < 4; i++ {
		<-h.photoSem
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, uploadReq(t, []byte("not an image")))
	if rec.Code != http.StatusUnsupportedMediaType || len(h.photoSem) != 0 {
		t.Fatalf("got %d, %d slots held", rec.Code, len(h.photoSem))
	}
}

func TestNULByteIs422(t *testing.T) {
	h := &Handler{log: quiet, now: time.Now, trusted: defaultTrusted} // nil store: validation must answer first
	mux := http.NewServeMux()
	h.Mount(mux)
	do := func(path string, body map[string]any) int {
		b, _ := json.Marshal(body) // encodes NUL as \u0000
		req := httptest.NewRequest("POST", path, bytes.NewReader(b))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, field := range []string{"name", "description", "contact"} {
		p := validPost()
		p[field] = "ab\x00cd"
		if c := do("/posts", p); c != http.StatusUnprocessableEntity {
			t.Errorf("create with NUL in %s: %d", field, c)
		}
	}
	if c := do("/posts/"+otherUUID+"/report", map[string]any{"reason": "a\x00b"}); c != http.StatusUnprocessableEntity {
		t.Errorf("report with NUL: %d", c)
	}
	errs := fieldErrors{}
	validateText("description", "a\x00b", 100, errs)
	if errs["description"] == "" {
		t.Error("validateText accepts NUL")
	}
	if _, problem := validateContact(ptr("064\x001234")); problem == "" {
		t.Error("validateContact accepts NUL")
	}
}

func ptr(s string) *string { return &s }

// ---- integration (database) ----

func TestNULInMessageAndEditIs422(t *testing.T) {
	e := newEnv(t)
	p := e.newPost()
	if c := e.msg(p.ID, "ab\x00cd"); c != http.StatusUnprocessableEntity {
		t.Errorf("message with NUL: %d", c)
	}
	if c, _ := e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]string{"description": "a\x00b"}); c != http.StatusUnprocessableEntity {
		t.Errorf("patch with NUL: %d", c)
	}
	if c, _ := e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]string{"contact": "064\x00123"}); c != http.StatusUnprocessableEntity {
		t.Errorf("patch contact with NUL: %d", c)
	}
}

func TestEditAndRenewLimitIntegration(t *testing.T) {
	e := newEnv(t)
	e.h.editLim = newEditLimits()
	p := e.newPost()
	for i := 0; i < editsPerPostDay; i++ {
		path, method := "/api/v1/posts/"+p.ID, "PATCH"
		var body any = map[string]string{"description": fmt.Sprintf("opis %d", i)}
		if i%2 == 1 {
			path, method, body = path+"/renew", "POST", nil
		}
		if c, _ := e.do(method, path, p.ManageToken, body); c != http.StatusOK && c != http.StatusConflict {
			t.Fatalf("edit %d: %d", i+1, c)
		}
	}
	if c, _ := e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]string{"description": "opet"}); c != http.StatusTooManyRequests {
		t.Errorf("11th edit: %d", c)
	}
	if c, _ := e.do("POST", "/api/v1/posts/"+p.ID+"/renew", p.ManageToken, nil); c != http.StatusTooManyRequests {
		t.Errorf("renew after the cap: %d", c)
	}
}

func TestCreateLimitIntegration(t *testing.T) {
	e := newEnv(t)
	e.h.createLim = newCreateLimits()
	for i := 0; i < createPerHour; i++ {
		if _, c := e.create(validPost()); c != http.StatusCreated {
			t.Fatalf("post %d: %d", i+1, c)
		}
	}
	if c, _ := e.do("POST", "/api/v1/posts", "", validPost()); c != http.StatusTooManyRequests {
		t.Errorf("6th post: %d", c)
	}
}

func (e *env) setModeration(id, state string) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE posts SET moderation = $2::moderation_state WHERE id = $1`, id, state); err != nil {
		e.t.Fatal(err)
	}
}

// An approved post is held by 3 reports exactly like a pending one; it stays
// held (hidden, not reportable, not re-approved by an edit) until an admin acts.
func TestThreeReportsHoldAnApprovedPost(t *testing.T) {
	e := newEnv(t)
	p, _ := e.create(validPost())
	e.setModeration(p.ID, "approved")
	for i, ip := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3"} {
		if c := e.report(p.ID, ip, "spam"); c != http.StatusAccepted {
			t.Fatalf("report %d: %d", i, c)
		}
		want := "approved"
		if i == 2 {
			want = "held"
		}
		if s := e.modState(p.ID); s != want {
			t.Fatalf("after report %d: %s, want %s", i+1, s, want)
		}
	}
	if code, _ := e.do("GET", "/api/v1/posts/"+p.ID, "", nil); code != http.StatusNotFound {
		t.Errorf("held post still public: %d", code)
	}
	// An owner edit must not release the hold.
	e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]string{"description": "novi opis"})
	if s := e.modState(p.ID); s != "held" {
		t.Errorf("after owner edit: %s, want held", s)
	}
}

func TestReportersCountedByIPv6Slash48(t *testing.T) {
	if reporterAddr("2001:db8:1:1::1") != reporterAddr("2001:db8:1:ffff::9") {
		t.Fatal("same /48 must give the same reporter address")
	}
	if reporterAddr("2001:db8:1::1") == reporterAddr("2001:db8:2::1") {
		t.Fatal("different /48 must differ")
	}
	if reporterAddr("198.51.100.1") == reporterAddr("198.51.100.2") {
		t.Fatal("IPv4 addresses must stay distinct")
	}
	e := newEnv(t)
	p, _ := e.create(validPost())
	// Three /64s of one /48 are one reporter, so the post is not held.
	for _, ip := range []string{"2001:db8:1:1::1", "2001:db8:1:2::1", "2001:db8:1:3::1"} {
		if c := e.report(p.ID, ip, "spam"); c != http.StatusAccepted {
			t.Fatal(c)
		}
	}
	if s := e.modState(p.ID); s != "pending" {
		t.Errorf("one /48 held the post: %s", s)
	}
	if n := e.count(`SELECT count(*) FROM reports WHERE post_id = $1`, p.ID); n != 1 {
		t.Errorf("reports = %d, want 1", n)
	}
}
