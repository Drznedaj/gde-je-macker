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
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

const (
	chipAttemptsPerDay = 5
	chipSetsPerPostDay = 3
	chipWindow         = 24 * time.Hour

	chipMatchTitle = "Moguće poklapanje čipa za vaš oglas"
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

// ChipMatches lists the publicly listed posts of the opposite kind that carry
// the same chip hash as post id (the public listing filter on both sides). With
// approvedOnly both posts must also be moderation-approved: the push uses that.
// Empty when the post itself is not listed or has no chip. The result is only
// ever shown in manage views.
func (s *Store) ChipMatches(ctx context.Context, id string, approvedOnly bool) (selfKind string, out []chipMatch, err error) {
	approved := ""
	if approvedOnly {
		approved = ` AND s.moderation = 'approved' AND o.moderation = 'approved'`
	}
	rows, err := s.pool.Query(ctx, `SELECT s.kind::text, o.id::text, o.kind::text
		FROM posts s JOIN posts o ON o.chip_hmac = s.chip_hmac AND o.kind <> s.kind AND o.id <> s.id
		WHERE s.id = $1 AND s.chip_hmac IS NOT NULL AND s.`+strings.ReplaceAll(publicPredicate, " AND ", " AND s.")+`
			AND o.`+strings.ReplaceAll(publicPredicate, " AND ", " AND o.")+approved+`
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
		selfKind, ms, err := h.store.ChipMatches(ctx, id, true)
		if err != nil || len(ms) == 0 {
			return
		}
		for _, m := range ms {
			lostID, foundID := id, m.ID
			if selfKind != "lost" {
				lostID, foundID = m.ID, id
			}
			// Push once per pair: only when the pair is new.
			tag, err := h.store.pool.Exec(ctx, `INSERT INTO chip_match_notified (lost_id, found_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, lostID, foundID)
			if err != nil || tag.RowsAffected() == 0 {
				continue
			}
			h.pushTo(ctx, lostID, chipPayload(lostID))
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

// chipSetLimits caps how often chip numbers may be set, because a manage view
// that shows chip_matches would otherwise let an owner test guessed numbers:
// 5 sets per sender per day (creates and edits together) and 3 per post per day.
type chipSetLimits struct{ ip, post *msgLimits }

func newChipSetLimits() *chipSetLimits {
	ip := newMsgLimits()
	ip.perClient, ip.perPost, ip.window = chipAttemptsPerDay, 1<<30, chipWindow
	post := newMsgLimits()
	post.perClient, post.perPost, post.window = 1<<30, chipSetsPerPostDay, chipWindow
	return &chipSetLimits{ip, post}
}

// allow records one chip set. postID is empty for a create (no post yet).
func (l *chipSetLimits) allow(r *http.Request, trusted []netip.Prefix, postID string, now time.Time) bool {
	if l == nil {
		return true
	}
	if postID != "" && !l.post.allow(postID, "-", now) {
		return false
	}
	k64, k48 := l.ip.clientKeys(r, trusted)
	return l.ip.allowK("-", k64, k48, now)
}

// chipAttemptKey limits claim checks: one counter per post and sender.
func chipAttemptKey(postID, clientKey string) string { return postID + "|" + clientKey }
