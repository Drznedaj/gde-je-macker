package moderation

import (
	"os"
	"strings"
	"testing"
)

func testCfg(t *testing.T) Config {
	t.Helper()
	c, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEmbeddedConfigMatchesRepoConfig(t *testing.T) {
	want, err := os.ReadFile("../../../config/moderation.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(defaultYAML) {
		t.Fatal("server/internal/moderation/default_moderation.yaml differs from config/moderation.yaml; copy the config over")
	}
	if c := testCfg(t); c.Model != "claude-haiku-5-5" {
		t.Errorf("model = %q", c.Model)
	}
}

func TestRules(t *testing.T) {
	cfg := testCfg(t)
	tests := []struct {
		name   string
		in     RuleInput
		hit    bool
		action string
		rule   string
	}{
		{"clean", RuleInput{Name: "Maca", Description: "Siva macka, izgubljena kod parka u 15h.", Contact: "064 123 4567"}, false, "", ""},
		{"contact phone is exempt", RuleInput{Description: "Pas", Contact: "064 123 4567 ili 011 234 5678 ili 065 111 2222"}, false, "", ""},
		{"date is not a phone", RuleInput{Description: "Viđena 12.03.2026. i 13.03.2026. i 14.03.2026."}, false, "", ""},
		{"email in contact is not a link", RuleInput{Description: "Mačak", Contact: "pera@example.com"}, false, "", ""},
		{"one link goes to the AI", RuleInput{Description: "Slike na www.primer.rs"}, false, "", ""},
		{"two links held", RuleInput{Description: "Vidi http://a.example/x i http://b.example/y"}, true, ActionHeld, "links"},
		{"phone spam held", RuleInput{Description: "Zovi 064 111 2222, 063 333 4444, 065 555 6666"}, true, ActionHeld, "phones"},
		{"repeat held", RuleInput{Description: "Pomoooooooooooooooc"}, true, ActionHeld, "repeat"},
		{"shouting with marks is not a repeat", RuleInput{Description: "HITNO!!!!!!!!!!!!"}, false, "", ""},
		{"a line of dashes is not a repeat", RuleInput{Description: "Siva macka ---------------- kod parka"}, false, "", ""},
		{"repeated digits held", RuleInput{Description: "Broj 0000000000000"}, true, ActionHeld, "repeat"},
		{"slur sr-Latn rejected", RuleInput{Description: "Ti peder jedan"}, true, ActionRejected, "blocklist"},
		{"slur sr-Cyrl rejected", RuleInput{Description: "Нађен пас, балија"}, true, ActionRejected, "blocklist"},
		{"slur with symbols rejected", RuleInput{Name: "p3d3r"}, true, ActionRejected, "blocklist"},
		{"slur in contact", RuleInput{Description: "Mačka", Contact: "šiptar"}, true, ActionRejected, "blocklist"},
		{"scam word held", RuleInput{Description: "Pošalji novac za dostavu"}, true, ActionHeld, "blocklist"},
		{"scam phrase Cyrillic held", RuleInput{Description: "Пошаљи новац"}, true, ActionHeld, "blocklist"},
		{"novac alone is fine", RuleInput{Description: "Nagrada u novcu, bez uplate"}, false, "", ""},
		{"crypto held", RuleInput{Description: "Invest in Bitcoin now"}, true, ActionHeld, "blocklist"},
		{"rejection wins over hold", RuleInput{Description: "bitcoin http://a.example http://b.example peder"}, true, ActionRejected, "blocklist"},
		{"term inside a word is fine", RuleInput{Description: "Mačak Kapederi je sivi"}, false, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, ok := cfg.CheckRules(tc.in)
			if ok != tc.hit {
				t.Fatalf("hit = %v (%+v), want %v", ok, h, tc.hit)
			}
			if ok && (h.Action != tc.action || h.Rule != tc.rule) {
				t.Errorf("got %s/%s, want %s/%s", h.Rule, h.Action, tc.rule, tc.action)
			}
			if ok && !strings.HasPrefix(h.Reason, "rule ") {
				t.Errorf("reason %q", h.Reason)
			}
		})
	}
}

func TestConfigRejectsBadActions(t *testing.T) {
	if _, err := parse([]byte(strings.Replace(string(defaultYAML), "action: rejected", "action: nuke", 1))); err == nil {
		t.Error("bad action accepted")
	}
	if _, err := parse([]byte("model: x\nunknown: 1\n")); err == nil {
		t.Error("unknown key accepted")
	}
}
