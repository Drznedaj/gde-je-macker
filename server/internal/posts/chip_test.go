package posts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const (
	testChipKey = "test-chip-key-0123456789-abcdefghij"
	chipA       = "941000012345678"
	chipB       = "941000087654321"
)

func chipPost(kind, chipNumber string) map[string]any {
	p := validPost()
	p["kind"] = kind
	p["chipped"] = "yes"
	if chipNumber != "" {
		p["chip_number"] = chipNumber
	}
	return p
}

// createApproved creates a post and approves it, so it takes part in chip matching.
func (e *env) createApproved(body map[string]any) (PostWithToken, int) {
	e.t.Helper()
	p, code := e.create(body)
	if code == http.StatusCreated {
		e.approve(p.ID)
		e.h.notifyChipMatch(p.ID) // what a moderation-approve step will do
	}
	return p, code
}

func (e *env) approve(id string) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE posts SET moderation = 'approved' WHERE id = $1`, id); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) chipMsg(postID, chip string) (int, string) {
	e.t.Helper()
	c, b := e.do("POST", "/api/v1/posts/"+postID+"/messages", "", map[string]string{"body": "Mislim da je moj", "chip_number": chip})
	return c, string(b)
}

func (e *env) manageGet(p PostWithToken) Post {
	e.t.Helper()
	c, b := e.do("GET", "/api/v1/posts/"+p.ID, p.ManageToken, nil)
	if c != 200 {
		e.t.Fatalf("manage get: %d", c)
	}
	var out Post
	if err := json.Unmarshal(b, &out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestChipValidationAndHashOnly(t *testing.T) {
	e := newEnv(t)
	for name, body := range map[string]map[string]any{
		"14 digits":       chipPost("found", "94100001234567"),
		"16 digits":       chipPost("found", "9410000123456789"),
		"letters":         chipPost("found", "94100001234567A"),
		"not chipped":     {"chipped": "no", "chip_number": chipA},
		"unknown chipped": {"chip_number": chipA},
		"bad chipped":     {"chipped": "maybe"},
	} {
		full := validPost()
		for k, v := range body {
			full[k] = v
		}
		c, b := e.do("POST", "/api/v1/posts", "", full)
		if c != 422 {
			t.Errorf("%s: %d", name, c)
		}
		if strings.Contains(string(b), "9410000") {
			t.Errorf("%s: error response echoes the chip number", name)
		}
	}

	p, code := e.createApproved(chipPost("found", "941 0000 1234 5678"))
	if code != 201 {
		t.Fatalf("create with spaced chip: %d", code)
	}
	if p.Chipped != "yes" {
		t.Errorf("chipped = %q", p.Chipped)
	}
	var stored []byte
	if err := e.pool.QueryRow(context.Background(), `SELECT chip_hmac FROM posts WHERE id = $1`, p.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, chipHash([]byte(testChipKey), chipA)) {
		t.Error("stored value is not the keyed hash of the digits")
	}
	plain := sha256.Sum256([]byte(chipA))
	if bytes.Equal(stored, plain[:]) {
		t.Error("stored a plain SHA-256")
	}
	if bytes.Equal(chipHash([]byte("another-key-another-key-another-key"), chipA), stored) {
		t.Error("hash does not depend on the key")
	}

	// A post without chipped defaults to unknown and has no hash.
	q, _ := e.create(validPost())
	if q.Chipped != "unknown" {
		t.Errorf("default chipped = %q", q.Chipped)
	}
}

func TestChipMatchBothDirections(t *testing.T) {
	e := newEnv(t)
	e.h.spawn = func(f func()) { f() }
	e.h.chipSets = nil // this test sets more chips than the daily cap allows
	fp := &fakePusher{}
	e.h.SetPusher(fp)
	reg := func(p PostWithToken) {
		e.do("PUT", "/api/v1/posts/"+p.ID+"/owner-push", p.ManageToken, map[string]string{"transport": "fcm", "endpoint": "tok-" + p.ID})
	}

	// Lost first, found second: the lost owner is pushed.
	lost, _ := e.createApproved(chipPost("lost", chipA))
	reg(lost)
	other, _ := e.createApproved(chipPost("found", chipB))
	if len(e.manageGet(lost).ChipMatches) != 0 || len(e.manageGet(other).ChipMatches) != 0 {
		t.Fatal("different chips must not match")
	}
	found, _ := e.createApproved(chipPost("found", chipA))
	if len(fp.payloads) != 1 || !strings.Contains(fp.payloads[0], `"chip_match"`) || !strings.Contains(fp.payloads[0], lost.ID) {
		t.Fatalf("pushes: %v", fp.payloads)
	}
	if strings.Contains(fp.payloads[0], found.ID) || strings.Contains(fp.payloads[0], chipA) {
		t.Error("push leaks the other post or the chip")
	}
	if m := e.manageGet(lost).ChipMatches; len(m) != 1 || m[0] != found.ID {
		t.Errorf("lost manage view: %v", m)
	}
	if m := e.manageGet(found).ChipMatches; len(m) != 1 || m[0] != lost.ID {
		t.Errorf("found manage view: %v", m)
	}

	// Nothing about the match is public, and a wrong token gets the public view.
	for _, tok := range []string{"", lost.ManageToken[:42] + "x"} {
		c, b := e.do("GET", "/api/v1/posts/"+lost.ID, tok, nil)
		if c != 200 || strings.Contains(string(b), "chip_matches") || strings.Contains(string(b), found.ID) {
			t.Errorf("public view leaks the match: %d %s", c, b)
		}
	}

	// Found first, lost second (set via PATCH): both directions.
	fp.payloads = nil
	found2, _ := e.createApproved(chipPost("found", ""))
	lost2, _ := e.createApproved(chipPost("lost", ""))
	reg(lost2)
	if len(e.manageGet(lost2).ChipMatches) != 0 {
		t.Fatal("no chip, no match")
	}
	if c, _ := e.do("PATCH", "/api/v1/posts/"+found2.ID, found2.ManageToken, map[string]any{"chip_number": "941000099999999"}); c != 200 {
		t.Fatalf("patch chip: %d", c)
	}
	if len(fp.payloads) != 0 {
		t.Fatal("a lone chip must not push")
	}
	if c, b := e.do("PATCH", "/api/v1/posts/"+lost2.ID, lost2.ManageToken, map[string]any{"chip_number": "941000099999999"}); c != 200 {
		t.Fatalf("patch chip: %d %s", c, b)
	}
	if len(fp.payloads) != 1 || !strings.Contains(fp.payloads[0], lost2.ID) {
		t.Fatalf("pushes after patch: %v", fp.payloads)
	}
	if m := e.manageGet(found2).ChipMatches; len(m) != 1 || m[0] != lost2.ID {
		t.Errorf("found2 manage view: %v", m)
	}

	// Same kind never matches; a reunited post drops out and loses its hash.
	dup, _ := e.createApproved(chipPost("lost", chipA))
	if m := e.manageGet(dup).ChipMatches; len(m) != 1 || m[0] != found.ID {
		t.Errorf("a second lost post matches only the found one: %v", m)
	}
	if c, _ := e.do("POST", "/api/v1/posts/"+found.ID+"/reunite", found.ManageToken, map[string]any{}); c != 200 {
		t.Fatalf("reunite: %d", c)
	}
	var n int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM posts WHERE id = $1 AND chip_hmac IS NOT NULL`, found.ID).Scan(&n)
	if n != 0 {
		t.Error("reunite kept chip_hmac")
	}
	if len(e.manageGet(lost).ChipMatches) != 0 {
		t.Error("reunited post still matches")
	}
}

