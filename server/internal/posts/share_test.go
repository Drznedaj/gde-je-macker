package posts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gen2brain/webp"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

const shareTestID = "0b1e5c1e-6f0a-4a39-9d1c-3f6d5f0a1b2c"

func shareHarness(t *testing.T, v shareView, err error) (*shareHandler, *httptest.Server, storage.Store) {
	t.Helper()
	files := storage.NewDisk(t.TempDir())
	s := &shareHandler{
		lookup:  func(context.Context, string) (shareView, error) { return v, err },
		files:   files,
		log:     quiet,
		trusted: defaultTrusted,
		siteURL: "https://example.test",
		now:     time.Now,
		sem:     make(chan struct{}, shareMaxConcurrent),
	}
	s.pageLim, s.picLim = newMsgLimits(), newMsgLimits()
	s.pageLim.perClient, s.pageLim.perPost, s.pageLim.window = 1000, 1<<30, time.Hour
	s.picLim.perClient, s.picLim.perPost, s.picLim.window = 1000, 1<<30, time.Hour
	srv := httptest.NewServer(httpapi.NewRouterWithRoot(nil, quiet, nil, func(m *http.ServeMux) { s.mount(m) }))
	t.Cleanup(srv.Close)
	return s, srv, files
}

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func putWebP(t *testing.T, files storage.Store, id string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 220, 120, 20, 255
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, webp.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	if err := files.Put(context.Background(), id+".webp", bytes.NewReader(buf.Bytes()), int64(buf.Len()), "image/webp"); err != nil {
		t.Fatal(err)
	}
}

func TestShareTitles(t *testing.T) {
	seen := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		v     shareView
		title string
		desc  string
	}{
		{shareView{Kind: "lost", Species: "dog", Name: "Reks", City: "Beograd", SeenAt: &seen},
			"Nestao pas: Reks, Beograd",
			"Pas Reks, Beograd. Poslednji put viđen 28. 12. 2026. Pogledajte oglas i javite se vlasniku ako ga vidite."},
		{shareView{Kind: "lost", Species: "cat", Name: "Maca", City: "Niš", SeenAt: &seen},
			"Nestala mačka: Maca, Niš",
			"Mačka Maca, Niš. Poslednji put viđena 28. 12. 2026. Pogledajte oglas i javite se vlasniku ako je vidite."},
		{shareView{Kind: "found", Species: "cat", City: "Niš", SeenAt: &seen},
			"Pronađena mačka, Niš",
			"Mačka, Niš. Pronađena 28. 12. 2026. Pogledajte oglas i javite se ako je ovo vaša mačka."},
		{shareView{Kind: "found", Species: "dog", Name: "Bobi", City: "Subotica"},
			"Pronađen pas: Bobi, Subotica",
			"Pas Bobi, Subotica. Pogledajte oglas i javite se ako je ovo vaš pas."},
		{shareView{Kind: "lost", Species: "dog", City: "Beograd"}, "Nestao pas, Beograd",
			"Pas, Beograd. Pogledajte oglas i javite se vlasniku ako ga vidite."},
		{shareView{Reunited: true, Name: "Reks"}, "Reks je ponovo kod kuće", "Pomogli smo da se pronađu."},
		{shareView{Reunited: true}, "Ljubimac je ponovo kod kuće", "Pomogli smo da se pronađu."},
	}
	for _, c := range cases {
		title, desc := shareText(c.v)
		if title != c.title || desc != c.desc {
			t.Errorf("got %q / %q, want %q / %q", title, desc, c.title, c.desc)
		}
	}
	// 31 Dec 23:30 UTC is already 1 Jan in Belgrade.
	late := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
	if _, d := shareText(shareView{Kind: "lost", Species: "dog", SeenAt: &late}); !strings.Contains(d, "1. 1. 2027.") {
		t.Errorf("date not in Belgrade time: %q", d)
	}
}

