//go:build e2e

package posts

// E2ERelaxLimits switches the in-memory write limits off, for the browser tests only (story 092, ADR 0012):
// every test runs from the same address and makes its own posts, far more than the real limits allow.
// This file exists only with the build tag "e2e"; the normal server binary has no way to reach it.
func (h *Handler) E2ERelaxLimits() {
	h.limits, h.photoLimits, h.chipLimits, h.chipSets = nil, nil, nil, nil
	h.createLim, h.editLim, h.manageLim, h.reportLimit = nil, nil, nil, nil
}
