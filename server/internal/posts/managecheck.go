package posts

import (
	"net/http"
	"time"
)

// manageChecksPerHour is how many manage-token checks one client may make per hour.
const manageChecksPerHour = 30

func newManageCheckLimits() *msgLimits {
	l := newMsgLimits()
	l.perClient, l.perPost, l.window = manageChecksPerHour, 1<<30, time.Hour
	return l
}

// checkManage answers 204 when X-Manage-Token is valid for the post and 401
// otherwise. It changes nothing (messages stay unread) and logs nothing beyond
// the route and status the router already records.
func (h *Handler) checkManage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Vary", "X-Manage-Token")
	if h.manageLim != nil {
		k64, k48 := h.manageLim.clientKeys(r, h.trusted)
		if !h.manageLim.allowK("manage", k64, k48, h.now()) {
			w.Header().Set("Retry-After", "3600")
			writeErr(w, http.StatusTooManyRequests, "rate_limited")
			return
		}
	}
	if _, ok := h.authorize(w, r); !ok {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