func TestSharePageEscapesName(t *testing.T) {
	evil := `"><script>alert(1)</script>`
	_, srv, _ := shareHarness(t, shareView{Kind: "lost", Species: "dog", Name: evil, City: "Beograd"}, nil)
	resp, body := get(t, srv.URL+"/p/"+shareTestID)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if strings.Contains(body, "<script>alert") || strings.Contains(body, `"><script`) {
		t.Fatalf("name not escaped:\n%s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("escaped name missing:\n%s", body)
	}
	if n := strings.Count(body, "<script"); n != 1 {
		t.Fatalf("only the redirect script may exist, found %d", n)
	}
}

func TestSharePageTagsAndHeaders(t *testing.T) {
	_, srv, _ := shareHarness(t, shareView{Kind: "lost", Species: "dog", Name: "Reks", City: "Beograd", PhotoID: "ph"}, nil)
	resp, body := get(t, srv.URL+"/p/"+shareTestID)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	h := resp.Header
	if h.Get("X-Robots-Tag") != "noindex" || h.Get("Cache-Control") != "no-cache" || !strings.HasPrefix(h.Get("Content-Type"), "text/html") {
		t.Errorf("headers: %v", h)
	}
	for _, want := range []string{
		`<meta name="robots" content="noindex">`,
		`og:title" content="Nestao pas: Reks, Beograd"`,
		`og:url" content="https://example.test/p/` + shareTestID + `"`,
		`og:image" content="https://example.test/p/` + shareTestID + `/slika.jpg"`,
		`og:image:width" content="1200"`, `og:image:height" content="630"`, `og:image:alt"`,
		`og:site_name" content="Gde je Mačker"`, `og:locale" content="sr_RS"`,
		`twitter:card" content="summary_large_image"`,
		`<script src="/js/share-open.js" defer></script>`,
		`<a class="primary" href="/#/p/` + shareTestID + `">`,
		`<a href="/privatnost/">Privatnost</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	// Without a photo the general picture is used.
	_, srv2, _ := shareHarness(t, shareView{Kind: "found", Species: "cat", City: "Niš"}, nil)
	_, body = get(t, srv2.URL+"/p/"+shareTestID)
	if !strings.Contains(body, `og:image" content="https://example.test/img/og-image.png"`) || strings.Contains(body, "slika.jpg") {
		t.Errorf("no-photo page must use og-image.png")
	}
}

func TestShareNotFoundPages(t *testing.T) {
	for name, tc := range map[string]struct {
		path string
		err  error
	}{
		"unknown/hidden/deleted": {"/p/" + shareTestID, errNotFound},
		"not a uuid":             {"/p/not-a-uuid", nil},
		"script id":              {"/p/%3Cscript%3E", nil},
	} {
		t.Run(name, func(t *testing.T) {
			_, srv, _ := shareHarness(t, shareView{}, tc.err)
			for _, suffix := range []string{"", "/slika.jpg"} {
				resp, body := get(t, srv.URL+tc.path+suffix)
				if resp.StatusCode != 404 {
					t.Fatalf("%q: status %d", suffix, resp.StatusCode)
				}
				if resp.Header.Get("X-Robots-Tag") != "noindex" {
					t.Errorf("%q: no noindex header", suffix)
				}
				if suffix == "" {
					if !strings.Contains(body, `og:title" content="Gde je Mačker"`) || !strings.Contains(body, `href="/"`) || strings.Contains(body, "share-open.js") {
						t.Errorf("404 page must be general with a link home and no redirect:\n%s", body)
					}
					for _, want := range []string{"<title>Ovaj oglas trenutno nije dostupan | Gde je Mačker</title>",
						"<h1>Ovaj oglas trenutno nije dostupan</h1>", "Možda još čeka proveru, ljubimac je pronađen ili je oglas istekao.",
						`class="primary" href="/">Pogledajte mapu</a>`} {
						if !strings.Contains(body, want) {
							t.Errorf("404 page lacks %q", want)
						}
					}
					if strings.Contains(body, `og:title" content="Oglas`) || strings.Contains(body, "og:image\" content=\"https://example.test/p/") {
						t.Errorf("404 preview tags must stay general")
					}
					if strings.Contains(strings.ToLower(body), "obrisan") || strings.Contains(strings.ToLower(body), "odbij") {
						t.Errorf("404 page hints why")
					}
				}
			}
		})
	}
}

func TestShareReunited(t *testing.T) {
	_, srv, _ := shareHarness(t, shareView{Reunited: true, Name: "Reks", PhotoID: "ph"}, nil)
	resp, body := get(t, srv.URL+"/p/"+shareTestID)
	if resp.StatusCode != 200 || !strings.Contains(body, "Reks je ponovo kod kuće") || !strings.Contains(body, "slika.jpg") {
		t.Fatalf("reunited page: %d\n%s", resp.StatusCode, body)
	}
	if strings.Contains(body, "share-open.js") || strings.Contains(body, "Poslednji put") {
		t.Errorf("reunited page must not redirect or show dates")
	}
}

// The page can only show what shareView holds: no contact, free text, coordinates or chip.
func TestShareViewHasNoSensitiveFields(t *testing.T) {
	allowed := map[string]bool{"Reunited": true, "Kind": true, "Species": true, "Name": true, "City": true, "SeenAt": true, "PhotoID": true}
	rt := reflect.TypeOf(shareView{})
	for i := 0; i < rt.NumField(); i++ {
		if !allowed[rt.Field(i).Name] {
			t.Errorf("shareView.%s is not on the allow list (ADR 0011)", rt.Field(i).Name)
		}
	}
	for _, bad := range []string{"description", "contact", "chip", "token", "sex", "neutered"} {
		if strings.Contains(strings.ToLower(shareSelect), bad) {
			t.Errorf("share query selects %q", bad)
		}
	}
}

func TestShareNameCleaning(t *testing.T) {
	if got := cleanName("  Re\nks\t x  "); got != "Re ks x" {
		t.Errorf("got %q", got)
	}
	if got := cleanName(strings.Repeat("ž", 200)); len([]rune(got)) != shareMaxName {
		t.Errorf("not truncated: %d", len([]rune(got)))
	}
}

func TestSharePictureSizeAndFormat(t *testing.T) {
	for _, dim := range [][2]int{{800, 1200}, {1280, 720}, {40, 30}} {
		_, srv, files := shareHarness(t, shareView{Kind: "lost", Species: "dog", PhotoID: "ph"}, nil)
		putWebP(t, files, "ph", dim[0], dim[1])
		resp, body := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg")
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" {
			t.Fatalf("%v: %d %s", dim, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		if resp.Header.Get("Cache-Control") != "public, max-age=300, must-revalidate" || resp.Header.Get("X-Robots-Tag") != "noindex" {
			t.Errorf("headers %v", resp.Header)
		}
		img, err := jpeg.Decode(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if b := img.Bounds(); b.Dx() != 1200 || b.Dy() != 630 {
			t.Fatalf("size %v", b)
		}
		// Corner is the plain background; the centre is the photo (orange).
		cr, cg, cb, _ := img.At(2, 2).RGBA()
		if abs(int(cr>>8)-0x4F) > 6 || abs(int(cg>>8)-0x46) > 6 || abs(int(cb>>8)-0xE5) > 6 {
			t.Errorf("%v: corner is not the app colour: %v", dim, img.At(2, 2))
		}
		if r, _, _, _ := img.At(600, 315).RGBA(); r>>8 < 180 {
			t.Errorf("%v: centre is not the photo", dim)
		}
		// Only the JFIF/SOI structure: no EXIF or XMP segment.
		if bytes.Contains([]byte(body), []byte("Exif")) || bytes.Contains([]byte(body), []byte("http://ns.adobe.com")) {
			t.Errorf("metadata in output")
		}
	}
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

func TestSharePictureWholePetVisible(t *testing.T) {
	// A tall photo must be scaled to fit the height: both edges of the photo area are inside the canvas.
	src := image.NewRGBA(image.Rect(0, 0, 100, 400))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i+3] = 255
		src.Pix[i] = 255
	}
	out, err := renderShareJPEG(src)
	if err != nil {
		t.Fatal(err)
	}
	img, _ := jpeg.Decode(bytes.NewReader(out))
	// Photo is 157x630 centred: x from ~521 to ~678.
	if r, g, _, _ := img.At(600, 5).RGBA(); r>>8 < 200 || g>>8 > 60 {
		t.Errorf("top of the photo is cut off")
	}
	if r, g, _, _ := img.At(600, 624).RGBA(); r>>8 < 200 || g>>8 > 60 {
		t.Errorf("bottom of the photo is cut off")
	}
	_ = color.RGBA{}
}

func TestSharePictureNoPhotoAndMissingFile(t *testing.T) {
	_, srv, _ := shareHarness(t, shareView{Kind: "lost", Species: "dog"}, nil)
	if resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg"); resp.StatusCode != 404 {
		t.Errorf("no photo: %d", resp.StatusCode)
	}
	_, srv, _ = shareHarness(t, shareView{PhotoID: "gone"}, nil)
	if resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg"); resp.StatusCode != 404 {
		t.Errorf("missing file: %d", resp.StatusCode)
	}
}

