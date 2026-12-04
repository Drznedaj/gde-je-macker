package moderation

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"sync"
	"time"
	_ "time/tzdata" // the container has no zoneinfo; midnight must be Belgrade midnight
)

// Zone is the time zone whose midnight rotates the reporter key and the daily LLM cap.
const Zone = "Europe/Belgrade"

// Location returns the Belgrade zone (UTC if the zone data is somehow missing).
func Location() *time.Location {
	if l, err := time.LoadLocation(Zone); err == nil {
		return l
	}
	return time.UTC
}

// ReporterHasher makes the anonymous per-reporter hash: HMAC-SHA256 of the
// client IP under a random key that lives in memory only and is replaced at
// midnight Europe/Belgrade (and on restart). The same person is recognised
// within a day, never across days, and the IP is never stored.
type ReporterHasher struct {
	mu  sync.Mutex
	loc *time.Location
	day string
	key [32]byte
}

// NewReporterHasher creates a hasher with a fresh key.
func NewReporterHasher() *ReporterHasher { return &ReporterHasher{loc: Location()} }

// Hash returns the reporter hash of ip at time now.
func (h *ReporterHasher) Hash(ip string, now time.Time) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	if day := now.In(h.loc).Format(time.DateOnly); day != h.day {
		if _, err := rand.Read(h.key[:]); err != nil {
			panic("moderation: no randomness: " + err.Error()) // never fall back to a predictable key
		}
		h.day = day
	}
	m := hmac.New(sha256.New, h.key[:])
	m.Write([]byte(ip))
	return m.Sum(nil)
}
