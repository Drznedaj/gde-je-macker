package posts

// Story 074, fix round 1: styled pages, neutral reunited text, waiting for a picture slot.

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSharePagesAreStyledWithoutInlineStyle(t *testing.T) {
	seen := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		v    shareView
		err  error
		want int
	}{
		"not available": {shareView{}, errNotFound, 404},
		"reunited":      {shareView{Reunited: true, Name: "Reks"}, nil, 200},
		"normal":        {shareView{Kind: "lost", Species: "dog", Name: "Reks", City: "Beograd", SeenAt: &seen, PhotoID: "ph"}, nil, 200},
	} {
		t.Run(name, func(t *testing.T) {
			_, srv, _ := shareHarness(t, tc.v, tc.err)
			resp, body := get(t, srv.URL+"/p/"+shareTestID)
			if resp.StatusCode != tc.want {
				t.Fatalf("status %d", resp.StatusCode)
			}
			for _, want := range []string{`href="/css/tokens.css"`, `href="/css/share.css"`, `<body class="share">`, `class="primary"`} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
			low := strings.ToLower(body)
			if strings.Contains(low, " style=") || strings.Contains(low, "<style") {
				t.Errorf("inline style found (the CSP allows none):\n%s", body)
			}
		})
	}
}

func TestShareStylesheetCoversTheNeeds(t *testing.T) {
	b, err := os.ReadFile("../../../web/css/share.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	// Button is at least 44 px (--tap), colours come from the tokens so dark mode follows the app,
	// and the picture never overflows a 375 px screen.
	for _, want := range []string{"min-height:var(--tap)", "var(--bg)", "var(--text)", "var(--primary)", "width:100%", "height:auto", "padding:16px"} {
		if !strings.Contains(css, want) {
			t.Errorf("share.css lacks %q", want)
		}
	}
	tok, err := os.ReadFile("../../../web/css/tokens.css")
	if err != nil || !strings.Contains(string(tok), "--tap:44px") || !strings.Contains(string(tok), "prefers-color-scheme:dark") {
		t.Errorf("tokens.css must define --tap:44px and a dark scheme")
	}
}

func TestShareReunitedTextIsNeutralEverywhere(t *testing.T) {
	for _, name := range []string{"Reks", "Maca", ""} {
		_, srv, _ := shareHarness(t, shareView{Reunited: true, Name: name, PhotoID: "ph"}, nil)
		resp, body := get(t, srv.URL+"/p/"+shareTestID)
		if resp.StatusCode != 200 {
			t.Fatalf("status %d", resp.StatusCode)
		}
		want := name + " je ponovo kod kuće"
		if name == "" {
			want = "Ljubimac je ponovo kod kuće"
		}
		if n := strings.Count(body, want); n < 6 { // title, h1, og:title, twitter:title, alt, og:image:alt
			t.Errorf("%q: only %d times in the page", want, n)
		}
		if strings.Contains(body, "pronađen\"") || strings.Contains(body, "pronađen<") || strings.Contains(body, "pronađena") {
			t.Errorf("gendered text left on the reunited page:\n%s", body)
		}
	}
}

func TestSharePictureWaitsForAFreeSlot(t *testing.T) {
	s, srv, files := shareHarness(t, shareView{PhotoID: "ph"}, nil)
	putWebP(t, files, "ph", 100, 100)
	s.wait, s.maxWait = 3*time.Second, 8
	bs := &shareBlockingStore{Store: files, enter: make(chan struct{}, 16), release: make(chan struct{})}
	s.files = bs
	var wg sync.WaitGroup
	codes := make(chan int, 6)
	for i := 0; i < 6; i++ { // 2 render, 4 wait
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg")
			codes <- resp.StatusCode
		}()
	}
	<-bs.enter
	<-bs.enter
	time.Sleep(200 * time.Millisecond) // the others are waiting now
	close(bs.release)
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != 200 {
			t.Errorf("a waiting picture request got %d, want 200", c)
		}
	}
	if s.waiting.Load() != 0 {
		t.Errorf("waiting counter not back to 0: %d", s.waiting.Load())
	}
}

func TestSharePictureGivesUp503AfterTheWait(t *testing.T) {
	s, srv, files := shareHarness(t, shareView{PhotoID: "ph"}, nil)
	putWebP(t, files, "ph", 100, 100)
	s.wait, s.maxWait = 300*time.Millisecond, 8
	bs := &shareBlockingStore{Store: files, enter: make(chan struct{}, 4), release: make(chan struct{})}
	s.files = bs
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg") }()
	}
	<-bs.enter
	<-bs.enter
	start := time.Now()
	resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg")
	took := time.Since(start)
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") == "" {
		t.Errorf("got %d retry-after=%q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if took < 250*time.Millisecond {
		t.Errorf("answered 503 after %v, it should have waited", took)
	}
	close(bs.release)
	wg.Wait()
}

func TestSharePictureWaitingIsCapped(t *testing.T) {
	s, srv, files := shareHarness(t, shareView{PhotoID: "ph"}, nil)
	putWebP(t, files, "ph", 100, 100)
	s.wait, s.maxWait = 5*time.Second, 1
	bs := &shareBlockingStore{Store: files, enter: make(chan struct{}, 4), release: make(chan struct{})}
	s.files = bs
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ { // 2 render, 1 waits
		wg.Add(1)
		go func() { defer wg.Done(); get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg") }()
	}
	<-bs.enter
	<-bs.enter
	for i := 0; i < 100 && s.waiting.Load() != 1; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	start := time.Now()
	resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg") // over the cap: no wait
	if resp.StatusCode != 503 || time.Since(start) > time.Second {
		t.Errorf("over the cap: %d after %v, want an immediate 503", resp.StatusCode, time.Since(start))
	}
	close(bs.release)
	wg.Wait()
}

func TestSharePictureStopsWaitingWhenClientLeaves(t *testing.T) {
	s, srv, files := shareHarness(t, shareView{PhotoID: "ph"}, nil)
	putWebP(t, files, "ph", 100, 100)
	s.wait, s.maxWait = 5*time.Second, 8
	bs := &shareBlockingStore{Store: files, enter: make(chan struct{}, 4), release: make(chan struct{})}
	s.files = bs
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg") }()
	}
	<-bs.enter
	<-bs.enter
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/p/"+shareTestID+"/slika.jpg", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
	for i := 0; i < 100 && s.waiting.Load() != 1; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if s.waiting.Load() != 1 {
		t.Fatal("the request never started waiting")
	}
	cancel()
	<-done
	for i := 0; i < 100 && s.waiting.Load() != 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if s.waiting.Load() != 0 {
		t.Errorf("a closed connection kept waiting (%d)", s.waiting.Load())
	}
	close(bs.release)
	wg.Wait()
}