func TestSharePictureRejectsBadStoredFiles(t *testing.T) {
	_, srv, files := shareHarness(t, shareView{PhotoID: "bad"}, nil)
	junk := []byte("not a webp at all")
	_ = files.Put(context.Background(), "bad.webp", bytes.NewReader(junk), int64(len(junk)), "image/webp")
	if resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg"); resp.StatusCode != 500 {
		t.Errorf("junk file: %d", resp.StatusCode)
	}
	// Too many pixels: refused before decoding.
	_, srv, files = shareHarness(t, shareView{PhotoID: "big"}, nil)
	putWebP(t, files, "big", 2500, 2000)
	if resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg"); resp.StatusCode != 500 {
		t.Errorf("oversized pixels: %d", resp.StatusCode)
	}
}

// blockingStore holds Open until released, to keep renders running.
type shareBlockingStore struct {
	storage.Store
	enter   chan struct{}
	release chan struct{}
}

func (b *shareBlockingStore) Open(ctx context.Context, key string) (io.ReadSeekCloser, storage.Meta, error) {
	b.enter <- struct{}{}
	<-b.release
	return b.Store.Open(ctx, key)
}

func TestSharePictureConcurrencyLimit(t *testing.T) {
	s, srv, files := shareHarness(t, shareView{PhotoID: "ph"}, nil)
	putWebP(t, files, "ph", 100, 100)
	bs := &shareBlockingStore{Store: files, enter: make(chan struct{}, 4), release: make(chan struct{})}
	s.files = bs
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg")
			codes <- resp.StatusCode
		}()
	}
	<-bs.enter
	<-bs.enter
	resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg")
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") == "" {
		t.Errorf("third render: %d retry-after=%q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	close(bs.release)
	wg.Wait()
	for i := 0; i < 2; i++ {
		if c := <-codes; c != 200 {
			t.Errorf("held render finished with %d", c)
		}
	}
	// The slot is free again.
	if resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg"); resp.StatusCode != 200 {
		t.Errorf("after release: %d", resp.StatusCode)
	}
}

