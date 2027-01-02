package moderation

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// RuleInput is the text stage 1 looks at. Contact is the poster's own public
// contact field: phone numbers in it are expected, so only the other rules see it.
type RuleInput struct {
	Name, Description, Contact string
}

// Hit is a clear stage-1 result. Reason names the rule (and the blocklist term);
// it is stored with the post's moderation log, never written to application logs.
type Hit struct {
	Rule   string
	Action string // ActionHeld or ActionRejected
	Reason string
}

var (
	emailRe = regexp.MustCompile(`[\w.+-]+@[\w-]+(\.[\w-]+)+`)
	linkRe  = regexp.MustCompile(`(?i)(https?://\S+|www\.\S+|\b[a-z0-9-]+(\.[a-z0-9-]+)*\.(com|net|org|rs|ru|xyz|top|click|info|me|io|co|ly|link|shop|site|online)\b)`)
	phoneRe = regexp.MustCompile(`\+?\d[\d\s().\-/]{6,}\d`)
)

// minPhoneDigits keeps dates such as 12.03.2026 (8 digits) from counting as phone numbers.
const minPhoneDigits = 9

// CheckRules runs stage 1: no network, no model. A clear hit returns ok=true;
// when several rules hit, a rejection wins over a hold.
func (c Config) CheckRules(in RuleInput) (Hit, bool) {
	var hits []Hit
	all := strings.Join([]string{in.Name, in.Description, in.Contact}, "\n")
	text := strings.Join([]string{in.Name, in.Description}, "\n")

	if n := len(linkRe.FindAllString(emailRe.ReplaceAllString(all, " "), -1)); n > c.Rules.Links.Max {
		hits = append(hits, Hit{"links", c.Rules.Links.Action, fmt.Sprintf("rule links: %d links", n)})
	}
	if n := distinctPhones(text); n > c.Rules.Phones.Max {
		hits = append(hits, Hit{"phones", c.Rules.Phones.Action, fmt.Sprintf("rule phones: %d numbers in the text", n)})
	}
	if repeatRun(all) >= c.Rules.Repeat.MinRun {
		hits = append(hits, Hit{"repeat", c.Rules.Repeat.Action, "rule repeat: repeated characters"})
	}
	padded := " " + normalize(all) + " "
	for _, t := range c.Rules.Blocklist {
		if strings.Contains(padded, " "+normalize(t.Term)) {
			hits = append(hits, Hit{"blocklist", t.Action, "rule blocklist: " + t.Term})
		}
	}
	for _, h := range hits {
		if h.Action == ActionRejected {
			return h, true
		}
	}
	if len(hits) > 0 {
		return hits[0], true
	}
	return Hit{}, false
}

func distinctPhones(s string) int {
	seen := map[string]bool{}
	for _, m := range phoneRe.FindAllString(s, -1) {
		var d strings.Builder
		for _, r := range m {
			if r >= '0' && r <= '9' {
				d.WriteRune(r)
			}
		}
		if n := d.Len(); n >= minPhoneDigits && n <= 15 {
			seen[d.String()] = true
		}
	}
	return len(seen)
}

func repeatRun(s string) int {
	best, run := 0, 0
	var prev rune
	for _, r := range strings.ToLower(s) {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) { // only letters and digits count
			prev, run = 0, 0
			continue
		}
		if r == prev {
			run++
		} else {
			run = 1
		}
		prev = r
		best = max(best, run)
	}
	return best
}

var cyr = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'ђ': "dj", 'е': "e", 'ж': "z", 'з': "z", 'и': "i",
	'ј': "j", 'к': "k", 'л': "l", 'љ': "lj", 'м': "m", 'н': "n", 'њ': "nj", 'о': "o", 'п': "p", 'р': "r",
	'с': "s", 'т': "t", 'ћ': "c", 'у': "u", 'ф': "f", 'х': "h", 'ц': "c", 'ч': "c", 'џ': "dz", 'ш': "s",
	'č': "c", 'ć': "c", 'š': "s", 'ž': "z", 'đ': "dj",
}

var leet = map[rune]rune{'0': 'o', '1': 'i', '3': 'e', '4': 'a', '5': 's', '7': 't', '@': 'a', '$': 's'}

// normalize maps sr-Cyrl and sr-Latn (with or without diacritics) to one plain
// lowercase ASCII form, undoes common digit/symbol swaps, and turns everything
// else into single spaces.
func normalize(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(s) {
		if l, ok := leet[r]; ok {
			r = l
		}
		if m, ok := cyr[r]; ok {
			b.WriteString(m)
			space = false
			continue
		}
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
			space = false
			continue
		}
		if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}
