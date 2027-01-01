package push

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// seedCell makes n devices with one 2 km place in cell (endpoints tag+1 .. tag+n).
func seedCell(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tag, cell string, n int) {
	t.Helper()
	if _, err := pool.Exec(ctx, `INSERT INTO push_subscriptions (transport, endpoint, p256dh, auth)
		SELECT 'webpush', $1 || g, 'p', 'a' FROM generate_series(1, $2::int) g`, tag, n); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO push_subscription_areas (subscription_id, cell, radius_m)
		SELECT id, $2, 2000 FROM push_subscriptions WHERE starts_with(endpoint, $1)`, tag, cell); err != nil {
		t.Fatal(err)
	}
}

func placesOf(t *testing.T, ctx context.Context, pool *pgxpool.Pool, endpoint string) map[string]int {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT a.cell, a.radius_m FROM push_subscription_areas a
		JOIN push_subscriptions p ON p.id = a.subscription_id WHERE p.endpoint = $1`, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var c string
		var r int
		if err := rows.Scan(&c, &r); err != nil {
			t.Fatal(err)
		}
		out[c] = r
	}
	return out
}

// The old `cells: [one]` body makes one 2 km place for a new device, and never overwrites places a
// device already has (an old open page or old service worker must not wipe several places).
func TestLegacyBodyNeverWipesPlaces(t *testing.T) {
	ctx, pool := testPool(t)
	defer pool.Close()
	ep := fmt.Sprintf("https://legacy-%d.example/x", time.Now().UnixNano())
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1`, ep) }()
	st := NewSubStore(pool)

	// A new device with an old body: one place of 2 km.
	old := Subscription{Endpoint: ep, P256dh: "p", Auth: "a", Lang: "en", Legacy: true, Areas: []Area{{"srywce", LegacyRadiusM}}}
	if err := st.Upsert(ctx, old); err != nil {
		t.Fatal(err)
	}
	if got := placesOf(t, ctx, pool, ep); len(got) != 1 || got["srywce"] != 2000 {
		t.Fatalf("legacy create: %v", got)
	}
	// The new body replaces the places (three places, three radii).
	three := Subscription{Endpoint: ep, P256dh: "p", Auth: "a", Lang: "en",
		Areas: []Area{{"srywce", 5000}, {"srywcg", 10000}, {"srywcd", 2000}}}
	if err := st.Upsert(ctx, three); err != nil {
		t.Fatal(err)
	}
	if got := placesOf(t, ctx, pool, ep); len(got) != 3 || got["srywce"] != 5000 || got["srywcg"] != 10000 || got["srywcd"] != 2000 {
		t.Fatalf("new body: %v", got)
	}
	// An old body arrives (other cell, lang changed): places stay, the rest is refreshed.
	old.Areas, old.Lang, old.SpeciesFilter, old.P256dh = []Area{{"srywc9", LegacyRadiusM}}, "sr-Cyrl", []string{"cat"}, "p2"
	if err := st.Upsert(ctx, old); err != nil {
		t.Fatal(err)
	}
	got := placesOf(t, ctx, pool, ep)
	if len(got) != 3 || got["srywce"] != 5000 || got["srywcg"] != 10000 || got["srywcd"] != 2000 || got["srywc9"] != 0 {
		t.Fatalf("old body changed the places: %v", got)
	}
	var lang, p256 string
	if err := pool.QueryRow(ctx, `SELECT lang, p256dh FROM push_subscriptions WHERE endpoint = $1`, ep).Scan(&lang, &p256); err != nil {
		t.Fatal(err)
	}
	if lang != "sr-Cyrl" || p256 != "p2" {
		t.Errorf("old body did not refresh lang/keys: %s %s", lang, p256)
	}
	// A removed place stays removed: the new body with two places drops the third.
	two := three
	two.Areas = []Area{{"srywce", 5000}, {"srywcg", 10000}}
	if err := st.Upsert(ctx, two); err != nil {
		t.Fatal(err)
	}
	if got := placesOf(t, ctx, pool, ep); len(got) != 2 || got["srywcd"] != 0 {
		t.Fatalf("removed place still there: %v", got)
	}
	// Removal of the device removes all places; a stale sweep does too.
	if err := st.Delete(ctx, ep); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM push_subscription_areas a LEFT JOIN push_subscriptions p ON p.id = a.subscription_id WHERE p.id IS NULL`).Scan(&n)
	if n != 0 {
		t.Errorf("%d orphan places", n)
	}
}

