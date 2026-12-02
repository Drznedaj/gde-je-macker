package posts

// Microchip number (story 035, ADR 0006). The number is never stored, logged
// or returned: only HMAC-SHA256(CHIP_HMAC_KEY, digits) is kept, and only to
// match lost and found posts and to check a claim on a found pet.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	chipAttemptsPerDay = 5
	chipWindow         = 24 * time.Hour

	chipMatchTitle = "Possible chip match for your post"
)

var chipRe = regexp.MustCompile(`^[0-9]{15}$`)

// errNoChipKey means the handler was built without SetChipKey.
var errNoChipKey = errors.New("chip key not configured")

// normalizeChip removes spaces and checks for exactly 15 ASCII digits
// (ISO 11784/11785). The problem text never echoes the input.
func normalizeChip(raw string) (digits, problem string) {
	d := strings.ReplaceAll(strings.TrimSpace(raw), " ", "")
	if !chipRe.MatchString(d) {
		return "", "must be exactly 15 digits"
	}
	return d, ""
}

// chipHash is the only form in which a chip number is stored.
func chipHash(key []byte, digits string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(digits))
	return m.Sum(nil)
}

// chipMatch is one active post of the opposite kind with the same chip.
type chipMatch struct {
	ID   string
	Kind string
}

// ChipMatches lists the active, publicly visible posts of the opposite kind
// that carry the same chip hash as post id. Empty when the post is not active
// or has no chip. The result is only ever shown in manage views.
func (s *Store) ChipMatches(ctx context.Context, id string) (selfKind string, out []chipMatch, err error) {
	rows, err := s.pool.Query(ctx, `SELECT s.kind::text, o.id::text, o.kind::text
		FROM posts s JOIN posts o ON o.chip_hmac = s.chip_hmac AND o.kind <> s.kind AND o.id <> s.id
		WHERE s.id = $1 AND s.status = 'active' AND s.chip_hmac IS NOT NULL
			AND o.`+strings.ReplaceAll(publicPredicate, " AND ", " AND o.")+`
		ORDER BY o.created_at DESC, o.id DESC LIMIT 20`, id)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m chipMatch
		if err := rows.Scan(&selfKind, &m.ID, &m.Kind); err != nil {
			return "", nil, err
		}
		out = append(out, m)
	}
	return selfKind, out, rows.Err()
}

// SetChipKey sets the HMAC key. Call it before serving requests.
func (h *Handler) SetChipKey(key []byte) { h.store.chipKey = append([]byte(nil), key...) }

// chipPayload is the whole push payload: no chip data, no other post.
func chipPayload(postID string) []byte {
	b, _ := json.Marshal(map[string]string{"type": "chip_match", "title": chipMatchTitle, "post_id": postID})
	return b
}

// notifyChipMatch pushes to the owner of every lost post in a new chip match
// that involves post id (the post itself when it is the lost one).
func (h *Handler) notifyChipMatch(id string) {
	if h.push == nil {
		return
	}
	spawn := h.spawn
	if spawn == nil {
		spawn = func(f func()) { go f() }
	}
	spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
		defer cancel()
		selfKind, ms, err := h.store.ChipMatches(ctx, id)
		if err != nil || len(ms) == 0 {
			return
		}
		var lost []string
		if selfKind == "lost" {
			lost = append(lost, id)
		}
		for _, m := range ms {
			if m.Kind == "lost" {
				lost = append(lost, m.ID)
			}
		}
		for _, l := range lost {
			h.pushTo(ctx, l, chipPayload(l))
		}
	})
}

// newChipLimits counts chip claim attempts: the per-client counter is keyed on
// post + sender hash (see chipAttemptKey); the per-post counter is unused.
func newChipLimits() *msgLimits {
	l := newMsgLimits()
	l.perClient, l.perPost, l.window = chipAttemptsPerDay, 1<<30, chipWindow
	return l
}

// chipAttemptKey limits claim checks: one counter per post and sender.
func chipAttemptKey(postID, clientKey string) string { return postID + "|" + clientKey }
