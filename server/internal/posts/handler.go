// Package posts implements the posts and photos API (story 001).
package posts

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/moderation"
	"github.com/Drznedaj/gde-je-macker/server/internal/photos"
	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

const (
	maxJSONBytes = 64 << 10
	// Photo uploads and re-encoding get longer deadlines than the server-wide
	// defaults, which stay in force for every other route.
	photoReadDeadline  = 20 * time.Second // the whole body must arrive within this
	photoWriteDeadline = 60 * time.Second

	// Decoding an upload is memory-hungry, so only a few run at once; the rest
	// wait up to photoQueueWait and then get 503. The body is read before a
	// slot is taken, with at most uploadMemory kept in memory.
	defaultPhotoConcurrency = 4
	// At most maxUploadReads request bodies are read at the same time.
	maxUploadReads = 32
	// uploadDirName is the handler's own spool directory inside os.TempDir().
	uploadDirName  = "gdm-uploads"
	photoQueueWait = 5 * time.Second
	// Per-client uploads per hour (in memory, hashed key, never logged).
	photosPerClient = 30
	// OrphanPhotoAge is how long an upload may stay unattached to a post.
	OrphanPhotoAge = time.Hour

	// maxServedPhoto is the largest object the media handler will serve.
	maxServedPhoto = 8 << 20
	// At most defaultMediaConcurrency media responses run at once
	// (MEDIA_MAX_CONCURRENT); a request waits up to mediaQueueWait for a slot,
	// then gets 503. mediaWriteDeadline bounds how long a client may take to
	// receive one response.
	defaultMediaConcurrency = 32
	mediaQueueWait          = 2 * time.Second
	mediaWriteDeadline      = 30 * time.Second
	// mediaCacheControl keeps a deleted photo from living long in caches (docs/storage.md, Caching).
	mediaCacheControl = "public, max-age=300, must-revalidate"

	defaultLimit = 100
	maxLimit     = 500
)

// Handler serves the posts API.
type Handler struct {
	store *Store
	log   *slog.Logger
	now   func() time.Time

	limits      *msgLimits
	chipLimits  *msgLimits     // chip claim attempts per post and sender per day
	chipSets    *chipSetLimits // chip number sets per sender and per post per day
	photoLimits *msgLimits
	createLim   *createLimits              // new posts per client and globally; nil = unlimited
	editLim     *msgLimits                 // edits plus renews per post per day; nil = unlimited
	manageLim   *msgLimits                 // manage-token checks per client per hour; nil = unlimited
	reportLimit *msgLimits                 // post reports per client per hour
	reporter    *moderation.ReporterHasher // daily-rotating anonymous reporter hash
	photoSem    chan struct{}
	readSem     chan struct{} // upload bodies being read; nil = no cap
	uploadDir   string        // spool directory for raw uploads ("" = OS temp dir, tests only)
	uploadOff   bool          // no safe spool directory: uploads answer 503
	photoWait   time.Duration
	mediaSem    chan struct{} // nil = no cap
	mediaWait   time.Duration
	trusted     []netip.Prefix    // proxies whose X-Forwarded-For is believed
	endpointOK  func(string) bool // push host allowlist for owner-push endpoints; nil = format check only
	push        Pusher            // nil = owner push not configured
	spawn       func(func())      // runs push delivery; tests make it synchronous
	siteURL     string            // public origin for the share pages; "" = DefaultSiteURL
}