func TestSharePerClientLimit(t *testing.T) {
	s, srv, _ := shareHarness(t, shareView{Kind: "lost", Species: "dog"}, nil)
	s.pageLim.perClient = 3
	var last *http.Response
	for i := 0; i < 4; i++ {
		last, _ = get(t, srv.URL+"/p/"+shareTestID)
	}
	if last.StatusCode != 429 || last.Header.Get("Retry-After") == "" {
		t.Errorf("4th page: %d", last.StatusCode)
	}
	s.picLim.perClient = 1
	get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg")
	if resp, _ := get(t, srv.URL+"/p/"+shareTestID+"/slika.jpg"); resp.StatusCode != 429 {
		t.Errorf("2nd picture: %d", resp.StatusCode)
	}
}

func TestShareLookupErrorIsGeneric(t *testing.T) {
	_, srv, _ := shareHarness(t, shareView{}, errors.New("password=hunter2 host=db"))
	resp, body := get(t, srv.URL+"/p/"+shareTestID)
	if resp.StatusCode != 500 || strings.Contains(body, "hunter2") {
		t.Errorf("%d %q", resp.StatusCode, body)
	}
}

func TestNearestCity(t *testing.T) {
	for _, c := range []struct {
		lat, lon float64
		want     string
	}{{44.81, 20.46, "Beograd"}, {43.3, 21.9, "Niš"}, {45.26, 19.83, "Novi Sad"}} {
		if got := nearestCity(c.lat, c.lon); got != c.want {
			t.Errorf("%v: %s", c, got)
		}
	}
}

// The embedded city list must equal the web app's list (the Docker build has only server/).
func TestEmbeddedCitiesMatchWeb(t *testing.T) {
	web, err := os.ReadFile("../../../web/data/cities.json")
	if err != nil {
		t.Skip("web/data/cities.json not in this checkout")
	}
	var a, b []map[string]any
	if json.Unmarshal(web, &a) != nil || json.Unmarshal(citiesJSON, &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatal("server/internal/posts/cities.json differs from web/data/cities.json: copy it over")
	}
}

