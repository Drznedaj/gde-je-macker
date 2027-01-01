package posts

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
)

func cityHarness(t *testing.T, posts []cityPost) *httptest.Server {
	t.Helper()
	c := &cityHandler{
		lookup:  func(context.Context, string) ([]cityPost, error) { return posts, nil },
		log:     quiet,
		trusted: defaultTrusted,
		siteURL: "https://example.test",
		now:     time.Now,
	}
	c.lim = newMsgLimits()
	c.lim.perClient, c.lim.perPost, c.lim.window = 1000, 1<<30, time.Hour
	srv := httptest.NewServer(httpapi.NewRouterWithRoot(nil, quiet, nil, func(m *http.ServeMux) { c.mount(m) }))
	t.Cleanup(srv.Close)
	return srv
}

func seen() *time.Time { t := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC); return &t }

func mk(i int, kind, species, name, city string) cityPost {
	return cityPost{ID: fmt.Sprintf("0b1e5c1e-6f0a-4a39-9d1c-%012d", i), Kind: kind, Species: species, Name: name, City: city, SeenAt: seen()}
}

// The allow list: a new column must be added on purpose, and none of the private ones may appear.
func TestCityColumnsAllowList(t *testing.T) {
	want := []string{"id::text", "kind::text", "species::text", "COALESCE(name, '')",
		"ST_Y(last_seen_point::geometry)", "ST_X(last_seen_point::geometry)", "last_seen_at"}
	if strings.Join(cityColumns, "|") != strings.Join(want, "|") {
		t.Fatalf("cityColumns changed: %v", cityColumns)
	}
	for _, bad := range []string{"contact", "description", "token", "chip", "sex", "neutered", "radius", "goes_outside"} {
		if strings.Contains(strings.ToLower(citySelect), bad) {
			t.Errorf("city query mentions %q", bad)
		}
	}
	if !strings.Contains(citySelect, publicPredicate) || !strings.Contains(citySelect, "moderation = 'approved'") {
		t.Error("city query must use the public predicate and list approved posts only")
	}
	if !strings.Contains(citySelect, "ST_DWithin(last_seen_point") || !strings.Contains(citySelect, "60000") {
		t.Error("city query must limit posts to 60 km from the city before the nearest-city rule")
	}
}

// Fix round 2: texts, script-keeping links, the empty found button.
func TestCityPageLinksAndTexts(t *testing.T) {
	_, lat := get(t, cityHarness(t, nil).URL+"/beograd/")
	_, cyr := get(t, cityHarness(t, nil).URL+"/beograd/cirilica/")
	for _, want := range []string{
		`href="/?city=beograd&amp;lang=sr-Latn&amp;new=lost"`, `href="/?city=beograd&amp;lang=sr-Latn&amp;new=found"`,
		`href="/?city=beograd&amp;lang=sr-Latn"`, `href="/privatnost/"`,
		`<a href="/vodici/ljubimac-pobegao-od-vatrometa/">Pobegao od vatrometa: šta da radite</a>`, // story 076
		"Oglas je na mapi odmah po objavi i prolazi kratku automatsku proveru. Ako nešto nije jasno, sakriven je dok ga ne pogledamo.",
		"Kad oglas prođe proveru, ljudi u blizini koji su uključili obaveštenja dobijaju poruku.",
		"Za obaveštenja čuvamo samo oblast manju od kilometra, nikad vaše tačno mesto.",
		"njegovo ćebe", "Pitajte komšije da provere šupe, garaže i podrume: mačka lako ostane zatvorena."} {
		if !strings.Contains(lat, want) {
			t.Errorf("Latin page lacks %q", want)
		}
	}
	for _, bad := range []string{"Vašu tačnu lokaciju", "ćebad", "čim ga postavite", "zatvorio u šupu"} {
		if strings.Contains(lat, bad) {
			t.Errorf("Latin page still has %q", bad)
		}
	}
	for _, want := range []string{`href="/?city=beograd&amp;lang=sr-Cyrl&amp;new=lost"`, `href="/?city=beograd&amp;lang=sr-Cyrl&amp;new=found"`,
		`href="/?city=beograd&amp;lang=sr-Cyrl"`, `href="/privatnost/cirilica/"`, "његово ћебе",
			`<a href="/vodici/ljubimac-pobegao-od-vatrometa/cirilica/">Побегао од ватромета: шта да радите</a>`,
		"За обавештења чувамо само област мању од километра, никад ваше тачно место."} {
		if !strings.Contains(cyr, want) {
			t.Errorf("Cyrillic page lacks %q", want)
		}
	}
	if strings.Contains(cyr, `href="/privatnost/"`) || strings.Contains(cyr, "lang=sr-Latn") {
		t.Error("Cyrillic page links lose the script")
	}
	// The empty "found" part leads to the found form, the empty lost parts to the lost form.
	if n := strings.Count(lat, `<a class="primary" href="/?city=beograd&amp;lang=sr-Latn&amp;new=found">Prijavite ljubimca</a>`); n != 1 {
		t.Errorf("found report buttons %d, want 1", n)
	}
	if n := strings.Count(lat, `<a class="primary" href="/?city=beograd&amp;lang=sr-Latn&amp;new=lost">Prijavite ljubimca</a>`); n != 2 {
		t.Errorf("lost report buttons %d, want 2", n)
	}
}

