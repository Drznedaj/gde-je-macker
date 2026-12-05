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

// Integration test for the SQL; needs the dev Postgres, skipped when unreachable.
func TestPGSubStoreCellCap(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://macker:macker@127.0.0.1:5432/macker?sslmode=disable"
	}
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
	const cell = "capcel" // not a real cell; the store does not validate
	if _, err := pool.Exec(ctx, `INSERT INTO push_subscriptions (transport, endpoint, p256dh, auth, cells)
		SELECT 'webpush', $1 || g, 'p', 'a', ARRAY[$2::text] FROM generate_series(1, $3::int) g`, tag, cell, MaxPerCell); err != nil {
		t.Fatal(err)
	}
	st := NewSubStore(pool)
	if err := st.Upsert(ctx, Subscription{Endpoint: tag + "new", P256dh: "p", Auth: "a", Cell: cell, Lang: "en"}); !errors.Is(err, ErrCellFull) {
		t.Fatalf("new row in a full cell: %v", err)
	}
	// A subscription already in the cell may still refresh; nothing is evicted.
	if err := st.Upsert(ctx, Subscription{Endpoint: tag + "1", P256dh: "p2", Auth: "a", Cell: cell, Lang: "en"}); err != nil {
		t.Fatalf("refresh in a full cell: %v", err)
	}
	// A move into the full cell is refused; another cell is fine.
	if err := st.Upsert(ctx, Subscription{Endpoint: tag + "other", P256dh: "p", Auth: "a", Cell: "capce2", Lang: "en"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Upsert(ctx, Subscription{Endpoint: tag + "other", P256dh: "p", Auth: "a", Cell: cell, Lang: "en"}); !errors.Is(err, ErrCellFull) {
		t.Fatalf("move into a full cell: %v", err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM push_subscriptions WHERE cells @> ARRAY[$1::text]`, cell).Scan(&n)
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
	const cell = "capcep"
	if _, err := pool.Exec(ctx, `INSERT INTO push_subscriptions (transport, endpoint, p256dh, auth, cells)
		SELECT 'webpush', $1 || g, 'p', 'a', ARRAY[$2::text] FROM generate_series(1, $3::int) g`, tag, cell, MaxPerCell-1); err != nil {
		t.Fatal(err)
	}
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
			err := st.Upsert(ctx, Subscription{Endpoint: fmt.Sprintf("%snew%d", tag, i), P256dh: "p", Auth: "a", Cell: cell, Lang: "en"})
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
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM push_subscriptions WHERE cells @> ARRAY[$1::text]`, cell).Scan(&n)
	if ok.Load() != 1 || full.Load() != workers-1 || other.Load() != 0 || n != MaxPerCell {
		t.Errorf("ok=%d full=%d other=%d, cell holds %d; want 1, %d, 0, %d", ok.Load(), full.Load(), other.Load(), n, workers-1, MaxPerCell)
	}
}

func TestSweepDisallowedSubscriptions(t *testing.T) {
	ctx, pool := testPool(t)
	defer pool.Close()
	tag := fmt.Sprintf("https://sweep-%d.example/", time.Now().UnixNano())
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint LIKE $1`, tag+"%") }()
	if _, err := pool.Exec(ctx, `INSERT INTO push_subscriptions (transport, endpoint, p256dh, auth, cells)
		VALUES ('webpush', $1 || 'ok', 'p', 'a', ARRAY['sweepa']), ('webpush', $1 || 'bad1', 'p', 'a', ARRAY['sweepa']),
		       ('webpush', $1 || 'bad2', 'p', 'a', ARRAY['sweepa']), ('fcm', $1 || 'fcm', NULL, NULL, ARRAY['sweepa'])`, tag); err != nil {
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
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://macker:macker@127.0.0.1:5432/macker?sslmode=disable"
	}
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
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://macker:macker@127.0.0.1:5432/macker?sslmode=disable"
	}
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

	s := Subscription{Endpoint: ep, P256dh: "p", Auth: "a", Cell: "u2ednz", Lang: "en"}
	if err := st.Upsert(ctx, s); err != nil {
		t.Fatal(err)
	}
	s.Cell, s.SpeciesFilter = "u2edp0", []string{"cat"}
	if err := st.Upsert(ctx, s); err != nil {
		t.Fatal(err)
	}
	var n int
	var cell, sp string
	err = pool.QueryRow(ctx, `SELECT count(*), min(cells[1]), min(species_filter::text) FROM push_subscriptions WHERE endpoint = $1`, ep).Scan(&n, &cell, &sp)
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
