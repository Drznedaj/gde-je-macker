package alerts

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
)

// Story 094: the person's chosen radius decides who is alerted.
func TestChosenRadiusDecidesWhoIsAlerted(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	for _, tc := range []struct {
		name   string
		dist   float64
		radius int
		want   int
	}{
		{"r2-near", 1000, 2000, 1}, {"r2-out", 4000, 2000, 0},
		{"r5-in", 3500, 5000, 1}, {"r5-out", 7000, 5000, 0},
		{"r10-in", 8000, 10000, 1}, {"r10-out", 12500, 10000, 0},
	} {
		la, lo := offset(bgLat, bgLon, tc.dist, 45)
		id := e.sub(tc.name, la, lo, "sr-Latn", nil)
		e.exec(`DELETE FROM push_subscription_areas WHERE subscription_id = $1`, id)
		e.place(id, la, lo, tc.radius)
	}
	e.tick(e.worker(post))
	for _, n := range []string{"r2-near", "r2-out", "r5-in", "r5-out", "r10-in", "r10-out"} {
		want := 0
		if strings.HasSuffix(n, "near") || strings.HasSuffix(n, "in") {
			want = 1
		}
		e.wantSent(n, want)
	}
}

// Overlapping places of one device give one alert, one alert_sends row, and Matched counts the device once.
func TestOverlappingPlacesGiveOneAlert(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	id := e.sub("home", bgLat, bgLon, "sr-Latn", nil) // 2 km, same cell
	la, lo := offset(bgLat, bgLon, 1500, 90)
	e.place(id, la, lo, 5000)
	la, lo = offset(bgLat, bgLon, 3000, 180)
	e.place(id, la, lo, 10000)
	rs := e.tick(e.worker(post))
	e.wantSent("home", 1)
	if rs[0].Matched != 1 || rs[0].Sent != 1 {
		t.Errorf("result %+v, want matched 1 sent 1", rs[0])
	}
	var n int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM alert_sends WHERE subscription_id = $1`, id).Scan(&n)
	if n != 1 {
		t.Errorf("alert_sends rows = %d", n)
	}
}

// A removed place gives no alert; the places that are left keep working.
func TestRemovedPlaceGivesNoAlert(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	id := e.sub("work", bgLat, bgLon, "sr-Latn", nil)
	fa, fo := offset(bgLat, bgLon, 40000, 0)
	e.place(id, fa, fo, 10000) // a second place far away
	e.exec(`DELETE FROM push_subscription_areas WHERE subscription_id = $1 AND cell = $2`, id, CellOf(bgLat, bgLon))
	e.tick(e.worker(post))
	e.wantSent("work", 0)
	var n int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM push_subscription_areas WHERE subscription_id = $1`, id).Scan(&n)
	if n != 1 {
		t.Errorf("places left = %d, want 1", n)
	}
	// The far place does work for a post near it.
	post2 := e.post("found", "cat", fa, fo)
	e.tick(e.worker(post2))
	e.wantSent("work", 1)
}

