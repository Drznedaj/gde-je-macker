package admin

import (
	"context"
	"encoding/csv"
	"net/http"
	"strconv"
	"time"
)

// minShown is the smallest city count shown; 1 to 4 are shown as "<5".
const minShown = 5

// StatDay is one day of the visitor chart.
type StatDay struct {
	Day       string `json:"day"`
	Visitors  int64  `json:"visitors"`
	PageOpens int64  `json:"page_opens"`
	Restarted bool   `json:"restarted"` // the server restarted that day: some visitors may be counted twice
}

// StatItem is one dimension total. N is null (and Label "<5") for a small city count.
type StatItem struct {
	Dim   string `json:"dim"`
	N     *int64 `json:"n"`
	Label string `json:"label"`
}

// StatExisting holds numbers taken from existing data (no new collection).
type StatExisting struct {
	ActiveAlertRegistrations int64 `json:"active_alert_registrations"`
	ActivePosts              int64 `json:"active_posts"`
	PostsWaitingForReview    int64 `json:"posts_waiting_for_review"`
	ReunitedTotal            int64 `json:"reunited_total"`
}

// Stats is the response of GET /admin/stats.
type Stats struct {
	Days          int                   `json:"days"`
	From          string                `json:"from"`
	To            string                `json:"to"`
	Daily         []StatDay             `json:"daily"`
	VisitorsSum   int64                 `json:"visitors_sum"`      // sum of daily visitors, not unique people
	Events        map[string][]StatItem `json:"events"`            // event -> dimension totals (event with no dimension: dim "")
	CityTotal     StatItem              `json:"city_picked_total"` // all city picks together, never reveals a hidden city
	Existing      StatExisting          `json:"existing"`
	RestartedDays []string              `json:"restarted_days"`
}

func parseDays(r *http.Request) (int, bool) {
	switch r.URL.Query().Get("days") {
	case "", "30":
		return 30, true
	case "7":
		return 7, true
	case "90":
		return 90, true
	}
	return 0, false
}

type statRow struct {
	day, event, dim string
	n               int64
}

func (h *Handler) statRows(ctx context.Context, from, to string) ([]statRow, error) {
	rows, err := h.pool.Query(ctx, `SELECT day::text, event, dim, n FROM site_stats WHERE day BETWEEN $1::date AND $2::date ORDER BY day, event, dim`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []statRow
	for rows.Next() {
		var s statRow
		if err := rows.Scan(&s.day, &s.event, &s.dim, &s.n); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (h *Handler) restartDays(ctx context.Context, from, to string) (map[string]bool, []string, error) {
	rows, err := h.pool.Query(ctx, `SELECT day::text FROM site_stats_restart_days WHERE day BETWEEN $1::date AND $2::date ORDER BY day`, from, to)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	m, list := map[string]bool{}, []string{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, nil, err
		}
		m[d] = true
		list = append(list, d)
	}
	return m, list, rows.Err()
}

// shown hides small city counts. Only city_picked is affected.
func shown(event string, n int64) (*int64, string) {
	if event == "city_picked" && n < minShown {
		return nil, "<" + strconv.Itoa(minShown)
	}
	return &n, strconv.FormatInt(n, 10)
}

// cityTotal sums all city picks. Shown only from 5 up. If the hidden cities (1 to 4 each) add up to 1 to 4,
// the exact total would reveal them by subtraction, so only the visible part is given, as "N+".
func cityTotal(dims map[string]int64) StatItem {
	var all, visible int64
	for _, n := range dims {
		all += n
		if n >= minShown {
			visible += n
		}
	}
	if all < minShown {
		return StatItem{Label: "<" + strconv.Itoa(minShown)}
	}
	if hidden := all - visible; hidden > 0 && hidden < minShown {
		return StatItem{N: &visible, Label: strconv.FormatInt(visible, 10) + "+"}
	}
	return StatItem{N: &all, Label: strconv.FormatInt(all, 10)}
}

func belgrade() *time.Location {
	if l, err := time.LoadLocation("Europe/Belgrade"); err == nil {
		return l
	}
	return time.UTC
}

// stats serves GET /admin/stats?days=7|30|90.
func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	days, ok := parseDays(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_days")
		return
	}
	ctx := r.Context()
	to := h.now().In(belgrade())
	from := to.AddDate(0, 0, -(days - 1))
	fromS, toS := from.Format("2006-01-02"), to.Format("2006-01-02")
	rows, err := h.statRows(ctx, fromS, toS)
	if err != nil {
		h.internal(w, "stats", err)
		return
	}
	restarted, restartList, err := h.restartDays(ctx, fromS, toS)
	if err != nil {
		h.internal(w, "stats", err)
		return
	}
	out := Stats{Days: days, From: fromS, To: toS, Events: map[string][]StatItem{}, RestartedDays: restartList}
	byDay := map[string]*StatDay{}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		s := d.Format("2006-01-02")
		byDay[s] = &StatDay{Day: s, Restarted: restarted[s]}
	}
	totals := map[string]map[string]int64{}
	for _, s := range rows {
		if d := byDay[s.day]; d != nil {
			switch s.event {
			case "visitors":
				d.Visitors += s.n
				out.VisitorsSum += s.n
			case "page_open":
				d.PageOpens += s.n
			}
		}
		if s.event == "visitors" {
			continue
		}
		if totals[s.event] == nil {
			totals[s.event] = map[string]int64{}
		}
		totals[s.event][s.dim] += s.n
	}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		out.Daily = append(out.Daily, *byDay[d.Format("2006-01-02")])
	}
	out.CityTotal = cityTotal(totals["city_picked"])
	for ev, dims := range totals {
		items := []StatItem{}
		for dim, n := range dims {
			p, label := shown(ev, n)
			items = append(items, StatItem{Dim: dim, N: p, Label: label})
		}
		sortItems(items)
		out.Events[ev] = items
	}
	if err := h.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM push_subscriptions),
		(SELECT count(*) FROM posts WHERE status = 'active' AND moderation = 'approved'),
		(SELECT count(*) FROM posts WHERE status = 'active' AND moderation IN ('pending', 'held')),
		(SELECT count(*) FROM post_outcomes WHERE outcome = 'reunited')`).
		Scan(&out.Existing.ActiveAlertRegistrations, &out.Existing.ActivePosts, &out.Existing.PostsWaitingForReview, &out.Existing.ReunitedTotal); err != nil {
		h.internal(w, "stats", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func sortItems(items []StatItem) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].Dim < items[j-1].Dim; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// statsCSV serves GET /admin/stats.csv?days=7|30|90: the daily totals, one row per day, event and dimension.
// City counts of 1 to 4 are written as "<5".
func (h *Handler) statsCSV(w http.ResponseWriter, r *http.Request) {
	days, ok := parseDays(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_days")
		return
	}
	to := h.now().In(belgrade())
	from := to.AddDate(0, 0, -(days - 1))
	rows, err := h.statRows(r.Context(), from.Format("2006-01-02"), to.Format("2006-01-02"))
	if err != nil {
		h.internal(w, "stats_csv", err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="statistika-`+strconv.Itoa(days)+`-dana.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"day", "event", "dim", "count"})
	for _, s := range rows {
		_, label := shown(s.event, s.n)
		_ = cw.Write([]string{s.day, s.event, s.dim, label})
	}
	cw.Flush()
}
