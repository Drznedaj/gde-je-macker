package posts

// City pages (story 075, ADR 0012): GET /beograd/ (Latin) and /beograd/cirilica/ are server-rendered
// lists of current posts whose nearest city is that city, plus plain advice text, so search engines
// and assistants that do not run JavaScript can read them. A second city is one line in cityPages.
// What a post may show here is the cityPost struct and cityColumns: photo, name, species, date and
// a link to /p/{id}. Never the contact, the free text, coordinates, areas or any token.

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
)

// cityPage is the config of one city page. Name must equal the "name" of the city in cities.json,
// because posts are matched with the same nearest-city rule as the share pages.
type cityPage struct {
	Slug    string // URL path: /{slug}/
	Name    string // as in cities.json (Latin)
	NameCyr string
	In      string // "u Beogradu": the place in the locative case
	InCyr   string
	Enabled bool
	Cities  string // reserved for later: nothing
}

// cityPages: one line per city. Only Beograd is on until there are enough posts elsewhere.
var cityPages = []cityPage{
	{Slug: "beograd", Name: "Beograd", NameCyr: "Београд", In: "Beogradu", InCyr: "Београду", Enabled: true},
}

const (
	cityPerPart      = 24
	cityScanLimit    = 2000 // newest public posts read per request; the city filter runs on these
	cityPagesPerHour = 300
)

// cityColumns is the allow list of what the list query reads from posts (plus the first photo).
// A test pins it; a new column must be added here on purpose.
var cityColumns = []string{"id::text", "kind::text", "species::text", "COALESCE(name, '')",
	"ST_Y(last_seen_point::geometry)", "ST_X(last_seen_point::geometry)", "last_seen_at"}

// cityPost is everything a city page may know about a post. City is filled from the point,
// which is then dropped: coordinates never leave the store.
type cityPost struct {
	ID      string
	Kind    string
	Species string
	Name    string
	City    string
	SeenAt  *time.Time
	PhotoID string
	PhotoW  int
	PhotoH  int
}

var citySelect = `SELECT ` + strings.Join(cityColumns, ", ") + `, ph.pid::text, ph.pw, ph.phh FROM posts
	LEFT JOIN LATERAL (SELECT pp.id AS pid, pp.width AS pw, pp.height AS phh FROM post_photos pp WHERE pp.post_id = posts.id ORDER BY pp.position LIMIT 1) ph ON true
	WHERE ` + publicPredicate + ` AND last_seen_point IS NOT NULL
	ORDER BY last_seen_at DESC, created_at DESC, id DESC LIMIT ` + "2000"