func TestCityPageRender(t *testing.T) {
	var ps []cityPost
	ps = append(ps, mk(1, "lost", "dog", `<script>alert(1)</script> "x"`, "Beograd"))
	ps = append(ps, mk(2, "lost", "cat", "", "Beograd"))
	ps = append(ps, mk(3, "found", "dog", "Rex", "Beograd"))
	ps = append(ps, mk(4, "lost", "dog", "Novosadski", "Novi Sad"))
	ps[0].PhotoID, ps[0].PhotoW, ps[0].PhotoH = "11111111-1111-4111-8111-111111111111", 800, 600
	srv := cityHarness(t, ps)
	resp, body := get(t, srv.URL+"/beograd/")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;") {
		t.Error("pet name is not escaped")
	}
	if strings.Contains(body, "<script") {
		t.Error("page must have no script tags")
	}
	for _, want := range []string{"<h1>Nestali i pronađeni psi i mačke u Beogradu</h1>", "Bez imena", "Rex",
		`rel="canonical" href="https://example.test/beograd/"`, `hreflang="sr-Cyrl" href="https://example.test/beograd/cirilica/"`,
		`loading="lazy"`, `/api/v1/media/11111111-1111-4111-8111-111111111111.webp`, `href="/p/0b1e5c1e-6f0a-4a39-9d1c-000000000003"`,
		"Nestao mi je ljubimac", "Našao sam", "Otvori mapu", "og:image"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "Novosadski") {
		t.Error("post of another city is listed")
	}
	if strings.Contains(body, "noindex") {
		t.Error("city page must be indexable")
	}
	if resp.Header.Get("X-Robots-Tag") != "" {
		t.Error("city page must not send X-Robots-Tag")
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control %q", cc)
	}
	if strings.Contains(body, "44.8") || strings.Contains(body, "20.4") {
		t.Error("coordinates in the page")
	}
}

func TestCityPageEmptyParts(t *testing.T) {
	_, body := get(t, cityHarness(t, nil).URL+"/beograd/")
	for _, want := range []string{"Trenutno nema prijavljenih nestalih pasa u Beogradu.",
		"Trenutno nema prijavljenih nestalih mačaka u Beogradu.", "Trenutno nema prijavljenih pronađenih ljubimaca u Beogradu."} {
		if !strings.Contains(body, want) {
			t.Errorf("lacks %q", want)
		}
	}
	if n := strings.Count(body, "Prijavite ljubimca"); n != 3 {
		t.Errorf("report button count %d", n)
	}
	if !strings.Contains(body, "<h2>Šta da uradite kad vam nestane pas</h2>") || !strings.Contains(body, "<h2>Kako rade obaveštenja</h2>") {
		t.Error("advice text missing")
	}
}

func TestCityPageMax24EachNewestFirst(t *testing.T) {
	var ps []cityPost
	for i := 1; i <= 40; i++ {
		ps = append(ps, mk(i, "lost", "dog", fmt.Sprintf("Pas%02d", i), "Beograd"))
	}
	for i := 41; i <= 80; i++ {
		ps = append(ps, mk(i, "found", "cat", fmt.Sprintf("Nadjen%02d", i), "Beograd"))
	}
	_, body := get(t, cityHarness(t, ps).URL+"/beograd/")
	if n := strings.Count(body, `class="city-card"`); n != 48 {
		t.Fatalf("cards %d, want 24+24", n)
	}
	if !strings.Contains(body, "Pas24") || strings.Contains(body, "Pas25") {
		t.Error("dogs: not the first 24 given (newest first)")
	}
	if strings.Index(body, "Pas01") > strings.Index(body, "Pas02") {
		t.Error("order changed")
	}
	if !strings.Contains(body, "Nadjen64") || strings.Contains(body, "Nadjen65") {
		t.Error("found part not limited to 24")
	}
}

func TestCityPageCyrillic(t *testing.T) {
	resp, body := get(t, cityHarness(t, []cityPost{mk(1, "lost", "cat", "Maca", "Beograd")}).URL+"/beograd/cirilica/")
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	for _, want := range []string{`<html lang="sr-Cyrl">`, "<h1>Нестали и пронађени пси и мачке у Београду</h1>", "Maca", "Нестао ми је љубимац",
		`rel="canonical" href="https://example.test/beograd/cirilica/"`, "Отвори мапу"} {
		if !strings.Contains(body, want) {
			t.Errorf("lacks %q", want)
		}
	}
	if latToCyr("Njiva Ljubav Džem LJUBAV") != "Њива Љубав Џем ЉУБАВ" {
		t.Error("digraphs")
	}
}