func TestChipPatchRules(t *testing.T) {
	e := newEnv(t)
	p, _ := e.createApproved(chipPost("found", chipA))
	path := "/api/v1/posts/" + p.ID
	if c, _ := e.do("PATCH", path, p.ManageToken, map[string]any{"chip_number": "123"}); c != 422 {
		t.Errorf("bad chip: %d", c)
	}
	q, _ := e.create(validPost())
	if c, _ := e.do("PATCH", "/api/v1/posts/"+q.ID, q.ManageToken, map[string]any{"chip_number": chipA}); c != 422 {
		t.Errorf("chip on a post not marked chipped: %d", c)
	}
	// Leaving "yes" drops the hash; an empty number removes it.
	if c, _ := e.do("PATCH", path, p.ManageToken, map[string]any{"chipped": "no"}); c != 200 {
		t.Fatalf("patch: %d", c)
	}
	var n int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM posts WHERE id = $1 AND chip_hmac IS NOT NULL`, p.ID).Scan(&n)
	if n != 0 {
		t.Error("chipped=no kept the hash")
	}
	e.do("PATCH", path, p.ManageToken, map[string]any{"chipped": "yes", "chip_number": chipA})
	e.do("PATCH", path, p.ManageToken, map[string]any{"chip_number": ""})
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM posts WHERE id = $1 AND chip_hmac IS NOT NULL`, p.ID).Scan(&n)
	if n != 0 {
		t.Error("empty chip_number kept the hash")
	}
}

