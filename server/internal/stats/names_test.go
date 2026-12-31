package stats

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func sortedNames() []string {
	var out []string
	for n := range Names() {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func sameSet(t *testing.T, what string, got []string) {
	t.Helper()
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(sortedNames(), ",") {
		t.Errorf("%s differs from the fixed list:\n got  %v\n want %v", what, got, sortedNames())
	}
}

// The OpenAPI enum for POST /stats has exactly the server's event names.
func TestOpenAPIEnumMatchesFixedList(t *testing.T) {
	b, err := os.ReadFile("../../../docs/api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)e:\s+type: string\s+enum: \[([^\]]*page_open[^\]]*)\]`).FindSubmatch(b)
	if m == nil {
		t.Fatal("event enum not found in openapi.yaml")
	}
	var got []string
	for _, n := range strings.Split(string(m[1]), ",") {
		got = append(got, strings.TrimSpace(n))
	}
	sameSet(t, "openapi enum", got)
}

// Every event the web app sends is in the fixed list (stats.js ONCE pattern and track calls).
func TestWebEventsAreInFixedList(t *testing.T) {
	want := map[string]bool{}
	for _, n := range sortedNames() {
		want[n] = true
	}
	call := regexp.MustCompile(`track\(\[?'([a-z0-9_]+)'(?:, '([a-z0-9_]+)')*`)
	for _, f := range []string{"alerts.js", "poster.js", "postform.js", "app.js", "stats.js", "share.js"} {
		b, err := os.ReadFile("../../../web/js/" + f)
		if err != nil {
			continue
		}
		for _, m := range call.FindAllSubmatch(b, -1) {
			if !want[string(m[1])] {
				t.Errorf("%s sends %q, not in the fixed list", f, m[1])
			}
		}
	}
	b, err := os.ReadFile("../../../web/js/postform.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"post_started", "post_step2", "post_step3"} {
		if !strings.Contains(string(b), "'"+n+"'") || !want[n] {
			t.Errorf("postform.js step event %s", n)
		}
	}
}

// Every event name used by the admin page labels (stats-logic.js) is in the fixed list.
func TestAdminLabelsAreInFixedList(t *testing.T) {
	b, err := os.ReadFile("../../../web/admin/stats-logic.js")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, n := range sortedNames() {
		want[n] = true
	}
	for _, m := range regexp.MustCompile(`\b((?:post|alert)_[a-z0-9_]+|filter_used|message_sent|city_picked|page_open):`).FindAllSubmatch(b, -1) {
		if !want[string(m[1])] {
			t.Errorf("admin label for %q is not in the fixed list", m[1])
		}
	}
}
