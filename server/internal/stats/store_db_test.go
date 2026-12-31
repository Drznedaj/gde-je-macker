package stats

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// dbPool connects to TEST_DATABASE_URL only (no default, so a plain `go test` never touches a
// shared dev database). The table must exist: a missing migration fails the test, it does not skip.
func dbPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set (use make test)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name = 'site_stats'`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("site_stats missing: apply all migrations (make db-reset): %v", err)
	}
	return pool
}

const testDay = "2032-03-03"

func cleanDay(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	del := func() {
		pool.Exec(context.Background(), `DELETE FROM site_stats WHERE day = $1::date`, testDay)
	}
	del()
	t.Cleanup(del)
}

// Every event and dimension of the fixed list can be stored in the migrated table.
func TestEveryFixedListEntryCanBeStored(t *testing.T) {
	pool := dbPool(t)
	cleanDay(t, pool)
	var rows []Row
	for name, dims := range Names() {
		if dims == nil {
			rows = append(rows, Row{testDay, name, "", 1})
			continue
		}
		for _, d := range dims {
			if d == "*city" {
				d = "novi-sad"
			}
			rows = append(rows, Row{testDay, name, d, 1})
		}
	}
	rows = append(rows, Row{testDay, "visitors", "", 3})
	skipped, err := PgStore{Pool: pool}.Save(context.Background(), rows, nil)
	if err != nil || len(skipped) != 0 {
		t.Fatalf("err %v, refused by the database: %+v", err, skipped)
	}
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM site_stats WHERE day = $1::date`, testDay).Scan(&n); err != nil || n != len(rows) {
		t.Errorf("stored %d of %d (%v)", n, len(rows), err)
	}
}

// A row the database refuses is skipped; the others are saved.
func TestRefusedRowDoesNotBlockOthers(t *testing.T) {
	pool := dbPool(t)
	cleanDay(t, pool)
	rows := []Row{
		{testDay, "page_open", "", 2},
		{testDay, "Bad Event!", "", 1}, // fails the event check
		{testDay, "post_step2", "lost", 5},
	}
	skipped, err := PgStore{Pool: pool}.Save(context.Background(), rows, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 1 || skipped[0].Event != "Bad Event!" {
		t.Errorf("skipped: %+v", skipped)
	}
	var n int64
	if err := pool.QueryRow(context.Background(), `SELECT coalesce(sum(n), 0) FROM site_stats WHERE day = $1::date`, testDay).Scan(&n); err != nil || n != 7 {
		t.Errorf("saved total %d (%v)", n, err)
	}
}

// A lost connection is not a refused row: the whole save fails and the collector keeps its totals.
func TestClosedPoolIsAnErrorNotASkip(t *testing.T) {
	pool := dbPool(t)
	pool.Close()
	skipped, err := PgStore{Pool: pool}.Save(context.Background(), []Row{{testDay, "page_open", "", 1}}, nil)
	if err == nil || len(skipped) != 0 {
		t.Errorf("err %v skipped %+v", err, skipped)
	}
}

func TestRefusedRowIsSkippedAndLogged(t *testing.T) {
	r := newRig(t)
	r.st.refuse = "post_opened"
	r.post(`{"events":[{"e":"page_open"},{"e":"post_opened"},{"e":"post_opened"}]}`)
	r.c.Flush(context.Background())
	if r.st.total("2026-12-30", "page_open", "") != 1 {
		t.Errorf("other rows not saved: %+v", r.st.rows)
	}
	if !strings.Contains(r.logs.String(), "post_opened") || !strings.Contains(r.logs.String(), "rows=1") {
		t.Errorf("log: %s", r.logs)
	}
	r.logs.Reset()
	r.c.Flush(context.Background()) // the refused row is dropped, not retried forever
	if r.st.total("2026-12-30", "post_opened", "") != 0 || strings.Contains(r.logs.String(), "skipped") {
		t.Errorf("refused row came back: %s", r.logs)
	}
}
