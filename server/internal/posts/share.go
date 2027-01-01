package posts

// Server-rendered share pages (story 074, ADR 0011): GET /p/{id} is a small HTML page
// with link-preview tags, GET /p/{id}/slika.jpg is the preview picture. Both show only
// what a public post may show to anyone: kind, species, the pet's name, the nearest city
// of the app's own list and the date last seen. Never the contact, the free text, the
// exact place, chip data or any token. The list of what is selected is the shareView
// struct and its SQL: fields that are not selected cannot leak.

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"
	_ "time/tzdata" // the container image has no zoneinfo

	"github.com/gen2brain/webp"
	"github.com/jackc/pgx/v5"
	"golang.org/x/image/draw"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

const (
	// DefaultSiteURL is the public origin used for absolute URLs in the tags.
	DefaultSiteURL = "https://gdejemacker.rs"

	shareImgW, shareImgH = 1200, 630
	shareMaxConcurrent   = 2
	shareMaxPixels       = 4_000_000 // stored photos are at most 1280 on a side
	shareMaxName         = 80
	sharePicCache        = "public, max-age=300, must-revalidate"
	shareWaitFor         = 3 * time.Second // how long a picture waits for a free slot
	shareMaxWaiting      = 16              // pictures allowed to wait at the same time

	sharePagesPerHour = 600 // link-preview robots share addresses, so this is generous
	sharePicsPerHour  = 120
)

// shareBG is the app's primary colour (web/css/tokens.css --primary).
var shareBG = color.RGBA{0x4F, 0x46, 0xE5, 0xFF}

//go:embed cities.json
var citiesJSON []byte

type shareCity struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
}

var shareCities = func() []shareCity {
	var c []shareCity
	if err := json.Unmarshal(citiesJSON, &c); err != nil || len(c) == 0 {
		panic("posts: embedded cities.json is broken")
	}
	return c
}()

// nearestCity names the closest city of the app's list. Coordinates never leave this function.
func nearestCity(lat, lon float64) string {
	best, bestD := "", math.MaxFloat64
	for _, c := range shareCities {
		// Equirectangular distance is plenty to rank cities inside Serbia.
		dx := (lon - c.Lon) * math.Cos(lat*math.Pi/180)
		dy := lat - c.Lat
		if d := dx*dx + dy*dy; d < bestD {
			best, bestD = c.Name, d
		}
	}
	return best
}

// shareView is everything the share routes may know about a post.
type shareView struct {
	Reunited bool // a kept reunited post (ADR 0005): name and cover photo only
	Kind     string
	Species  string
	Name     string
	City     string
	SeenAt   *time.Time
	PhotoID  string // "" = no photo
}

var shareSelect = `SELECT status::text, COALESCE(kind::text, ''), COALESCE(species::text, ''), COALESCE(name, ''),
	ST_Y(last_seen_point::geometry), ST_X(last_seen_point::geometry), last_seen_at,
	COALESCE((SELECT pp.id::text FROM post_photos pp WHERE pp.post_id = posts.id ORDER BY pp.position LIMIT 1), '')
	FROM posts WHERE id = $1 AND ((` + publicPredicate + `) OR (` + keptPredicate("") + `))`

// ShareView returns the share facts of a post that is public (as GET /posts/{id}) or a kept
// reunited post; errNotFound otherwise, for every reason alike.
func (s *Store) ShareView(ctx context.Context, id string) (shareView, error) {
	var v shareView
	var status string
	var lat, lon *float64
	err := s.pool.QueryRow(ctx, shareSelect, id).Scan(&status, &v.Kind, &v.Species, &v.Name, &lat, &lon, &v.SeenAt, &v.PhotoID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return shareView{}, errNotFound
		}
		return shareView{}, err
	}
	if status == "reunited" {
		return shareView{Reunited: true, Name: v.Name, PhotoID: v.PhotoID}, nil
	}
	if lat != nil && lon != nil {
		v.City = nearestCity(round3(*lat), round3(*lon)) // rounded, like every public answer
	}
	return v, nil
}

// shareHandler serves the two routes. lookup answers errNotFound for anything not public.
type shareHandler struct {
	lookup  func(ctx context.Context, id string) (shareView, error)
	files   storage.Store
	log     *slog.Logger
	trusted []netip.Prefix
	siteURL string
	now     func() time.Time
	sem     chan struct{}
	wait    time.Duration // max wait for a free slot; 0 = answer 503 at once
	maxWait int32         // cap on waiting requests
	waiting atomic.Int32
	pageLim *msgLimits
	picLim  *msgLimits
}