func TestCityRedirectAndUnknown(t *testing.T) {
	srv := cityHarness(t, nil)
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := cl.Get(srv.URL + "/beograd")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusMovedPermanently || r.Header.Get("Location") != "/beograd/" {
		t.Errorf("redirect: %d %q", r.StatusCode, r.Header.Get("Location"))
	}
	for _, p := range []string{"/novi-sad/", "/novi-sad", "/atlantida/", "/beograd/x/"} {
		if resp, _ := get(t, srv.URL+p); resp.StatusCode != 404 && resp.StatusCode != 301 {
			t.Errorf("%s: %d", p, resp.StatusCode)
		}
	}
	if resp, _ := get(t, srv.URL+"/novi-sad/"); resp.StatusCode != 404 {
		t.Error("a city that is off must be 404")
	}
}

func TestCityConfigNamesExistInCityList(t *testing.T) {
	for _, cp := range cityPages {
		found := false
		for _, c := range shareCities {
			found = found || c.Name == cp.Name
		}
		if !found {
			t.Errorf("city page %s: %q is not in cities.json", cp.Slug, cp.Name)
		}
	}
}

func TestCityRateLimit(t *testing.T) {
	c := &cityHandler{lookup: func(context.Context, string) ([]cityPost, error) { return nil, nil }, log: quiet,
		trusted: defaultTrusted, siteURL: "https://example.test", now: time.Now}
	c.lim = newMsgLimits()
	c.lim.perClient, c.lim.perPost, c.lim.window = 2, 1<<30, time.Hour
	srv := httptest.NewServer(httpapi.NewRouterWithRoot(nil, quiet, nil, func(m *http.ServeMux) { c.mount(m) }))
	defer srv.Close()
	var last int
	for i := 0; i < 4; i++ {
		r, _ := get(t, srv.URL+"/beograd/")
		last = r.StatusCode
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("last status %d, want 429", last)
	}
}

// ---- integration (throwaway database only) ----

func TestCityIntegration(t *testing.T) {
	e := newEnv(t)
	srv := httptest.NewServer(httpapi.NewRouterWithRoot(e.pool, quiet, e.h.Mount, e.h.MountRoot))
	defer srv.Close()
	ctx := context.Background()

	mkPost := func(name string, over map[string]any) PostWithToken {
		in := validPost()
		in["name"] = name
		in["description"] = "SECRET-DESCRIPTION-" + name
		in["contact"] = "064 555 0000 SECRET-CONTACT"
		for k, v := range over {
			in[k] = v
		}
		p, code := e.create(in)
		if code != http.StatusCreated {
			t.Fatalf("create %s: %d", name, code)
		}
		// New posts start as pending; the city page lists approved ones only (ADR 0013).
		if _, err := e.pool.Exec(ctx, `UPDATE posts SET moderation = 'approved' WHERE id = $1`, p.ID); err != nil {
			t.Fatal(err)
		}
		return p
	}
	_, ref := e.upload(jpegBytes(t))
	mkPost("Belgrade-cat", map[string]any{"photo_ids": []string{ref.ID}})
	mkPost("Belgrade-dog", map[string]any{"species": "dog"})
	mkPost("Belgrade-found", map[string]any{"kind": "found"})
	mkPost("Novi-sad-cat", map[string]any{"last_seen_point": map[string]float64{"lat": 45.25, "lon": 19.84}})
	pending := mkPost("Pending-cat", nil)
	if _, err := e.pool.Exec(ctx, `UPDATE posts SET moderation = 'pending' WHERE id = $1`, pending.ID); err != nil {
		t.Fatal(err)
	}
	mkPost("Far-cat", map[string]any{"last_seen_point": map[string]float64{"lat": 44.0, "lon": 20.9}}) // > 60 km from Beograd
	held := mkPost("Held-cat", nil)
	deleted := mkPost("Deleted-cat", nil)
	reunited := mkPost("Reunited-cat", nil)
	expired := mkPost("Expired-cat", nil)
	if _, err := e.pool.Exec(ctx, `UPDATE posts SET moderation = 'held' WHERE id = $1`, held.ID); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.do("DELETE", "/api/v1/posts/"+deleted.ID, deleted.ManageToken, nil); c != http.StatusNoContent && c != 200 {
		t.Fatalf("delete %d", c)
	}
	if c := e.reunite(reunited, map[string]any{"keep": true}); c != 200 {
		t.Fatalf("reunite %d", c)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE posts SET created_at = now() - interval '2 days', expires_at = now() - interval '1 minute' WHERE id = $1`, expired.ID); err != nil {
		t.Fatal(err)
	}

	resp, body := get(t, srv.URL+"/beograd/")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	for _, want := range []string{"Belgrade-cat", "Belgrade-dog", "Belgrade-found", "/api/v1/media/" + ref.ID + ".webp"} {
		if !strings.Contains(body, want) {
			t.Errorf("lacks %s", want)
		}
	}
	for _, bad := range []string{"Novi-sad", "Pending-cat", "Far-cat", "Held-cat", "Deleted-cat", "Reunited-cat", "Expired-cat",
		"SECRET", "064 555 0000", "44.81", "20.46", "Siva macka"} {
		if strings.Contains(body, bad) {
			t.Errorf("page contains %q", bad)
		}
	}
	for k, v := range resp.Header {
		for _, s := range v {
			if strings.Contains(s, "SECRET") {
				t.Errorf("header %s leaks", k)
			}
		}
	}
}
