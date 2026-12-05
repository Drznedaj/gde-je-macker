package posts

// Rate limits on post writes (story 058). All state is in memory, keyed by
// salted hashes; no address is stored or logged.

import (
	"net/http"
	"net/netip"
	"time"
)

const (
	createPerHour   = 5   // new posts per client and hour
	createPerDay    = 20  // new posts per client and day
	createGlobal    = 300 // new posts per hour, all clients together
	editsPerPostDay = 10  // PATCH plus renew per post and day
)

// createLimits caps new posts: per client per hour and per day, and globally.
type createLimits struct{ hour, day, global *msgLimits }

func newCreateLimits() *createLimits {
	hour, day, global := newMsgLimits(), newMsgLimits(), newMsgLimits()
	hour.perClient, hour.perPost, hour.window = createPerHour, 1<<30, time.Hour
	day.perClient, day.perPost, day.window = createPerDay, 1<<30, 24*time.Hour
	global.perClient, global.perPost, global.window = 1<<30, createGlobal, time.Hour
	return &createLimits{hour, day, global}
}

// allow takes one slot in each limiter or none. On refusal it returns the
// Retry-After value in seconds. A nil receiver allows everything.
func (c *createLimits) allow(r *http.Request, trusted []netip.Prefix, now time.Time) (retry string, ok bool) {
	if c == nil {
		return "", true
	}
	k64, k48 := c.hour.clientKeys(r, trusted)
	if !c.hour.allowK("-", k64, k48, now) {
		return "3600", false
	}
	if !c.day.allowK("-", k64, k48, now) {
		c.hour.refundK("-", k64, k48)
		return "86400", false
	}
	if !c.global.allow("global", "-", now) {
		c.hour.refundK("-", k64, k48)
		c.day.refundK("-", k64, k48)
		return "600", false
	}
	return "", true
}

// refund gives back the slots taken by allow for this request, for a post that
// was then refused or not stored.
func (c *createLimits) refund(r *http.Request, trusted []netip.Prefix) {
	if c == nil {
		return
	}
	k64, k48 := c.hour.clientKeys(r, trusted)
	c.hour.refundK("-", k64, k48)
	c.day.refundK("-", k64, k48)
	c.global.refund("global", "-")
}

// newEditLimits counts edits and renews per post per day (keyed by post id).
func newEditLimits() *msgLimits {
	l := newMsgLimits()
	l.perPost, l.perClient, l.window = editsPerPostDay, 1<<30, 24*time.Hour
	return l
}

// allowEdit takes one edit slot for the post; it writes the 429 itself.
func (h *Handler) allowEdit(w http.ResponseWriter, postID string) bool {
	if h.editLim == nil || h.editLim.allow(postID, "-", h.now()) {
		return true
	}
	w.Header().Set("Retry-After", "86400")
	writeErr(w, http.StatusTooManyRequests, "rate_limited")
	return false
}