func TestChipClaimCheck(t *testing.T) {
	e := newEnv(t)
	found, _ := e.createApproved(chipPost("found", chipA))
	lost, _ := e.createApproved(chipPost("lost", chipA))

	if c, _ := e.chipMsg(found.ID, "123"); c != 422 {
		t.Errorf("malformed claim: %d", c)
	}
	if c, _ := e.chipMsg(lost.ID, chipA); c != 422 {
		t.Errorf("claim on a lost post: %d", c)
	}
	c, body := e.chipMsg(found.ID, chipA)
	if c != 201 || strings.Contains(body, "chip_verified") {
		t.Errorf("claim response must not reveal the result: %d %s", c, body)
	}
	if c, _ := e.chipMsg(found.ID, chipB); c != 201 {
		t.Fatalf("wrong claim: %d", c)
	}
	e.msg(found.ID, "bez cipa")
	nv := 0
	for _, m := range e.messages(found) {
		if m.ChipVerified {
			nv++
		}
	}
	if nv != 1 {
		t.Errorf("owner list shows %d verified messages, want 1", nv)
	}
	var verified, total int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FILTER (WHERE chip_verified), count(*) FROM post_messages WHERE post_id = $1`, found.ID).Scan(&verified, &total)
	if verified != 1 || total != 3 {
		t.Errorf("verified=%d total=%d", verified, total)
	}
	// The number is stored nowhere in messages.
	var leaked int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM post_messages WHERE body LIKE '%'||$1||'%'`, chipA).Scan(&leaked)
	if leaked != 0 {
		t.Error("chip number in message body")
	}

	// Limit: 5 claim attempts per post and sender per day, then 429.
	e2 := newEnv(t)
	e2.h.limits = nil // isolate the chip limit from the message limit
	f2, _ := e2.create(chipPost("found", chipA))
	for i := 1; i <= chipAttemptsPerDay; i++ {
		if c, _ := e2.chipMsg(f2.ID, chipB); c != 201 {
			t.Fatalf("attempt %d: %d", i, c)
		}
	}
	if c, _ := e2.chipMsg(f2.ID, chipA); c != 429 {
		t.Errorf("attempt 6: %d, want 429", c)
	}
	if c := e2.msg(f2.ID, "plain message without a chip"); c != 201 {
		t.Errorf("plain messages are not limited by the chip limit: %d", c)
	}
	// Another post has its own budget.
	f3, _ := e2.create(chipPost("found", chipA))
	if c, _ := e2.chipMsg(f3.ID, chipA); c != 201 {
		t.Errorf("other post: %d", c)
	}
}