// New creates a Handler that keeps photos in the given storage driver.
func New(pool *pgxpool.Pool, files storage.Store, log *slog.Logger) *Handler {
	dir, err := privateUploadDir(filepath.Join(os.TempDir(), uploadDirName))
	if err != nil {
		log.Warn("upload spool directory refused", "reason", httpapi.SafeErr(err))
	}
	return &Handler{store: &Store{pool: pool, photos: files}, log: log, now: time.Now, uploadOff: dir == "",
		readSem: make(chan struct{}, maxUploadReads), uploadDir: dir,
		limits: newMsgLimits(), photoLimits: newPhotoLimits(), chipLimits: newChipLimits(), chipSets: newChipSetLimits(),
		createLim: newCreateLimits(), editLim: newEditLimits(),
		manageLim: newManageCheckLimits(), reportLimit: newReportLimits(), reporter: moderation.NewReporterHasher(),
		photoSem: make(chan struct{}, defaultPhotoConcurrency), photoWait: photoQueueWait,
		mediaSem: make(chan struct{}, defaultMediaConcurrency), mediaWait: mediaQueueWait,
		trusted: defaultTrusted, spawn: func(f func()) { go f() }}
}

// UploadsAvailable reports whether a safe spool directory exists, so photo
// uploads can work. Production startup refuses to run without it.
func (h *Handler) UploadsAvailable() bool { return !h.uploadOff }

// SetMediaConcurrency caps simultaneous media responses. Call it before serving.
func (h *Handler) SetMediaConcurrency(n int) {
	if n < 1 {
		n = 1
	}
	h.mediaSem = make(chan struct{}, n)
}

// SetTrustedProxies sets which peers may supply X-Forwarded-For.
func (h *Handler) SetTrustedProxies(p []netip.Prefix) { h.trusted = p }

// SetPhotoConcurrency caps how many photos are decoded at the same time.
// Call it before serving requests.
func (h *Handler) SetPhotoConcurrency(n int) {
	if n < 1 {
		n = 1
	}
	h.photoSem = make(chan struct{}, n)
}

// SetEndpointCheck sets the push host allowlist check for owner-push endpoints
// (push.AllowedEndpoint; the posts package cannot import push). nil = format
// check only.
func (h *Handler) SetEndpointCheck(f func(string) bool) { h.endpointOK = f }

// SweepOwnerPush deletes webpush owner-push endpoints that fail the allowlist
// check and returns how many were removed. Run once at startup.
func (h *Handler) SweepOwnerPush(ctx context.Context) (int64, error) {
	if h.endpointOK == nil {
		return 0, nil
	}
	return h.store.sweepOwnerPush(ctx, h.endpointOK, "")
}

// SetPusher sets the transport used for owner push notifications.
func (h *Handler) SetPusher(p Pusher) { h.push = p }

// Mount registers the routes on the /api/v1 mux (paths are relative to it).
func (h *Handler) Mount(v1 *http.ServeMux) {
	v1.HandleFunc("POST /photos", h.uploadPhoto)
	v1.HandleFunc("GET /media/{file}", h.servePhoto)
	v1.HandleFunc("GET /posts", h.list)
	v1.HandleFunc("POST /posts", h.create)
	v1.HandleFunc("GET /posts/{id}", h.get)
	v1.HandleFunc("PATCH /posts/{id}", h.update)
	v1.HandleFunc("DELETE /posts/{id}", h.delete)
	v1.HandleFunc("GET /posts/{id}/manage", h.checkManage)
	v1.HandleFunc("POST /posts/{id}/report", h.reportPost)
	v1.HandleFunc("POST /posts/{id}/renew", h.renew)
	v1.HandleFunc("POST /posts/{id}/reunite", h.reunite)
	v1.HandleFunc("GET /reunited", h.listReunited)
	v1.HandleFunc("POST /posts/{id}/messages", h.postMessage)
	v1.HandleFunc("GET /posts/{id}/messages", h.listMessages)
	v1.HandleFunc("DELETE /posts/{id}/messages/{mid}", h.deleteMessage)
	v1.HandleFunc("POST /posts/{id}/messages/{mid}/report", h.reportMessage)
	v1.HandleFunc("PUT /posts/{id}/owner-push", h.putOwnerPush)
	v1.HandleFunc("DELETE /posts/{id}/owner-push", h.deleteOwnerPush)
}