// CityPosts returns the newest public posts with their nearest city. Same visibility as the
// public API: held, rejected, removed, expired, deleted and reunited posts are not selected.
func (s *Store) CityPosts(ctx context.Context) ([]cityPost, error) {
	rows, err := s.pool.Query(ctx, citySelect)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cityPost
	for rows.Next() {
		var p cityPost
		var lat, lon float64
		var ph *string
		var w, h *int
		if err := rows.Scan(&p.ID, &p.Kind, &p.Species, &p.Name, &lat, &lon, &p.SeenAt, &ph, &w, &h); err != nil {
			return nil, err
		}
		p.City = nearestCity(round3(lat), round3(lon))
		if ph != nil && w != nil && h != nil {
			p.PhotoID, p.PhotoW, p.PhotoH = *ph, *w, *h
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

type cityHandler struct {
	lookup  func(ctx context.Context) ([]cityPost, error)
	log     *slog.Logger
	trusted []netip.Prefix
	siteURL string
	now     func() time.Time
	lim     *msgLimits
}

func newCityHandler(h *Handler) *cityHandler {
	c := &cityHandler{lookup: h.store.CityPosts, log: h.log, trusted: h.trusted, siteURL: DefaultSiteURL, now: h.now}
	c.lim = newMsgLimits()
	c.lim.perClient, c.lim.perPost, c.lim.window = cityPagesPerHour, 1<<30, time.Hour
	return c
}

func (c *cityHandler) mount(mux *http.ServeMux) {
	for _, cp := range cityPages {
		if !cp.Enabled {
			continue
		}
		cp := cp
		mux.HandleFunc("GET /"+cp.Slug, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/"+cp.Slug+"/", http.StatusMovedPermanently)
		})
		mux.HandleFunc("GET /"+cp.Slug+"/{$}", func(w http.ResponseWriter, r *http.Request) { c.page(w, r, cp, false) })
		mux.HandleFunc("GET /"+cp.Slug+"/cirilica/{$}", func(w http.ResponseWriter, r *http.Request) { c.page(w, r, cp, true) })
	}
}

// ---- text ----

// latToCyr turns Serbian Latin into Cyrillic. Only our own fixed texts go through it (the copy
// avoids words where "nj", "lj" or "dž" are two letters); pet names are shown as typed.
func latToCyr(s string) string {
	single := map[rune]string{'a': "а", 'b': "б", 'c': "ц", 'č': "ч", 'ć': "ћ", 'd': "д", 'đ': "ђ", 'e': "е", 'f': "ф",
		'g': "г", 'h': "х", 'i': "и", 'j': "ј", 'k': "к", 'l': "л", 'm': "м", 'n': "н", 'o': "о", 'p': "п", 'r': "р",
		's': "с", 'š': "ш", 't': "т", 'u': "у", 'v': "в", 'z': "з", 'ž': "ж"}
	rs := []rune(s)
	var b strings.Builder
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		lo := unicode.ToLower(r)
		up := r != lo
		var next rune
		if i+1 < len(rs) {
			next = unicode.ToLower(rs[i+1])
		}
		pair := ""
		switch {
		case lo == 'l' && next == 'j':
			pair = "љ"
		case lo == 'n' && next == 'j':
			pair = "њ"
		case lo == 'd' && next == 'ž':
			pair = "џ"
		}
		if pair != "" {
			if up {
				pair = strings.ToUpper(pair)
			}
			b.WriteString(pair)
			i++
			continue
		}
		c, ok := single[lo]
		if !ok {
			b.WriteRune(r)
			continue
		}
		if up {
			c = strings.ToUpper(c)
		}
		b.WriteString(c)
	}
	return b.String()
}

type cityCard struct {
	Href, Photo, Alt, Name, Species, Date, Noimg string
	W, H                                         int
	HasPhoto                                     bool
}

type citySection struct {
	Title, Empty string
	Cards        []cityCard
}

type cityGuide struct {
	Title string
	Items []string
}

type cityData struct {
	Lang, Title, Desc, Heading, Lead     string
	Canonical, AltLat, AltCyr, Image     string
	Brand, Home, Switch                  string
	LatLabel, CyrLabel, Privacy, Back    string
	BtnLost, BtnFound, BtnMap, BtnReport string
	LostURL, FoundURL, MapURL            string
	Sections                             []citySection
	Guides                               []cityGuide
	Alerts                               cityGuide
	Cyr                                  bool
}

var cityTmpl = template.Must(template.New("city").Parse(`<!doctype html>
<html lang="{{.Lang}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<meta name="description" content="{{.Desc}}">
<link rel="canonical" href="{{.Canonical}}">
<link rel="alternate" hreflang="sr-Latn" href="{{.AltLat}}">
<link rel="alternate" hreflang="sr-Cyrl" href="{{.AltCyr}}">
<link rel="alternate" hreflang="x-default" href="{{.AltLat}}">
<meta property="og:type" content="website">
<meta property="og:site_name" content="Gde je Mačker">
<meta property="og:locale" content="sr_RS">
<meta property="og:title" content="{{.Title}}">
<meta property="og:description" content="{{.Desc}}">
<meta property="og:url" content="{{.Canonical}}">
<meta property="og:image" content="{{.Image}}">
<meta property="og:image:width" content="1200">
<meta property="og:image:height" content="630">
<meta name="twitter:card" content="summary_large_image">
<meta name="twitter:title" content="{{.Title}}">
<meta name="twitter:description" content="{{.Desc}}">
<meta name="twitter:image" content="{{.Image}}">
<link rel="icon" href="/favicon.ico" sizes="32x32">
<link rel="icon" href="/favicon.svg" type="image/svg+xml">
<link rel="stylesheet" href="/css/tokens.css">
<link rel="stylesheet" href="/css/city.css">
</head>
<body class="city">
<header class="city-head">
<a class="city-brand" href="{{.Home}}">{{.Brand}}</a>
<nav class="city-lang" aria-label="{{.Switch}}">
<a href="{{.AltLat}}" lang="sr-Latn" hreflang="sr-Latn"{{if not .Cyr}} aria-current="page"{{end}}>{{.LatLabel}}</a>
<a href="{{.AltCyr}}" lang="sr-Cyrl" hreflang="sr-Cyrl"{{if .Cyr}} aria-current="page"{{end}}>{{.CyrLabel}}</a>
</nav>
</header>
<main class="city-main">
<h1>{{.Heading}}</h1>
<p class="city-lead">{{.Lead}}</p>
<div class="city-actions">
<a class="primary" href="{{.LostURL}}">{{.BtnLost}}</a>
<a class="primary" href="{{.FoundURL}}">{{.BtnFound}}</a>
<a class="secondary" href="{{.MapURL}}">{{.BtnMap}}</a>
</div>
{{range .Sections}}<section class="city-section">
<h2>{{.Title}}</h2>
{{if .Cards}}<ul class="city-list">
{{range .Cards}}<li class="city-card"><a class="city-card-link" href="{{.Href}}">
{{if .HasPhoto}}<img class="city-pic" src="{{.Photo}}" width="{{.W}}" height="{{.H}}" loading="lazy" decoding="async" alt="{{.Alt}}">{{else}}<span class="city-nopic">{{.Noimg}}</span>{{end}}
<span class="city-name">{{.Name}}</span>
<span class="city-meta">{{.Species}} · {{.Date}}</span>
</a></li>
{{end}}</ul>
{{else}}<p class="city-empty">{{.Empty}}</p>
<a class="primary" href="{{$.LostURL}}">{{$.BtnReport}}</a>
{{end}}</section>
{{end}}{{range .Guides}}<section class="city-guide">
<h2>{{.Title}}</h2>
<ol>
{{range .Items}}<li>{{.}}</li>
{{end}}</ol>
</section>
{{end}}<section class="city-guide">
<h2>{{.Alerts.Title}}</h2>
<ul>
{{range .Alerts.Items}}<li>{{.}}</li>
{{end}}</ul>
</section>
</main>
<footer class="city-foot">
<a href="{{.Home}}">{{.Back}}</a> · <a href="/privatnost/">{{.Privacy}}</a>
</footer>
</body>
</html>
`))

func (c *cityHandler) page(w http.ResponseWriter, r *http.Request, cp cityPage, cyr bool) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	k64, k48 := c.lim.clientKeys(r, c.trusted)
	if !c.lim.allowK("city", k64, k48, c.now()) {
		w.Header().Set("Retry-After", "600")
		http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
		return
	}
	posts, err := c.lookup(r.Context())
	if err != nil {
		c.log.Error("city lookup failed", "reason", httpapi.SafeErr(err))
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	d := c.build(cp, cyr, posts)
	var buf bytes.Buffer
	if err := cityTmpl.Execute(&buf, d); err != nil {
		c.log.Error("city page render failed", "reason", httpapi.SafeErr(err))
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// Always revalidated: a deleted, held or expired post is gone at the next request, and so is its
	// photo (the media route answers 404 for it). Nothing here is cached by a shared cache.
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// pick takes the newest posts of one part, at most cityPerPart, in the order given (newest first).
func pick(posts []cityPost, city string, keep func(cityPost) bool) []cityPost {
	var out []cityPost
	for _, p := range posts {
		if p.City != city || !keep(p) {
			continue
		}
		if out = append(out, p); len(out) == cityPerPart {
			break
		}
	}
	return out
}

func (c *cityHandler) build(cp cityPage, cyr bool, posts []cityPost) cityData {
	tr := func(s string) string {
		if cyr {
			return latToCyr(s)
		}
		return s
	}
	in, name := cp.In, cp.Name
	if cyr {
		in, name = cp.InCyr, cp.NameCyr
	}
	_ = name
	cityParam := "city=" + cp.Slug
	d := cityData{
		Cyr:       cyr,
		Lang:      map[bool]string{false: "sr-Latn", true: "sr-Cyrl"}[cyr],
		Canonical: c.siteURL + "/" + cp.Slug + "/",
		AltLat:    c.siteURL + "/" + cp.Slug + "/",
		AltCyr:    c.siteURL + "/" + cp.Slug + "/cirilica/",
		Image:     c.siteURL + "/img/og-image.png",
		Brand:     "Gde je Mačker", Home: "/",
		LatLabel: "Latinica", CyrLabel: "Ћирилица",
		Switch:  tr("Izbor pisma"),
		Privacy: tr("Privatnost"), Back: tr("Nazad na mapu"),
		LostURL: "/?" + cityParam + "&new=lost", FoundURL: "/?" + cityParam + "&new=found", MapURL: "/?" + cityParam,
		BtnLost: tr("Nestao mi je ljubimac"), BtnFound: tr("Našao sam"), BtnMap: tr("Otvori mapu"),
		BtnReport: tr("Prijavite ljubimca"),
	}
	if cyr {
		d.Brand = "Где је Мачкер"
		d.Canonical = d.AltCyr
		d.Home += "?lang=sr-Cyrl"
	} else {
		d.Home += "?lang=sr-Latn"
	}
	d.Title = tr("Nestali i pronađeni psi i mačke u "+cp.In) + " | " + d.Brand
	if cyr {
		d.Title = latToCyr("Nestali i pronađeni psi i mačke u ") + cp.InCyr + " | " + d.Brand
	} else {
		d.Title = "Nestali i pronađeni psi i mačke u " + in + " | " + d.Brand
	}
	pre := func(s string) string { // a Latin text that ends with the city name in the locative
		if cyr {
			return latToCyr(s) + in
		}
		return s + in
	}
	d.Heading = strings.TrimSuffix(d.Title, " | "+d.Brand)
	d.Desc = pre("Pogledajte nestale i pronađene pse i mačke u ") + tr(". Šta da uradite prvih sati i kako da besplatno prijavite ljubimca.")
	d.Lead = pre("Ovde su oglasi za nestale i pronađene pse i mačke u ") + tr(". Oglas može da postavi svako, besplatno, bez naloga.")

	card := func(p cityPost) cityCard {
		nm := cleanName(p.Name)
		sp := tr("Pas")
		if p.Species == "cat" {
			sp = tr("Mačka")
		}
		show := nm
		if show == "" {
			show = tr("Bez imena")
		}
		cc := cityCard{Href: "/p/" + p.ID, Name: show, Species: sp, Noimg: tr("Bez fotografije")}
		if p.SeenAt != nil {
			cc.Date = shareDate(*p.SeenAt)
		}
		if p.PhotoID != "" {
			cc.HasPhoto, cc.Photo, cc.W, cc.H = true, photoURL(p.PhotoID), p.PhotoW, p.PhotoH
			cc.Alt = sp + ": " + show
		}
		return cc
	}
	cards := func(ps []cityPost) []cityCard {
		var out []cityCard
		for _, p := range ps {
			out = append(out, card(p))
		}
		return out
	}
	lost := func(sp string) func(cityPost) bool {
		return func(p cityPost) bool { return p.Kind == "lost" && p.Species == sp }
	}
	d.Sections = []citySection{
		{Title: tr("Nestali psi"), Cards: cards(pick(posts, cp.Name, lost("dog"))),
			Empty: pre("Trenutno nema prijavljenih nestalih pasa u ")},
		{Title: tr("Nestale mačke"), Cards: cards(pick(posts, cp.Name, lost("cat"))),
			Empty: pre("Trenutno nema prijavljenih nestalih mačaka u ")},
		{Title: tr("Pronađeni ljubimci"), Cards: cards(pick(posts, cp.Name, func(p cityPost) bool { return p.Kind == "found" })),
			Empty: pre("Trenutno nema prijavljenih pronađenih ljubimaca u ")},
	}
	for i := range d.Sections {
		if len(d.Sections[i].Cards) == 0 {
			d.Sections[i].Empty += tr(".")
		}
	}
	trs := func(in ...string) []string {
		out := make([]string, len(in))
		for i, s := range in {
			out[i] = tr(s)
		}
		return out
	}
	d.Guides = []cityGuide{
		{Title: tr("Šta da uradite kad vam nestane pas"), Items: trs(
			"Prvo dobro pretražite okolinu: zovite ga po imenu, proverite dvorišta, podrume i prostor ispod parkiranih automobila.",
			"Što pre prijavite nestanak ovde, sa jasnom fotografijom i mestom gde ste ga poslednji put videli.",
			"Pitajte komšije, čuvare zgrada i obližnje radnje, i okačite oglas u komšiluku.",
			"Ostavite blizu mesta nestanka nešto što miriše na vas ili na kuću, na primer njegovu ćebad.",
			"Javite se obližnjim veterinarima i skloništima da znaju kako vaš pas izgleda.",
			"Ne odustajte posle prvog dana. Nastavite da proveravate mesta gde voli da ide.")},
		{Title: tr("Šta da uradite kad vam nestane mačka"), Items: trs(
			"Mačke se često kriju vrlo blizu kuće. Prvo pretražite podrume, garaže, tavane, žbunje i prostor ispod automobila.",
			"Tražite je uveče i noću, kad je tiše, uz baterijsku lampu, i zovite je tihim glasom.",
			"Ostavite kod ulaza hranu, vodu i nešto što miriše na vas, jer se mačke često vrate same.",
			"Prijavite nestanak ovde sa jasnom fotografijom i opišite znake po kojima se prepoznaje.",
			"Pitajte komšije i pogledajte da li je neko slučajno zatvorio u šupu ili garažu.",
			"Ne odustajte posle prvog dana. Mačke se ponekad pojave tek posle više dana.")},
		{Title: tr("Šta da uradite kad nađete ljubimca"), Items: trs(
			"Ako je bezbedno, privremeno ga primite. Uplašenoj životinji ne prilazite na silu.",
			"Fotografišite ga i odmah prijavite ovde na dugme Našao sam, da ga vlasnik može pronaći.",
			"Odvedite ga kod veterinara da proveri ima li mikročip. Tako se vlasnik često najbrže pronađe.",
			"Ne predajte ljubimca nikome bez provere da je njegov vlasnik. Tražite da opiše znake koji nisu u oglasu ili da pokaže ranije fotografije.",
			"Budite oprezni ako neko traži novac unapred, pre nego što vidite ljubimca ili ga vratite.")},
	}
	d.Alerts = cityGuide{Title: tr("Kako rade obaveštenja"), Items: trs(
		"Oglas se na mapi vidi čim ga postavite.",
		"Ljudi u blizini koji su uključili obaveštenja dobijaju poruku kad se oglas proveri.",
		"Ne treba vam nalog, a broj telefona ne morate da ostavite.",
		"Vašu tačnu lokaciju ne čuvamo. Uređaj prati samo šire područje, a tačno poređenje radi na samom telefonu.")}
	return d
}

var errCityUnknown = errors.New("unknown city")