// The exact point of a post never reaches the match: only its rounded point (same rule as the public API).
func TestExactPostPointDoesNotInfluenceMatching(t *testing.T) {
	e := newTEnv(t)
	const pLat, pLon = 45.0, 20.0 // the rounded point
	cover := func(lat, lon float64, r int) map[string]bool {
		m := map[string]bool{}
		for _, c := range CoverArea(lat, lon, r) {
			m[c] = true
		}
		return m
	}
	type pick struct {
		lat, lon float64
		cell     string
		radius   int
	}
	var onlyExact, onlyRounded []pick // cells matched by the exact point but not the rounded one, and the reverse
	for _, r := range AreaRadii {
		atP := cover(pLat, pLon, r)
		for _, dLat := range []float64{-0.00049, -0.0002, 0.0002, 0.00049} {
			for _, dLon := range []float64{-0.00049, -0.0002, 0.0002, 0.00049} {
				la, lo := pLat+dLat, pLon+dLon
				if posts.Round3(la) != pLat || posts.Round3(lo) != pLon {
					t.Fatalf("test setup: %v,%v does not round to %v,%v", la, lo, pLat, pLon)
				}
				atExact := cover(la, lo, r)
				for c := range atExact {
					if !atP[c] && len(onlyExact) < 4 {
						onlyExact = append(onlyExact, pick{la, lo, c, r})
					}
				}
				for c := range atP {
					if !atExact[c] && len(onlyRounded) < 4 {
						onlyRounded = append(onlyRounded, pick{la, lo, c, r})
					}
				}
			}
		}
	}
	if len(onlyExact) == 0 || len(onlyRounded) == 0 {
		t.Fatalf("test setup: no cell separates the exact and the rounded point (%d, %d)", len(onlyExact), len(onlyRounded))
	}
	for i, pk := range onlyExact {
		post := e.post("lost", "dog", pk.lat, pk.lon)
		id := e.sub(fmt.Sprintf("exact%d", i), bgLat, bgLon, "sr-Latn", nil)
		e.exec(`DELETE FROM push_subscription_areas WHERE subscription_id = $1`, id)
		e.exec(`INSERT INTO push_subscription_areas (subscription_id, cell, radius_m) VALUES ($1::uuid, $2, $3)`, id, pk.cell, pk.radius)
		e.tick(e.worker(post))
		e.wantSent(fmt.Sprintf("exact%d", i), 0) // reached only by the exact point: not alerted
	}
	for i, pk := range onlyRounded {
		post := e.post("lost", "dog", pk.lat, pk.lon)
		id := e.sub(fmt.Sprintf("round%d", i), bgLat, bgLon, "sr-Latn", nil)
		e.exec(`DELETE FROM push_subscription_areas WHERE subscription_id = $1`, id)
		e.exec(`INSERT INTO push_subscription_areas (subscription_id, cell, radius_m) VALUES ($1::uuid, $2, $3)`, id, pk.cell, pk.radius)
		e.tick(e.worker(post))
		e.wantSent(fmt.Sprintf("round%d", i), 1) // reached by the rounded point: alerted
	}
	// The claim itself hands the rounded point over.
	post := e.post("lost", "dog", 45.0004, 20.0004)
	jobs, err := e.worker(post).claim(context.Background())
	if err != nil || len(jobs) != 1 || jobs[0].lat != pLat || jobs[0].lon != pLon {
		t.Errorf("claim = %+v, %v; want the rounded point", jobs, err)
	}
}

// Posts that waited for the old second stage (alert_stage initial, a due time) are never alerted again.
func TestOldSecondStageJobsAreIgnored(t *testing.T) {
	e := newTEnv(t)
	post := e.post("lost", "dog", bgLat, bgLon)
	e.sub("home", bgLat, bgLon, "sr-Latn", nil)
	e.exec(`UPDATE posts SET alert_stage = 'initial', alert_due_at = now() - interval '1 minute' WHERE id = $1`, post)
	if rs := e.tick(e.worker(post)); len(rs) != 0 {
		t.Fatalf("old stage 2 job was claimed: %+v", rs)
	}
	e.wantSent("home", 0)
}

