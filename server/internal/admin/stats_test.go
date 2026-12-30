package admin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStatsBadDays(t *testing.T) {
	h, _ := newHandler(t, nil, nil) // never reaches the database
	for _, p := range []string{"/admin/stats?days=5", "/admin/stats.csv?days=abc"} {
		if w := do(router(h), "GET", p, token, ""); w.Code != 400 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

func TestSmallCityCountsAreHidden(t *testing.T) {
	for _, c := range []struct {
		event string
		n     int64
		label string
		null  bool
	}{
		{"city_picked", 1, "<5", true}, {"city_picked", 4, "<5", true}, {"city_picked", 5, "5", false},
		{"post_opened", 1, "1", false}, {"source", 3, "3", false},
	} {
		p, label := shown(c.event, c.n)
		if label != c.label || (p == nil) != c.null {
			t.Errorf("%s %d: %v %q", c.event, c.n, p, label)
		}
	}
}

func TestStatsFromDatabase(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name = 'site_stats'`).Scan(&n); err != nil || n == 0 {
		t.Skip("migration 0002 not applied (run make db-reset): integration test skipped")
	}
	// Use days far in the past relative to a fixed clock so real data does not matter.
	e.h.now = func() time.Time { return time.Date(2031, 6, 15, 12, 0, 0, 0, time.UTC) }
	e.exec(`DELETE FROM site_stats WHERE day BETWEEN '2031-06-01' AND '2031-06-30'`)
	e.exec(`DELETE FROM site_stats_restart_days WHERE day BETWEEN '2031-06-01' AND '2031-06-30'`)
	t.Cleanup(func() {
		e.pool.Exec(ctx, `DELETE FROM site_stats WHERE day BETWEEN '2031-06-01' AND '2031-06-30'`)
		e.pool.Exec(ctx, `DELETE FROM site_stats_restart_days WHERE day BETWEEN '2031-06-01' AND '2031-06-30'`)
	})
	e.exec(`INSERT INTO site_stats (day, event, dim, n) VALUES
		('2031-06-14', 'visitors', '', 10), ('2031-06-15', 'visitors', '', 7),
		('2031-06-14', 'page_open', '', 25), ('2031-06-14', 'source', 'google', 6),
		('2031-06-14', 'city_picked', 'nis', 3), ('2031-06-15', 'city_picked', 'beograd', 4),
		('2031-06-15', 'city_picked', 'subotica', 2), ('2031-06-14', 'city_picked', 'subotica', 3)`)
	e.exec(`INSERT INTO site_stats_restart_days (day) VALUES ('2031-06-15')`)

	w := do(e.rt, "GET", "/admin/stats?days=7", token, "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var s Stats
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Days != 7 || len(s.Daily) != 7 || s.VisitorsSum != 17 {
		t.Errorf("days %d daily %d sum %d", s.Days, len(s.Daily), s.VisitorsSum)
	}
	last := s.Daily[6]
	if last.Day != "2031-06-15" || last.Visitors != 7 || !last.Restarted || s.Daily[5].Restarted {
		t.Errorf("daily %+v", s.Daily[5:])
	}
	if s.Daily[5].PageOpens != 25 {
		t.Errorf("page opens %+v", s.Daily[5])
	}
	if _, ok := s.Events["visitors"]; ok {
		t.Error("visitors listed as an event")
	}
	got := map[string]string{}
	for _, it := range s.Events["city_picked"] {
		got[it.Dim] = it.Label
		if it.N != nil && *it.N < 5 {
			t.Errorf("small count shown: %+v", it)
		}
	}
	// nis 3 and beograd 4 are hidden; subotica 2+3 = 5 is shown.
	if got["nis"] != "<5" || got["beograd"] != "<5" || got["subotica"] != "5" {
		t.Errorf("cities %v", got)
	}

	// total over all cities: 3 + 4 + 5 = 12, the hidden part (7) is at least 5, so it is exact
	if s.CityTotal.N == nil || *s.CityTotal.N != 12 || s.CityTotal.Label != "12" {
		t.Errorf("city total %+v", s.CityTotal)
	}

	c := do(e.rt, "GET", "/admin/stats.csv?days=7", token, "")
	if c.Code != 200 || !strings.HasPrefix(c.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("csv %d %q", c.Code, c.Header().Get("Content-Type"))
	}
	body := c.Body.String()
	if !strings.HasPrefix(body, "day,event,dim,count\n") || !strings.Contains(body, "2031-06-14,city_picked,nis,<5\n") ||
		!strings.Contains(body, "2031-06-14,source,google,6\n") || strings.Contains(body, "city_picked,nis,3") {
		t.Errorf("csv:\n%s", body)
	}
}

func TestCityTotal(t *testing.T) {
	cases := []struct {
		name  string
		dims  map[string]int64
		label string
		null  bool
	}{
		{"none", nil, "<5", true},
		{"all small, under 5", map[string]int64{"a": 2, "b": 2}, "<5", true},
		{"all small, 5 or more", map[string]int64{"a": 4, "b": 3}, "7", false},
		{"visible only", map[string]int64{"a": 6, "b": 9}, "15", false},
		{"one hidden city would show by subtraction", map[string]int64{"a": 6, "b": 2}, "6+", false},
		{"hidden part of 5 or more is safe", map[string]int64{"a": 6, "b": 4, "c": 3}, "13", false},
	}
	for _, c := range cases {
		got := cityTotal(c.dims)
		if got.Label != c.label || (got.N == nil) != c.null {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}
