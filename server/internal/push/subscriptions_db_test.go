package push

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// testDSN returns TEST_DATABASE_URL only; there is no default address. Unset: skip, or fail when CI is set.
func testDSN(t *testing.T) string {
	t.Helper()
	if v := os.Getenv("TEST_DATABASE_URL"); v != "" {
		return v
	}
	if os.Getenv("CI") != "" {
		t.Fatal("TEST_DATABASE_URL not set in CI")
	}
	t.Skip("TEST_DATABASE_URL not set (use make test)")
	return ""
}

// Integration test for the SQL; needs TEST_DATABASE_URL (make test), skipped when unset.
func TestPGSubStoreCellCap(t *testing.T) {
	dsn := testDSN(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skip("no database")
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "SELECT 1 FROM push_subscriptions LIMIT 0"); err != nil {
		t.Skip("database not reachable or not migrated")
	}
	tag := fmt.Sprintf("https://cap-test-%d.example/", time.Now().UnixNano())
	cleanup := func() { _, _ = pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint LIKE $1`, tag+"%") }
	defer cleanup()
	const cell = "bcbcbe" // not in Serbia; the store does not validate, the table only checks the characters
	seedCell(t, ctx, pool, tag, cell, MaxPerCell)
	st := NewSubStore(pool)
	if err := st.Upsert(ctx, Subscription{Endpoint: tag + "new", P256dh: "p", Auth: "a", Areas: []Area{{cell, 2000}}, Lang: "en"}); !errors.Is(err, ErrCellFull) {
		t.Fatalf("new row in a full cell: %v", err)
	}
	// A subscription already in the cell may still refresh; nothing is evicted.
	if err := st.Upsert(ctx, Subscription{Endpoint: tag + "1", P256dh: "p2", Auth: "a", Areas: []Area{{cell, 2000}}, Lang: "en"}); err != nil {
		t.Fatalf("refresh in a full cell: %v", err)
	}
	// A move into the full cell is refused; another cell is fine.
	if err := st.Upsert(ctx, Subscription{Endpoint: tag + "other", P256dh: "p", Auth: "a", Areas: []Area{{"bcbcb2", 2000}}, Lang: "en"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Upsert(ctx, Subscription{Endpoint: tag + "other", P256dh: "p", Auth: "a", Areas: []Area{{cell, 2000}}, Lang: "en"}); !errors.Is(err, ErrCellFull) {
		t.Fatalf("move into a full cell: %v", err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(DISTINCT subscription_id) FROM push_subscription_areas WHERE cell = $1`, cell).Scan(&n)
	if n != MaxPerCell {
		t.Errorf("cell holds %d, want %d", n, MaxPerCell)
	}
}

// Story 062: parallel registrations into a cell at MaxPerCell-1 admit exactly one.
func TestPGSubStoreCellCapParallel(t *testing.T) {
	ctx, pool := testPool(t)
	defer pool.Close()
	tag := fmt.Sprintf("https://cap-par-%d.example/", time.Now().UnixNano())
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint LIKE $1`, tag+"%") }()
	const cell = "bcbcbp"
	seedCell(t, ctx, pool, tag, cell, MaxPerCell-1)
	st := NewSubStore(pool)
	const workers = 24
	var wg sync.WaitGroup
	var ok, full, other atomic.Int32
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			err := st.Upsert(ctx, Subscription{Endpoint: fmt.Sprintf("%snew%d", tag, i), P256dh: "p", Auth: "a", Areas: []Area{{cell, 2000}}, Lang: "en"})
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrCellFull):
				full.Add(1)
			default:
				other.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(DISTINCT subscription_id) FROM push_subscription_areas WHERE cell = $1`, cell).Scan(&n)
	if ok.Load() != 1 || full.Load() != workers-1 || other.Load() != 0 || n != MaxPerCell {
		t.Errorf("ok=%d full=%d other=%d, cell holds %d; want 1, %d, 0, %d", ok.Load(), full.Load(), other.Load(), n, workers-1, MaxPerCell)
	}
}

func TestSweepDisallowedSubscriptions(t *testing.T) {
	ctx, pool := testPool(t)
	defer pool.Close()
	tag := fmt.Sprintf("https://sweep-%d.example/", time.Now().UnixNano())
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint LIKE $1`, tag+"%") }()
	if _, err := pool.Exec(ctx, `INSERT INTO push_subscriptions (transport, endpoint, p256dh, auth)
		VALUES ('webpush', $1 || 'ok', 'p', 'a'), ('webpush', $1 || 'bad1', 'p', 'a'),
		       ('webpush', $1 || 'bad2', 'p', 'a'), ('fcm', $1 || 'fcm', NULL, NULL)`, tag); err != nil {
		t.Fatal(err)
	}
	n, err := SweepDisallowedSubscriptions(ctx, pool, func(ep string) bool { return strings.HasSuffix(ep, "ok") }, tag)
	if err != nil || n != 2 {
		t.Fatalf("removed %d (%v), want 2", n, err)
	}
	var left int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM push_subscriptions WHERE endpoint LIKE $1`, tag+"%").Scan(&left)
	if left != 2 {
		t.Errorf("%d rows left, want 2 (the allowed one and the fcm one)", left)
	}
}

func testPool(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	dsn := testDSN(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skip("no database")
	}
	if _, err := pool.Exec(ctx, "SELECT 1 FROM push_subscriptions LIMIT 0"); err != nil {
		pool.Close()
		t.Skip("database not reachable or not migrated")
	}
	return ctx, pool
}

func TestPGSubStore(t *testing.T) {
	dsn := testDSN(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skip("no database")
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "SELECT 1 FROM push_subscriptions LIMIT 0"); err != nil {
		t.Skip("database not reachable or not migrated")
	}
	st := NewSubStore(pool)
	ep := fmt.Sprintf("https://push.example.com/test-%d", time.Now().UnixNano())
	defer func() { _ = st.Delete(ctx, ep) }()

	s := Subscription{Endpoint: ep, P256dh: "p", Auth: "a", Areas: []Area{{"u2ednz", 2000}}, Lang: "en"}
	if err := st.Upsert(ctx, s); err != nil {
		t.Fatal(err)
	}
	s.Areas, s.SpeciesFilter = []Area{{"u2edp0", 5000}}, []string{"cat"}
	if err := st.Upsert(ctx, s); err != nil {
		t.Fatal(err)
	}
	var n int
	var cell, sp string
	err = pool.QueryRow(ctx, `SELECT count(DISTINCT p.id), min(a.cell), min(species_filter::text) FROM push_subscriptions p JOIN push_subscription_areas a ON a.subscription_id = p.id WHERE endpoint = $1`, ep).Scan(&n, &cell, &sp)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || cell != "u2edp0" || sp != "{cat}" {
		t.Errorf("n=%d cell=%s species=%s", n, cell, sp)
	}
	if c, err := st.DeleteStale(ctx, time.Now().Add(-SubscriptionMaxAge)); err != nil || c < 0 {
		t.Errorf("sweep: %d %v", c, err)
	}
	if err := st.Delete(ctx, ep); err != nil {
		t.Fatal(err)
	}
}