// planShape keeps the node lines of an EXPLAIN and drops the long Cond/Filter lines with cell lists.
func planShape(p string) string {
	var out []string
	for _, l := range strings.Split(p, "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "Recheck") || strings.HasPrefix(t, "Index Cond") || strings.HasPrefix(t, "Filter") {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// 50,000 registrations: the match starts from the places index, never scans every registration,
// and finds exactly the devices a plain Go check finds.
func TestMatchUsesTheIndexWith50000Registrations(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	e := newTEnv(t)
	ctx := context.Background()
	const n = 50000
	tag := "https://push.example.com/bulk-" + e.tag + "-"
	rnd := rand.New(rand.NewSource(94))
	cells := make([]string, n)
	radii := make([]int32, n)
	for i := range cells {
		lat, lon := 42.3+rnd.Float64()*3.8, 19.0+rnd.Float64()*3.9
		if rnd.Intn(3) == 0 { // a third of the devices live around Beograd
			lat, lon = bgLat+(rnd.Float64()-0.5)*0.4, bgLon+(rnd.Float64()-0.5)*0.6
		}
		cells[i] = CellOf(lat, lon)
		radii[i] = int32(AreaRadii[rnd.Intn(len(AreaRadii))])
	}
	t.Cleanup(func() { e.pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE starts_with(endpoint, $1)`, tag) })
	e.exec(`INSERT INTO push_subscriptions (transport, endpoint, p256dh, auth) SELECT 'webpush', $1 || g, 'p', 'a' FROM generate_series(1, $2::int) g`, tag, n)
	e.exec(`INSERT INTO push_subscription_areas (subscription_id, cell, radius_m)
		SELECT s.id, u.cell, u.r FROM unnest($2::text[], $3::int[]) WITH ORDINALITY u(cell, r, n)
		JOIN (SELECT id, row_number() OVER (ORDER BY endpoint) n FROM push_subscriptions WHERE starts_with(endpoint, $1)) s ON s.n = u.n
		ON CONFLICT DO NOTHING`, tag, cells, radii)
	e.exec(`ANALYZE push_subscriptions`)
	e.exec(`ANALYZE push_subscription_areas`)

	c2, c5, c10 := CoverArea(bgLat, bgLon, 2000), CoverArea(bgLat, bgLon, 5000), CoverArea(bgLat, bgLon, 10000)
	cover := map[int32]map[string]bool{2000: {}, 5000: {}, 10000: {}}
	for r, cs := range map[int32][]string{2000: c2, 5000: c5, 10000: c10} {
		for _, c := range cs {
			cover[r][c] = true
		}
	}
	want := 0
	for i := range cells {
		if cover[radii[i]][cells[i]] {
			want++
		}
	}
	t.Logf("10 km covers %d cells; %d of %d registrations match", len(c10), want, n)

	args := []any{c2, "00000000-0000-0000-0000-000000000000", "dog", firstUUID, subBatch, c5, c10}
	// SSD storage: random_page_cost 1.1 (the Postgres default of 4 assumes spinning disks and, for a table
	// this small, makes a sequential scan of the 10 km branch look cheaper than 664 index lookups).
	conn, err := e.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SET random_page_cost = 1.1`); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, `RESET random_page_cost`)
	rows, err := conn.Query(ctx, "EXPLAIN "+subsSQL, args...)
	if err != nil {
		t.Fatal(err)
	}
	var plan strings.Builder
	for rows.Next() {
		var line string
		rows.Scan(&line)
		plan.WriteString(line + "\n")
	}
	rows.Close()
	p := plan.String()
	if len(p) > 1500 {
		t.Log("plan (cell lists cut):\n" + planShape(p))
	}
	if !strings.Contains(p, "push_areas_match_idx") {
		t.Error("the match does not use push_areas_match_idx")
	}
	if strings.Contains(p, "Seq Scan on push_subscription") {
		t.Error("the match scans a whole table:\n" + planShape(p))
	}

	got, last, start := 0, firstUUID, time.Now()
	for {
		args[3] = last
		rs, err := e.pool.Query(ctx, subsSQL, args...)
		if err != nil {
			t.Fatal(err)
		}
		k := 0
		for rs.Next() {
			var id, ep, p256, au, lang string
			var recent int
			var already bool
			if err := rs.Scan(&id, &ep, &p256, &au, &lang, &recent, &already); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(ep, tag) {
				got++
			}
			last = id
			k++
		}
		rs.Close()
		if k < subBatch {
			break
		}
	}
	t.Logf("paged match over %d registrations took %v", n, time.Since(start))
	if got != want {
		t.Errorf("found %d devices, want %d", got, want)
	}
}