// A refused registration (full cell) changes nothing, including the places the device already had.
func TestFullCellRefusalKeepsOldPlaces(t *testing.T) {
	ctx, pool := testPool(t)
	defer pool.Close()
	tag := fmt.Sprintf("https://refuse-%d.example/", time.Now().UnixNano())
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint LIKE $1`, tag+"%") }()
	seedCell(t, ctx, pool, tag+"full", "bcbcbf", MaxPerCell)
	st := NewSubStore(pool)
	ep := tag + "dev"
	if err := st.Upsert(ctx, Subscription{Endpoint: ep, P256dh: "p", Auth: "a", Lang: "en", Areas: []Area{{"bcbcbg", 5000}}}); err != nil {
		t.Fatal(err)
	}
	err := st.Upsert(ctx, Subscription{Endpoint: ep, P256dh: "p", Auth: "a", Lang: "en", Areas: []Area{{"bcbcbg", 5000}, {"bcbcbf", 2000}}})
	if !errors.Is(err, ErrCellFull) {
		t.Fatalf("got %v, want ErrCellFull", err)
	}
	if got := placesOf(t, ctx, pool, ep); len(got) != 1 || got["bcbcbg"] != 5000 {
		t.Errorf("places after refusal: %v", got)
	}
}

// At most 5 places per device even when many inserts race (database trigger, not only the API check).
func TestMaxFivePlacesUnderConcurrency(t *testing.T) {
	ctx, pool := testPool(t)
	defer pool.Close()
	ep := fmt.Sprintf("https://five-%d.example/x", time.Now().UnixNano())
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1`, ep) }()
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO push_subscriptions (transport, endpoint, p256dh, auth) VALUES ('webpush', $1, 'p', 'a') RETURNING id::text`, ep).Scan(&id); err != nil {
		t.Fatal(err)
	}
	cells := []string{"srywc0", "srywc1", "srywc2", "srywc3", "srywc4", "srywc5", "srywc6", "srywc7", "srywc8", "srywc9", "srywcb", "srywcc"}
	var wg sync.WaitGroup
	var ok, refused atomic.Int32
	start := make(chan struct{})
	for _, c := range cells {
		wg.Add(1)
		go func(c string) {
			defer wg.Done()
			<-start
			_, err := pool.Exec(ctx, `INSERT INTO push_subscription_areas (subscription_id, cell, radius_m) VALUES ($1::uuid, $2, 5000)`, id, c)
			if err == nil {
				ok.Add(1)
			} else {
				refused.Add(1)
			}
		}(c)
	}
	close(start)
	wg.Wait()
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM push_subscription_areas WHERE subscription_id = $1::uuid`, id).Scan(&n)
	if n != 5 || ok.Load() != 5 || refused.Load() != int32(len(cells)-5) {
		t.Errorf("stored %d, ok %d, refused %d; want 5, 5, %d", n, ok.Load(), refused.Load(), len(cells)-5)
	}
	// The same through Upsert: parallel replacements never leave more than 5.
	st := NewSubStore(pool)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = st.Upsert(ctx, Subscription{Endpoint: ep, P256dh: "p", Auth: "a", Lang: "en",
				Areas: []Area{{cells[i], 2000}, {cells[i+1], 5000}, {cells[i+2], 10000}, {cells[i+3], 2000}, {cells[i+4], 2000}}})
		}(i)
	}
	wg.Wait()
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM push_subscription_areas WHERE subscription_id = $1::uuid`, id).Scan(&n)
	if n < 1 || n > 5 {
		t.Errorf("after parallel replacements the device has %d places", n)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO push_subscription_areas (subscription_id, cell, radius_m) VALUES ($1::uuid, 'srywcd', 3000)`, id); err == nil {
		t.Error("radius 3000 accepted by the database")
	}
}
