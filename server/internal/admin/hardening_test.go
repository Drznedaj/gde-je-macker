package admin

import (
	"crypto/sha256"
	"testing"
	"time"
)

func TestRejectWeakTokenHash(t *testing.T) {
	for _, weak := range []string{"", "admin", "password", "token", "changeme"} {
		if err := RejectWeakTokenHash(sha256.Sum256([]byte(weak))); err == nil {
			t.Errorf("hash of %q accepted", weak)
		}
	}
	if err := RejectWeakTokenHash(sha256.Sum256([]byte("0123456789abcdef0123456789abcdef0123456789abcdef"))); err != nil {
		t.Errorf("strong token refused: %v", err)
	}
}

func TestFullBlockedTableEvictsOldestInsteadOfLettingClientsThrough(t *testing.T) {
	l := newLimiter()
	now := time.Now()
	for i := 0; i < maxKeys; i++ {
		l.blocked[string(rune('a'+i%26))+time.Duration(i).String()] = now.Add(time.Hour + time.Duration(i)*time.Second)
	}
	oldest := string(rune('a')) + time.Duration(0).String()
	var blocked bool
	for i := 0; i < failsToBlock; i++ {
		blocked = l.fail("new-offender", now)
	}
	if !blocked {
		t.Fatal("offender not reported as blocked")
	}
	if _, ok := l.blocked["new-offender"]; !ok {
		t.Error("new offender is not in the blocked table")
	}
	if _, ok := l.blocked[oldest]; ok {
		t.Error("oldest block was not evicted")
	}
	if len(l.blocked) != maxKeys {
		t.Errorf("table holds %d entries, want %d", len(l.blocked), maxKeys)
	}
	if d := l.admit("new-offender", now, false); d <= 0 {
		t.Error("blocked client was admitted")
	}
}