// RunExpiry marks posts expired every interval until ctx ends.
func (h *Handler) RunExpiry(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if n, err := h.store.ExpireDue(ctx); err != nil && ctx.Err() == nil {
			h.log.Warn("expiry sweep failed", "reason", httpapi.SafeErr(err))
		} else if n > 0 {
			h.log.Info("posts expired", "count", n)
		}
		if n, err := h.store.SweepOrphanPhotos(ctx, h.now().Add(-OrphanPhotoAge)); err != nil && ctx.Err() == nil {
			h.log.Warn("orphan photo sweep failed", "reason", httpapi.SafeErr(err))
		} else if n > 0 {
			h.log.Info("orphan photos deleted", "count", n)
		}
		if n, err := h.store.SweepRetention(ctx); err != nil && ctx.Err() == nil {
			h.log.Warn("retention sweep failed", "reason", httpapi.SafeErr(err))
		} else if n > 0 {
			h.log.Info("posts deleted by retention sweep", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeValidation(w http.ResponseWriter, errs fieldErrors) {
	writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "validation_failed", "fields": errs})
}

func (h *Handler) internal(w http.ResponseWriter, what string, err error) {
	h.log.Error(what, "reason", httpapi.SafeErr(err))
	writeErr(w, http.StatusInternalServerError, "internal_error")
}

// decode reads a small JSON body; it writes the error response itself.
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBytes))
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "too_large")
		} else {
			writeErr(w, http.StatusBadRequest, "invalid_json")
		}
		return false
	}
	return true
}

func (h *Handler) uploadPhoto(w http.ResponseWriter, r *http.Request) {
	if h.uploadOff {
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusServiceUnavailable, "uploads_unavailable")
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(photoReadDeadline)) // ErrNotSupported is fine (tests)
	_ = rc.SetWriteDeadline(time.Now().Add(photoWriteDeadline))

	// Cheap checks first: a request that fails them must not use up a limiter
	// slot, and nothing is read before they pass.
	if r.ContentLength > photos.MaxUploadBytes+(1<<20) {
		writeErr(w, http.StatusRequestEntityTooLarge, "too_large")
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "multipart/form-data" {
		writeErr(w, http.StatusUnsupportedMediaType, "file_required")
		return
	}

	var limitKey, limitKey48 string
	if h.photoLimits != nil {
		limitKey, limitKey48 = h.photoLimits.clientKeys(r, h.trusted)
		if !h.photoLimits.allowK("photos", limitKey, limitKey48, h.now()) {
			w.Header().Set("Retry-After", "600")
			writeErr(w, http.StatusTooManyRequests, "rate_limited")
			return
		}
	}
	refund := func() {
		if h.photoLimits != nil {
			h.photoLimits.refundK("photos", limitKey, limitKey48) // a busy server must not burn the client's quota
		}
	}

	// At most readSem bodies are read at once; when it is full the answer is
	// immediate, so stalled clients cannot pile up temp files or memory.
	if h.readSem != nil {
		select {
		case h.readSem <- struct{}{}:
			defer func() { <-h.readSem }()
		default:
			refund()
			w.Header().Set("Retry-After", "5")
			writeErr(w, http.StatusServiceUnavailable, "busy")
			return
		}
	}

	// Read the body first, into a temp file in our own directory, with no
	// decode slot held: a slow or stalled client cannot block other uploads.
	r.Body = http.MaxBytesReader(w, r.Body, photos.MaxUploadBytes+(1<<20))
	file, err := h.spoolUpload(r)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "too_large")
		} else {
			refund() // not a photo attempt: give the limiter slot back (story 062)
			writeErr(w, http.StatusUnsupportedMediaType, "file_required")
		}
		return
	}
	defer file.Close()
	if !h.acquirePhotoSlot(r.Context()) {
		refund()
		w.Header().Set("Retry-After", "5")
		writeErr(w, http.StatusServiceUnavailable, "busy")
		return
	}
	defer h.releasePhotoSlot()
	res, err := photos.Process(file)
	switch {
	case errors.Is(err, photos.ErrTooLarge):
		writeErr(w, http.StatusRequestEntityTooLarge, "too_large")
		return
	case errors.Is(err, photos.ErrUnsupported), errors.Is(err, photos.ErrCorrupt):
		writeErr(w, http.StatusUnsupportedMediaType, "unsupported_type")
		return
	case err != nil:
		h.internal(w, "photo processing failed", err)
		return
	}
	id, err := newUUID()
	if err == nil {
		err = h.store.SavePhoto(r.Context(), id, res.WebP)
	}
	if storage.IsTimeout(err) {
		// Slow object storage is not the client's fault: same answer as a busy server.
		refund()
		h.log.Warn("photo save timed out", "reason", httpapi.SafeErr(err))
		w.Header().Set("Retry-After", "5")
		writeErr(w, http.StatusServiceUnavailable, "busy")
		return
	}
	if err != nil {
		h.internal(w, "photo save failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, PhotoRef{ID: id, URL: photoURL(id), Width: res.Width, Height: res.Height})
}

var errNoUploadFile = errors.New("no file part")

// spoolUpload copies the "file" part of the multipart body into a temp file in
// the handler's own upload directory. The returned file deletes itself on Close.
func (h *Handler) spoolUpload(r *http.Request) (*spooled, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = errNoUploadFile
			}
			return nil, err
		}
		if part.FormName() != "file" || part.FileName() == "" {
			continue
		}
		// Every upload re-checks the directory (symlink, owner, mode) and recreates it if another
		// handler wiped it; no wipe here. "" = the OS temp dir (tests only).
		if h.uploadDir != "" {
			if err := ensureUploadDir(h.uploadDir); err != nil {
				return nil, err
			}
		}
		f, err := os.CreateTemp(h.uploadDir, "upload-*.tmp")
		if err != nil {
			return nil, err
		}
		s := &spooled{File: f}
		// One byte more than the limit, so photos.Process still sees "too large".
		if _, err := io.Copy(f, io.LimitReader(part, photos.MaxUploadBytes+1)); err != nil {
			s.Close()
			return nil, err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			s.Close()
			return nil, err
		}
		return s, nil
	}
}