func newShareHandler(h *Handler) *shareHandler {
	s := &shareHandler{lookup: h.store.ShareView, files: h.store.photos, log: h.log, trusted: h.trusted,
		siteURL: DefaultSiteURL, now: h.now, sem: make(chan struct{}, shareMaxConcurrent),
		wait: shareWaitFor, maxWait: shareMaxWaiting}
	s.pageLim, s.picLim = newMsgLimits(), newMsgLimits()
	s.pageLim.perClient, s.pageLim.perPost, s.pageLim.window = sharePagesPerHour, 1<<30, time.Hour
	s.picLim.perClient, s.picLim.perPost, s.picLim.window = sharePicsPerHour, 1<<30, time.Hour
	return s
}

// SetSiteURL sets the public origin for absolute URLs (SITE_URL). Call before MountRoot.
func (h *Handler) SetSiteURL(u string) { h.siteURL = strings.TrimRight(u, "/") }

// MountRoot registers the share routes on the root mux (not under /api/v1).
func (h *Handler) MountRoot(mux *http.ServeMux) {
	s := newShareHandler(h)
	if h.siteURL != "" {
		s.siteURL = h.siteURL
	}
	s.mount(mux)
	c := newCityHandler(h)
	if h.siteURL != "" {
		c.siteURL = h.siteURL
	}
	c.mount(mux)
}

func (s *shareHandler) mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /p/{id}", s.page)
	mux.HandleFunc("GET /p/{id}/slika.jpg", s.picture)
}

func (s *shareHandler) common(w http.ResponseWriter) {
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func (s *shareHandler) limited(w http.ResponseWriter, r *http.Request, l *msgLimits) (k64, k48 string, ok bool) {
	k64, k48 = l.clientKeys(r, s.trusted)
	if !l.allowK("share", k64, k48, s.now()) {
		w.Header().Set("Retry-After", "600")
		http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
		return "", "", false
	}
	return k64, k48, true
}

// ---- text ----

func cleanName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == ' ' || r == ' ' {
			r = ' '
		}
		b.WriteRune(r)
	}
	f := strings.Join(strings.Fields(b.String()), " ")
	if rs := []rune(f); len(rs) > shareMaxName {
		f = strings.TrimSpace(string(rs[:shareMaxName]))
	}
	return f
}

func shareDate(t time.Time) string {
	if loc, err := time.LoadLocation("Europe/Belgrade"); err == nil {
		t = t.In(loc)
	}
	return fmt.Sprintf("%d. %d. %d.", t.Day(), int(t.Month()), t.Year())
}

// shareText builds the title and description in Serbian Latin.
func shareText(v shareView) (title, desc string) {
	name := cleanName(v.Name)
	if v.Reunited {
		if name == "" {
			return "Ljubimac je ponovo kod kuće", "Pomogli smo da se pronađu."
		}
		return name + " je ponovo kod kuće", "Pomogli smo da se pronađu."
	}
	cat := v.Species == "cat"
	noun, lostW, foundW := "pas", "Nestao", "Pronađen"
	if cat {
		noun, lostW, foundW = "mačka", "Nestala", "Pronađena"
	}
	word := lostW
	if v.Kind == "found" {
		word = foundW
	}
	title = word + " " + noun
	if name != "" {
		title += ": " + name
	}
	if v.City != "" {
		title += ", " + v.City
	}
	d := strings.ToUpper(noun[:1]) + noun[1:]
	if name != "" {
		d += " " + name
	}
	if v.City != "" {
		d += ", " + v.City
	}
	d += "."
	if v.SeenAt != nil {
		when := shareDate(*v.SeenAt)
		switch {
		case v.Kind == "found":
			d += " " + foundW + " " + when
		case cat:
			d += " Poslednji put viđena " + when
		default:
			d += " Poslednji put viđen " + when
		}
	}
	switch {
	case v.Kind == "found" && cat:
		d += " Pogledajte oglas i javite se ako je ovo vaša mačka."
	case v.Kind == "found":
		d += " Pogledajte oglas i javite se ako je ovo vaš pas."
	case cat:
		d += " Pogledajte oglas i javite se vlasniku ako je vidite."
	default:
		d += " Pogledajte oglas i javite se vlasniku ako ga vidite."
	}
	return title, d
}