func TestChipHashNeverInAnyResponse(t *testing.T) {
	// Digits no other test (in this or any package sharing the DB) writes anywhere, so list and gallery
	// responses that include other tests' rows cannot contain them (story 062 flaky test).
	const leakChip = "941000099900042"
	e := newEnv(t)
	found, _ := e.createApproved(chipPost("found", leakChip))
	lost, _ := e.createApproved(chipPost("lost", leakChip))
	e.chipMsg(found.ID, leakChip)

	h := chipHash([]byte(testChipKey), leakChip)
	needles := []string{"chip_hmac", leakChip, hex.EncodeToString(h), base64.StdEncoding.EncodeToString(h),
		base64.RawStdEncoding.EncodeToString(h), base64.URLEncoding.EncodeToString(h), base64.RawURLEncoding.EncodeToString(h)}
	check := func(what string, b []byte) {
		for _, n := range needles {
			if strings.Contains(string(b), n) {
				t.Errorf("%s leaks %q", what, n)
			}
		}
	}
	bbox := "/api/v1/posts?bbox=18.9,42.3,23,46"
	for _, p := range []PostWithToken{found, lost} {
		id, tok := p.ID, p.ManageToken
		_, b := e.do("GET", "/api/v1/posts/"+id, "", nil)
		check("public get", b)
		_, b = e.do("GET", "/api/v1/posts/"+id, tok, nil)
		check("manage get", b)
		_, b = e.do("PATCH", "/api/v1/posts/"+id, tok, map[string]any{"description": "nova", "chip_number": leakChip})
		check("patch", b)
		_, b = e.do("POST", "/api/v1/posts/"+id+"/renew", tok, nil)
		check("renew", b)
		_, b = e.do("GET", "/api/v1/posts/"+id+"/messages", tok, nil)
		check("messages", b)
	}
	_, b := e.do("GET", bbox, "", nil)
	check("list", b)
	_, b = e.do("GET", bbox+"&kind=found", "", nil)
	check("list filtered", b)
	_, b = e.do("GET", "/api/v1/reunited", "", nil)
	check("reunited gallery", b)
	var created map[string]any
	c, b := e.do("POST", "/api/v1/posts", "", chipPost("found", leakChip))
	if c != 201 {
		t.Fatalf("create: %d", c)
	}
	check("create", b)
	_ = json.Unmarshal(b, &created)
	e.pool.Exec(context.Background(), `DELETE FROM posts WHERE id = $1`, created["id"])

	// Reunite (kept and not kept) responses.
	_, b = e.do("POST", "/api/v1/posts/"+lost.ID+"/reunite", lost.ManageToken, map[string]any{"keep": true})
	check("reunite", b)
	_, b = e.do("GET", "/api/v1/posts/"+lost.ID, lost.ManageToken, nil)
	check("kept manage get", b)
}