// spooled is a temp file that removes itself when closed.
type spooled struct{ *os.File }

func (s *spooled) Close() error {
	err := s.File.Close()
	_ = os.Remove(s.File.Name())
	return err
}

// acquirePhotoSlot waits for a free decode slot; false means the wait ran out
// or the client went away.
func (h *Handler) acquirePhotoSlot(ctx context.Context) bool {
	if h.photoSem == nil {
		return true
	}
	t := time.NewTimer(h.photoWait)
	defer t.Stop()
	select {
	case h.photoSem <- struct{}{}:
		return true
	case <-t.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func (h *Handler) releasePhotoSlot() {
	if h.photoSem != nil {
		<-h.photoSem
	}
}

func newUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func (h *Handler) servePhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutSuffix(r.PathValue("file"), ".webp")
	if !ok || !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	public, err := h.store.PhotoIsPublic(r.Context(), id)
	if err != nil {
		h.internal(w, "photo lookup failed", err)
		return
	}
	if !public {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	h.streamPhoto(w, r, id)
}

// streamPhoto serves one stored photo. It holds a media slot for the whole
// response, so memory and S3 connections stay bounded; http.ServeContent streams
// from the seekable reader and does Range (206/416), If-None-Match and HEAD the
// same way for both drivers.
func (h *Handler) streamPhoto(w http.ResponseWriter, r *http.Request, id string) {
	if h.mediaSem != nil {
		t := time.NewTimer(h.mediaWait)
		select {
		case h.mediaSem <- struct{}{}:
			t.Stop()
			defer func() { <-h.mediaSem }()
		case <-t.C:
			w.Header().Set("Retry-After", "1")
			writeErr(w, http.StatusServiceUnavailable, "busy")
			return
		case <-r.Context().Done():
			t.Stop()
			return
		}
	}
	f, meta, err := h.store.photos.Open(r.Context(), photoKey(id))
	if errors.Is(err, storage.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if err == nil {
		defer f.Close()
		if meta.Size > maxServedPhoto {
			err = errors.New("stored photo too large")
		}
	}
	if storage.IsTimeout(err) {
		h.log.Warn("photo read timed out", "reason", httpapi.SafeErr(err))
		w.Header().Set("Retry-After", "5")
		writeErr(w, http.StatusServiceUnavailable, "busy")
		return
	}
	if err != nil {
		h.internal(w, "photo read failed", err)
		return
	}
	w.Header().Set("Content-Type", "image/webp") // never the stored type: only WebP is ever written
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Short on purpose: a deleted photo must not stay alive in caches for long,
	// and we cannot purge browsers or proxies. The ETag makes revalidation cheap.
	w.Header().Set("Cache-Control", mediaCacheControl)
	w.Header().Set("ETag", `"`+strconv.FormatInt(meta.Size, 16)+"-"+strconv.FormatInt(meta.ModTime.UnixNano(), 16)+`"`)
	// A slow client must not hold the slot (and an S3 connection) for long.
	// Writers without deadline support (tests) just skip it.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(mediaWriteDeadline))
	http.ServeContent(w, r, "", meta.ModTime, f)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in createInput
	if !decode(w, r, &in) {
		return
	}
	v, errs := in.validate(h.now())
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	if retry, ok := h.createLim.allow(r, h.trusted, h.now()); !ok {
		w.Header().Set("Retry-After", retry)
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if v.chipDigits != "" && !h.chipSets.allow(r, h.trusted, "", h.now()) {
		h.createLim.refund(r, h.trusted) // a refused post must not use up the create quota
		w.Header().Set("Retry-After", "86400")
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	p, token, err := h.store.Create(r.Context(), v)
	var ve validationError
	switch {
	case errors.As(err, &ve):
		h.createLim.refund(r, h.trusted)
		writeValidation(w, ve.fields)
		return
	case err != nil:
		h.createLim.refund(r, h.trusted)
		h.internal(w, "create post failed", err)
		return
	}
	if v.chipDigits != "" {
		h.notifyChipMatch(p.ID)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, struct {
		Post
		ManageToken string `json:"manage_token"`
	}{p, token})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	// A valid X-Manage-Token selects the owner view (incl. keep_after_reunion);
	// a missing or wrong token gives the public response, never an error.
	owner := false
	// The response differs by token, so caches must key on it.
	w.Header().Add("Vary", "X-Manage-Token")
	if tok := r.Header.Get("X-Manage-Token"); tok != "" {
		var err error
		if owner, err = h.store.Authorize(r.Context(), id, tok); err != nil {
			h.internal(w, "authorize failed", err)
			return
		}
	}
	p, err := h.store.Get(r.Context(), id, !owner)
	if !owner {
		p.Keep = false
	} else {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	switch {
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusNotFound, "not_found")
	case err != nil:
		h.internal(w, "get post failed", err)
	default:
		if owner {
			// Possible chip matches are for the owner only (ADR 0006).
			_, ms, err := h.store.ChipMatches(r.Context(), id, false)
			if err != nil {
				h.internal(w, "chip match lookup failed", err)
				return
			}
			for _, m := range ms {
				p.ChipMatches = append(p.ChipMatches, m.ID)
			}
		}
		writeJSON(w, http.StatusOK, p)
	}
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	f, errs := parseList(r)
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	ps, err := h.store.List(r.Context(), f)
	if err != nil {
		h.internal(w, "list posts failed", err)
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

func parseList(r *http.Request) (ListFilter, fieldErrors) {
	q := r.URL.Query()
	errs := fieldErrors{}
	f := ListFilter{Limit: defaultLimit}
	parts := strings.Split(q.Get("bbox"), ",")
	var c [4]float64
	ok := len(parts) == 4
	for i := 0; ok && i < 4; i++ {
		v, err := strconv.ParseFloat(strings.TrimSpace(parts[i]), 64)
		ok = err == nil && v >= -180 && v <= 180 // also rejects NaN
		c[i] = v
	}
	if !ok || c[1] < -90 || c[3] > 90 || c[0] >= c[2] || c[1] >= c[3] {
		errs["bbox"] = "must be west,south,east,north"
	}
	f.West, f.South, f.East, f.North = c[0], c[1], c[2], c[3]
	if k := q.Get("kind"); k != "" {
		validateEnum("kind", k, kinds, errs)
		f.Kind = k
	}
	if s := q.Get("species"); s != "" {
		validateEnum("species", s, speciesOK, errs)
		f.Species = s
	}
	if s := q.Get("since"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			errs["since"] = "must be ISO 8601"
		}
		f.Since = &t
	}
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxLimit {
			errs["limit"] = fmt.Sprintf("must be 1-%d", maxLimit)
		}
		f.Limit = n
	}
	return f, errs
}

// authorize checks the X-Manage-Token header. Wrong token, malformed token
// (including any containing "/" or "%2F") and unknown post all give 401.
func (h *Handler) authorize(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	ok, err := h.store.Authorize(r.Context(), id, r.Header.Get("X-Manage-Token"))
	if err != nil {
		h.internal(w, "authorize failed", err)
		return "", false
	}
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return "", false
	}
	return id, true
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := h.authorize(w, r)
	if !ok {
		return
	}
	var in updateInput
	if !decode(w, r, &in) {
		return
	}
	errs := fieldErrors{}
	if in.Description == nil && in.Contact == nil && in.PhotoIDs == nil && in.Chipped == nil && in.ChipNumber == nil {
		errs["body"] = "nothing to update"
	}
	if in.Description != nil {
		validateText("description", strings.TrimSpace(*in.Description), maxDescription, errs)
	}
	var contact string
	if in.Contact != nil {
		var problem string
		if contact, problem = validateContact(in.Contact); problem != "" {
			errs["contact"] = problem
		}
	}
	if in.Chipped != nil {
		validateEnum("chipped", *in.Chipped, tri, errs)
	}
	if in.ChipNumber != nil && strings.TrimSpace(*in.ChipNumber) != "" {
		// Format is checked here; whether the post may carry a number (chipped = yes) in the store.
		if _, problem := normalizeChip(*in.ChipNumber); problem != "" {
			errs["chip_number"] = problem
		}
	}
	var photoIDs []string
	if in.PhotoIDs != nil {
		photoIDs = validatePhotoIDs(*in.PhotoIDs, errs)
	}
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	if !h.allowEdit(w, id) {
		return
	}
	if in.ChipNumber != nil && strings.TrimSpace(*in.ChipNumber) != "" && !h.chipSets.allow(r, h.trusted, id, h.now()) {
		w.Header().Set("Retry-After", "86400")
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	p, err := h.store.Update(r.Context(), id, in, contact, photoIDs)
	var ve validationError
	switch {
	case errors.As(err, &ve):
		writeValidation(w, ve.fields)
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusUnauthorized, "unauthorized")
	case err != nil:
		h.internal(w, "update post failed", err)
	default:
		if in.ChipNumber != nil && strings.TrimSpace(*in.ChipNumber) != "" {
			h.notifyChipMatch(id)
		}
		writeJSON(w, http.StatusOK, p)
	}
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := h.authorize(w, r)
	if !ok {
		return
	}
	if err := h.store.Delete(r.Context(), id); err != nil && !errors.Is(err, errNotFound) {
		h.internal(w, "delete post failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) renew(w http.ResponseWriter, r *http.Request) {
	id, ok := h.authorize(w, r)
	if !ok {
		return
	}
	if !h.allowEdit(w, id) {
		return
	}
	p, err := h.store.Renew(r.Context(), id)
	switch {
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusConflict, "not_renewable")
	case err != nil:
		h.internal(w, "renew post failed", err)
	default:
		writeJSON(w, http.StatusOK, p)
	}
}
