package posts

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"testing"
)

// Story 085: the exact place of a post must not be computable.

func TestRound3Rule(t *testing.T) {
	cases := []struct{ in, want float64 }{
		{44.81234, 44.812}, {20.4616, 20.462},
		{0.0005, 0.001}, {-0.0005, -0.001}, // the edge rounds away from zero
		{0.0004, 0}, {-0.0004, 0}, {0.0015, 0.002}, {-0.0015, -0.002},
		{44.8125, 44.813}, {-44.8125, -44.813}, {20.4995, 20.5}, {-20.4995, -20.5},
	}
	for _, c := range cases {
		got := round3(c.in)
		if math.Abs(got-c.want) > 1e-12 {
			t.Errorf("round3(%v) = %v, want %v", c.in, got, c.want)
		}
		if got == 0 && math.Signbit(got) {
			t.Errorf("round3(%v) is negative zero", c.in)
		}
	}
}

// TestRound3MatchesSQL: the number in the JSON and the number the list filter
// compares are the same for edge values, negatives and random values.
func TestRound3MatchesSQL(t *testing.T) {
	e := newEnv(t)
	vals := []float64{0.0005, -0.0005, 0.0004999999, -0.0004999999, 0.0015, -0.0015, 44.8125, -44.8125,
		20.4615, 20.4625, -20.4615, 44.81249999999, 0, 179.9995, -179.9995, 44.0005, 45.0005}
	r := rand.New(rand.NewSource(85))
	for i := 0; i < 3000; i++ {
		v := 18 + r.Float64()*5
		if i%2 == 0 {
			v = math.Floor(v*1000)/1000 + 0.0005 // sit on the edge
		}
		if i%3 == 0 {
			v = -v
		}
		vals = append(vals, v)
	}
	for _, v := range vals {
		var got float64
		if err := e.pool.QueryRow(context.Background(), `SELECT `+sqlRound3(`$1::float8`), v).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != round3(v) {
			t.Fatalf("value %v: SQL %v, Go %v", v, got, round3(v))
		}
	}
}

func (e *env) listIDs(bbox string) []byte {
	e.t.Helper()
	c, b := e.do("GET", "/api/v1/posts?limit=500&bbox="+bbox, "", nil)
	if c != 200 {
		e.t.Fatalf("list %s: %d", bbox, c)
	}
	return b
}

// TestBisectionFindsOnlyTheRoundedPoint: an attacker halves boxes over the API.
// The edge where the post appears is the rounded point, never the exact one.
func TestBisectionFindsOnlyTheRoundedPoint(t *testing.T) {
	e := newEnv(t)
	body := validPost()
	body["last_seen_point"] = map[string]float64{"lat": 44.81234, "lon": 20.46123}
	p, code := e.create(body)
	if code != 201 {
		t.Fatalf("create: %d", code)
	}
	// North edge: the post is in the box iff its rounded lat <= north.
	lo, hi := 44.70, 44.95
	for i := 0; i < 45; i++ {
		mid := (lo + hi) / 2
		if containsID(e.listIDs(fmt.Sprintf("20.40,44.70,20.52,%.9f", mid)), p.ID) {
			hi = mid
		} else {
			lo = mid
		}
	}
	if hi < 44.812-1e-6 || hi > 44.812+1e-6 {
		t.Errorf("north bisection ended at %.8f, want the rounded 44.812 (exact is 44.81234)", hi)
	}
	// East edge, same for longitude.
	lo, hi = 20.40, 20.52
	for i := 0; i < 45; i++ {
		mid := (lo + hi) / 2
		if containsID(e.listIDs(fmt.Sprintf("20.40,44.70,%.9f,44.95", mid)), p.ID) {
			hi = mid
		} else {
			lo = mid
		}
	}
	if hi < 20.461-1e-6 || hi > 20.461+1e-6 {
		t.Errorf("east bisection ended at %.8f, want the rounded 20.461 (exact is 20.46123)", hi)
	}
	// West and south edges: the post leaves when the edge passes the rounded point.
	if !containsID(e.listIDs("20.461,44.812,20.52,44.95"), p.ID) {
		t.Error("box starting exactly at the rounded point must contain the post")
	}
	if containsID(e.listIDs("20.4611,44.70,20.52,44.95"), p.ID) {
		t.Error("box west of nothing but past the rounded point still contains the post")
	}
	// The response shows the same rounded point the filter used.
	_, b := e.do("GET", "/api/v1/posts/"+p.ID, "", nil)
	var got Post
	_ = json.Unmarshal(b, &got)
	if got.Point == nil || got.Point.Lat != 44.812 || got.Point.Lon != 20.461 {
		t.Errorf("public point = %+v", got.Point)
	}
}

