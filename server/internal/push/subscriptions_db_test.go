package push

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Integration test for the SQL; needs the dev Postgres, skipped when unreachable.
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