func TestManageGetHeaders(t *testing.T) {
	e := newEnv(t)
	p, _ := e.create(validPost())
	get := func(tok string) *http.Response {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/posts/"+p.ID, nil)
		if tok != "" {
			req.Header.Set("X-Manage-Token", tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	for name, tok := range map[string]string{"owner": p.ManageToken, "public": "", "wrong token": strings.Repeat("a", 43)} {
		r := get(tok)
		if r.Header.Get("Vary") != "X-Manage-Token" {
			t.Errorf("%s: Vary = %q", name, r.Header.Get("Vary"))
		}
		want := name == "owner"
		if got := r.Header.Get("Cache-Control") == "private, no-store"; got != want {
			t.Errorf("%s: Cache-Control = %q", name, r.Header.Get("Cache-Control"))
		}
	}

	// A reunited post reports its real status to its owner.
	e.do("POST", "/api/v1/posts/"+p.ID+"/reunite", p.ManageToken, map[string]any{"keep": false})
	if got := e.manageGet(p).Status; got != "reunited" {
		t.Errorf("status = %q", got)
	}
}

func TestChipKeyMissing(t *testing.T) {
	e := newEnv(t)
	e.h.store.chipKey = nil
	c, _ := e.do("POST", "/api/v1/posts", "", chipPost("found", chipA))
	if c != 500 {
		t.Errorf("no key must fail closed, got %d", c)
	}
}

func TestChipSetLimits(t *testing.T) {
	// Per sender: 5 chip numbers per day across creates and edits.
	e := newEnv(t)
	for i := 0; i < chipAttemptsPerDay; i++ {
		if _, c := e.create(chipPost("found", "94100000000000"+string(rune('0'+i)))); c != 201 {
			t.Fatalf("create %d: %d", i, c)
		}
	}
	if c, _ := e.do("POST", "/api/v1/posts", "", chipPost("found", chipA)); c != 429 {
		t.Errorf("6th create with a chip: %d, want 429", c)
	}
	if c, _ := e.do("POST", "/api/v1/posts", "", validPost()); c != 201 {
		t.Errorf("a create without a chip is not limited: %d", c)
	}
	p, _ := e.create(validPost())
	e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]any{"chipped": "yes"})
	if c, _ := e.do("PATCH", "/api/v1/posts/"+p.ID, p.ManageToken, map[string]any{"chip_number": chipA}); c != 429 {
		t.Errorf("edit over the sender cap: %d, want 429", c)
	}

	// Per post: 3 sets per day; empty numbers and other edits are free.
	e2 := newEnv(t)
	q, _ := e2.create(validPost())
	path := "/api/v1/posts/" + q.ID
	e2.do("PATCH", path, q.ManageToken, map[string]any{"chipped": "yes"})
	for i := 0; i < chipSetsPerPostDay; i++ {
		if c, _ := e2.do("PATCH", path, q.ManageToken, map[string]any{"chip_number": "94100000000000" + string(rune('0'+i))}); c != 200 {
			t.Fatalf("set %d: %d", i, c)
		}
	}
	if c, _ := e2.do("PATCH", path, q.ManageToken, map[string]any{"chip_number": chipB}); c != 429 {
		t.Errorf("4th set on one post: %d, want 429", c)
	}
	if c, _ := e2.do("PATCH", path, q.ManageToken, map[string]any{"chip_number": ""}); c != 200 {
		t.Errorf("removing the number is not limited: %d", c)
	}
	if c, _ := e2.do("PATCH", path, q.ManageToken, map[string]any{"description": "nova"}); c != 200 {
		t.Errorf("other edits are not limited: %d", c)
	}
}

func TestChipMatchNeedsApprovalAndPushesOncePerPair(t *testing.T) {
	e := newEnv(t)
	e.h.spawn = func(f func()) { f() }
	fp := &fakePusher{}
	e.h.SetPusher(fp)
	lost, _ := e.create(chipPost("lost", chipA)) // pending
	e.do("PUT", "/api/v1/posts/"+lost.ID+"/owner-push", lost.ManageToken, map[string]string{"transport": "fcm", "endpoint": "tok"})
	found, _ := e.create(chipPost("found", chipA)) // pending
	// Pending posts are publicly listed, so the owner-only notice shows in both views, but no push yet.
	if len(fp.payloads) != 0 || len(e.manageGet(lost).ChipMatches) != 1 || len(e.manageGet(found).ChipMatches) != 1 {
		t.Fatal("pending pair: notice in both views, no push")
	}
	e.approve(found.ID)
	e.h.notifyChipMatch(found.ID)
	if len(fp.payloads) != 0 {
		t.Fatal("the push needs both sides approved")
	}
	e.pool.Exec(context.Background(), `UPDATE posts SET moderation = 'held' WHERE id = $1`, lost.ID)
	if len(e.manageGet(found).ChipMatches) != 0 {
		t.Fatal("a held post is not publicly listed: no notice")
	}
	e.approve(lost.ID)
	if len(e.manageGet(found).ChipMatches) != 1 || len(e.manageGet(lost).ChipMatches) != 1 {
		t.Fatal("both approved: expected a match")
	}
	// The same number set again (and again) pushes once for the pair.
	for i := 0; i < 2; i++ {
		if c, _ := e.do("PATCH", "/api/v1/posts/"+found.ID, found.ManageToken, map[string]any{"chip_number": chipA}); c != 200 {
			t.Fatalf("patch: %d", c)
		}
	}
	if len(fp.payloads) != 1 {
		t.Fatalf("pushes: %d, want 1", len(fp.payloads))
	}
	// A different found post is a new pair.
	f2, _ := e.createApproved(chipPost("found", chipA))
	_ = f2
	if len(fp.payloads) != 2 {
		t.Errorf("new pair should push: %d", len(fp.payloads))
	}
}