// TestWideAndEdgeBoxesDoNotDependOnExactPoint: boxes crossing lon 0 and 90, at
// the range limits, outside Serbia and inverted give the same answer whatever
// the exact digits are; membership follows the rounded point only.
func TestWideAndEdgeBoxesDoNotDependOnExactPoint(t *testing.T) {
	e := newEnv(t)
	var ids []string
	for _, pt := range [][2]float64{{44.81204, 20.46104}, {44.81249, 20.46149}, {44.81151, 20.46051}} {
		body := validPost()
		body["last_seen_point"] = map[string]float64{"lat": pt[0], "lon": pt[1]}
		p, code := e.create(body)
		if code != 201 {
			t.Fatalf("create: %d", code)
		}
		ids = append(ids, p.ID)
	}
	for _, bb := range []string{"-10,44,100,45", "-180,-90,180,90", "-1,40,91,50", "0,0,90,90", "-180,44.7,180,44.9"} {
		body := e.listIDs(bb)
		for _, id := range ids {
			if !containsID(body, id) {
				t.Errorf("box %s dropped post %s", bb, id)
			}
		}
	}
	for _, bb := range []string{"-10,0,10,10", "30,44,40,45", "20.4,50,20.5,60"} {
		body := e.listIDs(bb)
		for _, id := range ids {
			if containsID(body, id) {
				t.Errorf("box %s must not contain post %s", bb, id)
			}
		}
	}
	// An inverted box is rejected whatever the data is, so it reveals nothing.
	if c, _ := e.do("GET", "/api/v1/posts?limit=500&bbox=20.52,44.9,20.40,44.70", "", nil); c != http.StatusUnprocessableEntity {
		t.Errorf("inverted box: status %d, want 422", c)
	}
}

// TestKeptPostWithOpenReportIsHiddenEverywhere: gallery, post page and cover
// photo all hide it while a report is open; reporting still works.
func TestKeptPostWithOpenReportIsHiddenEverywhere(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, ids := e.fullPost(1, "Kept")
	if c := e.reunite(p, map[string]any{"keep": true}); c != 200 {
		t.Fatal(c)
	}
	e.pool.Exec(ctx, `UPDATE posts SET moderation = 'approved' WHERE id = $1`, p.ID)
	photo := "/api/v1/media/" + ids[0] + ".webp"
	shown := func() (gallery, page, pic bool) {
		_, err := e.h.store.ShareView(ctx, p.ID)
		c, _ := e.do("GET", photo, "", nil)
		return e.inGallery(p.ID), err == nil, c == http.StatusOK
	}
	if g, s, m := shown(); !g || !s || !m {
		t.Fatalf("before the report: gallery %v page %v photo %v", g, s, m)
	}
	// An open report arrives through the API: reporting a kept post still works.
	if c := e.report(p.ID, "198.51.100.85", "spam"); c != http.StatusAccepted {
		t.Fatalf("report of a kept post: %d", c)
	}
	if g, s, m := shown(); g || s || m {
		t.Errorf("open report: gallery %v page %v photo %v, all must be false", g, s, m)
	}
	// Even hidden, a second reporter can still report it.
	if c := e.report(p.ID, "198.51.100.86", "spam"); c != http.StatusAccepted {
		t.Errorf("second report of a hidden kept post: %d", c)
	}
	e.pool.Exec(ctx, `UPDATE reports SET handled_at = now() WHERE post_id = $1`, p.ID)
	if g, s, m := shown(); !g || !s || !m {
		t.Errorf("handled report: gallery %v page %v photo %v", g, s, m)
	}
}

// TestShareCityUsesRoundedPoint: the city on /p/{id} is picked from the rounded point.
func TestShareCityUsesRoundedPoint(t *testing.T) {
	e := newEnv(t)
	p, code := e.create(validPost())
	if code != 201 {
		t.Fatal(code)
	}
	v, err := e.h.store.ShareView(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := nearestCity(44.812, 20.461); v.City != want {
		t.Errorf("city %q, want %q", v.City, want)
	}
}