// ---- page ----

type pageData struct {
	OGTitle, OGDesc string // link-preview tags; on the "not available" page they differ from Title
	Heading, Para   string // "not available" page: heading and sentence

	Title, Desc, URL, Image, Alt, Home string
	ImgW, ImgH                         int
	OwnPic                             bool // the page shows its own picture
	Script                             bool // the redirect script is useful
	Link                               string
	LinkText                           string
	Facts                              string
}

var pageTmpl = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="sr-Latn">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} | Gde je Mačker</title>
<link rel="stylesheet" href="/css/tokens.css">
<link rel="stylesheet" href="/css/share.css">
<meta name="description" content="{{.OGDesc}}">
<meta name="robots" content="noindex">
<link rel="icon" href="/img/apple-touch-icon.png">
<meta property="og:type" content="website">
<meta property="og:site_name" content="Gde je Mačker">
<meta property="og:locale" content="sr_RS">
<meta property="og:title" content="{{.OGTitle}}">
<meta property="og:description" content="{{.OGDesc}}">
<meta property="og:url" content="{{.URL}}">
<meta property="og:image" content="{{.Image}}">
<meta property="og:image:width" content="{{.ImgW}}">
<meta property="og:image:height" content="{{.ImgH}}">
<meta property="og:image:alt" content="{{.Alt}}">
<meta name="twitter:card" content="summary_large_image">
<meta name="twitter:title" content="{{.OGTitle}}">
<meta name="twitter:description" content="{{.OGDesc}}">
<meta name="twitter:image" content="{{.Image}}">
{{if .Script}}<script src="/js/share-open.js" defer></script>
{{end}}</head>
<body class="share">
<main class="share-card">
<p class="share-brand">Gde je Mačker</p>
<h1>{{if .Heading}}{{.Heading}}{{else}}{{.Title}}{{end}}</h1>
{{if .OwnPic}}<img class="share-pic" src="{{.Image}}" width="600" alt="{{.Alt}}">
{{end}}{{if .Para}}<p>{{.Para}}</p>
{{end}}{{if .Facts}}<p>{{.Facts}}</p>
{{end}}<a class="primary" href="{{.Link}}">{{.LinkText}}</a>
<p class="share-legal"><a href="/privatnost/">Privatnost</a></p>
</main>
</body>
</html>
`))

func (s *shareHandler) writePage(w http.ResponseWriter, status int, d pageData) {
	var buf bytes.Buffer
	if err := pageTmpl.Execute(&buf, d); err != nil {
		s.log.Error("share page render failed", "reason", httpapi.SafeErr(err))
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func (s *shareHandler) notFound(w http.ResponseWriter) {
	const gen = "Besplatna mapa nestalih i pronađenih pasa i mačaka u Srbiji."
	s.writePage(w, http.StatusNotFound, pageData{
		Title: "Ovaj oglas trenutno nije dostupan", Heading: "Ovaj oglas trenutno nije dostupan",
		Para:    "Možda još čeka proveru, ljubimac je pronađen ili je oglas istekao.",
		OGTitle: "Gde je Mačker", OGDesc: gen, Desc: gen,
		URL: s.siteURL + "/", Image: s.siteURL + "/img/og-image.png", ImgW: shareImgW, ImgH: shareImgH,
		Alt:  "Gde je Mačker: mapa nestalih i pronađenih ljubimaca u Srbiji",
		Link: "/", LinkText: "Pogledajte mapu",
	})
}

func (s *shareHandler) page(w http.ResponseWriter, r *http.Request) {
	s.common(w)
	if _, _, ok := s.limited(w, r, s.pageLim); !ok {
		return
	}
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		s.notFound(w)
		return
	}
	v, err := s.lookup(r.Context(), id)
	if errors.Is(err, errNotFound) {
		s.notFound(w)
		return
	}
	if err != nil {
		s.log.Error("share lookup failed", "reason", httpapi.SafeErr(err))
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	title, desc := shareText(v)
	d := pageData{Title: title, Desc: desc, OGTitle: title, OGDesc: desc, URL: s.siteURL + "/p/" + id,
		Image: s.siteURL + "/img/og-image.png", ImgW: shareImgW, ImgH: shareImgH,
		Alt: title, Facts: desc, Link: "/#/p/" + id, LinkText: "Pogledajte oglas", Script: true}
	if v.PhotoID != "" {
		d.Image, d.OwnPic = s.siteURL+"/p/"+id+"/slika.jpg", true
	}
	if v.Reunited {
		// A kept post has no detail view in the app: the page only shows the happy end.
		d.Link, d.LinkText, d.Script, d.Facts = "/", "Pogledajte mapu", false, desc
	}
	s.writePage(w, http.StatusOK, d)
}

// ---- picture ----

func (s *shareHandler) picture(w http.ResponseWriter, r *http.Request) {
	s.common(w)
	k64, k48, ok := s.limited(w, r, s.picLim)
	if !ok {
		return
	}
	id := r.PathValue("id")
	gone := func() {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Not Found", http.StatusNotFound)
	}
	if !uuidRe.MatchString(id) {
		gone()
		return
	}
	v, err := s.lookup(r.Context(), id)
	if errors.Is(err, errNotFound) || (err == nil && v.PhotoID == "") {
		gone()
		return
	}
	if err != nil {
		s.log.Error("share lookup failed", "reason", httpapi.SafeErr(err))
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if !s.acquire(r.Context()) {
		s.picLim.refundK("share", k64, k48)
		if r.Context().Err() != nil {
			return // the client left while waiting
		}
		w.Header().Set("Retry-After", "2")
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}
	defer func() { <-s.sem }()
	src, err := s.loadPhoto(r.Context(), v.PhotoID)
	if errors.Is(err, storage.ErrNotFound) {
		gone()
		return
	}
	if err != nil {
		s.log.Warn("share picture failed", "reason", httpapi.SafeErr(err))
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	out, err := renderShareJPEG(src)
	if err != nil {
		s.log.Error("share picture encode failed", "reason", httpapi.SafeErr(err))
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", sharePicCache)
	w.Header().Set("Content-Length", fmt.Sprint(len(out)))
	_, _ = w.Write(out)
}

// acquire takes a render slot. A free slot is taken at once; otherwise the request waits
// up to s.wait (a preview robot often asks for several pictures together) as one of at
// most s.maxWait waiters, and stops when the client closes the connection.
func (s *shareHandler) acquire(ctx context.Context) bool {
	select {
	case s.sem <- struct{}{}:
		return true
	default:
	}
	if s.wait <= 0 {
		return false
	}
	if s.waiting.Add(1) > s.maxWait {
		s.waiting.Add(-1)
		return false
	}
	defer s.waiting.Add(-1)
	t := time.NewTimer(s.wait)
	defer t.Stop()
	select {
	case s.sem <- struct{}{}:
		return true
	case <-t.C:
		return false
	case <-ctx.Done():
		return false
	}
}

var errShareImage = errors.New("stored photo unusable")

// loadPhoto reads and decodes a stored WebP under size and pixel limits.
func (s *shareHandler) loadPhoto(ctx context.Context, photoID string) (image.Image, error) {
	f, meta, err := s.files.Open(ctx, photoKey(photoID))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if meta.Size > maxServedPhoto {
		return nil, errShareImage
	}
	data, err := io.ReadAll(io.LimitReader(f, maxServedPhoto+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxServedPhoto {
		return nil, errShareImage
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > shareMaxPixels {
		return nil, errShareImage
	}
	img, err := webp.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errShareImage
	}
	return img, nil
}

// renderShareJPEG puts the whole photo, centred, on a plain 1200x630 canvas. The JPEG
// encoder writes no metadata, and nothing from the source file is copied.
func renderShareJPEG(src image.Image) ([]byte, error) {
	canvas := image.NewRGBA(image.Rect(0, 0, shareImgW, shareImgH))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(shareBG), image.Point{}, draw.Src)
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, errShareImage
	}
	scale := math.Min(float64(shareImgW)/float64(b.Dx()), float64(shareImgH)/float64(b.Dy()))
	w, h := max(1, int(math.Round(float64(b.Dx())*scale))), max(1, int(math.Round(float64(b.Dy())*scale)))
	w, h = min(w, shareImgW), min(h, shareImgH)
	x, y := (shareImgW-w)/2, (shareImgH-h)/2
	draw.CatmullRom.Scale(canvas, image.Rect(x, y, x+w, y+h), src, b, draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