// ---- integration (throwaway database only; see make DB_PROJECT=gdm-t... db-up) ----

func TestShareIntegration(t *testing.T) {
	e := newEnv(t)
	srv := httptest.NewServer(httpapi.NewRouterWithRoot(e.pool, quiet, e.h.Mount, e.h.MountRoot))
	defer srv.Close()

	code, ref := e.upload(jpegBytes(t))
	if code != http.StatusCreated {
		t.Fatalf("upload %d", code)
	}
	in := validPost(ref.ID)
	in["description"] = "SECRET-DESCRIPTION-77"
	in["contact"] = "064 555 0000 SECRET-CONTACT"
	p, code := e.create(in)
	if code != http.StatusCreated {
		t.Fatalf("create %d", code)
	}
	resp, body := get(t, srv.URL+"/p/"+p.ID)
	if resp.StatusCode != 200 || !strings.Contains(body, "Nestala mačka: Maca, Beograd") {
		t.Fatalf("page %d\n%s", resp.StatusCode, body)
	}
	for _, leak := range []string{"SECRET-DESCRIPTION", "SECRET-CONTACT", "064 555 0000", p.ManageToken, "44.81", "20.46"} {
		if strings.Contains(body, leak) {
			t.Errorf("page leaks %q", leak)
		}
	}
	for k, v := range resp.Header {
		for _, s := range v {
			if strings.Contains(s, "SECRET") || strings.Contains(s, p.ManageToken) {
				t.Errorf("header %s leaks", k)
			}
		}
	}
	pic, pb := get(t, srv.URL+"/p/"+p.ID+"/slika.jpg")
	if pic.StatusCode != 200 {
		t.Fatalf("picture %d", pic.StatusCode)
	}
	if img, err := jpeg.Decode(strings.NewReader(pb)); err != nil || img.Bounds().Dx() != 1200 || img.Bounds().Dy() != 630 {
		t.Fatalf("picture not 1200x630 jpeg: %v", err)
	}

	// Hidden by moderation: both are 404.
	if _, err := e.pool.Exec(context.Background(), `UPDATE posts SET moderation = 'rejected' WHERE id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/p/" + p.ID, "/p/" + p.ID + "/slika.jpg"} {
		if r, _ := get(t, srv.URL+path); r.StatusCode != 404 {
			t.Errorf("rejected %s: %d", path, r.StatusCode)
		}
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE posts SET moderation = 'approved' WHERE id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	if r, _ := get(t, srv.URL+"/p/"+p.ID); r.StatusCode != 200 {
		t.Errorf("approved again: %d", r.StatusCode)
	}

	// Deleted: both 404.
	if c, _ := e.do("DELETE", "/api/v1/posts/"+p.ID, p.ManageToken, nil); c != http.StatusNoContent && c != 200 {
		t.Fatalf("delete %d", c)
	}
	for _, path := range []string{"/p/" + p.ID, "/p/" + p.ID + "/slika.jpg"} {
		if r, _ := get(t, srv.URL+path); r.StatusCode != 404 {
			t.Errorf("deleted %s: %d", path, r.StatusCode)
		}
	}
}

func TestShareIntegrationReunited(t *testing.T) {
	e := newEnv(t)
	srv := httptest.NewServer(httpapi.NewRouterWithRoot(e.pool, quiet, e.h.Mount, e.h.MountRoot))
	defer srv.Close()
	for _, keep := range []bool{true, false} {
		_, ref := e.upload(jpegBytes(t))
		p, code := e.create(validPost(ref.ID))
		if code != http.StatusCreated {
			t.Fatalf("create %d", code)
		}
		if c := e.reunite(p, map[string]any{"keep": keep}); c != 200 {
			t.Fatalf("reunite %d", c)
		}
		resp, body := get(t, srv.URL+"/p/"+p.ID)
		if keep {
			if resp.StatusCode != 200 || !strings.Contains(body, "Maca je ponovo kod kuće") || !strings.Contains(body, "slika.jpg") {
				t.Errorf("kept: %d\n%s", resp.StatusCode, body)
			}
			if r, _ := get(t, srv.URL+"/p/"+p.ID+"/slika.jpg"); r.StatusCode != 200 {
				t.Errorf("kept picture: %d", r.StatusCode)
			}
		} else if resp.StatusCode != 404 {
			t.Errorf("not kept: %d", resp.StatusCode)
		}
	}
}
