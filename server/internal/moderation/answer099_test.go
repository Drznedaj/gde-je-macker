package moderation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// 099: the request asks for low effort and a JSON schema, has the new limit, and still no secrets.
func TestRequestHasSchemaLowEffortAndLimit099(t *testing.T) {
	f := newFakeAPI(t, 200, "approve.json", 0)
	if _, err := client(t, f).Check(context.Background(), Content{Kind: "lost", Species: "cat", Name: "Maca", Description: "Siva macka"}); err != nil {
		t.Fatal(err)
	}
	body := f.lastBody(t)
	var req struct {
		MaxTokens int `json:"max_tokens"`
		Output    struct {
			Effort string `json:"effort"`
			Format struct {
				Type   string         `json:"type"`
				Schema map[string]any `json:"schema"`
			} `json:"format"`
		} `json:"output_config"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	if req.MaxTokens < 1000 || req.Output.Effort != "low" || req.Output.Format.Type != "json_schema" {
		t.Fatalf("max_tokens %d, effort %q, format %q", req.MaxTokens, req.Output.Effort, req.Output.Format.Type)
	}
	s := req.Output.Format.Schema
	if s["additionalProperties"] != false || len(s["required"].([]any)) != 3 {
		t.Errorf("schema is not closed with all fields required: %v", s)
	}
	props := s["properties"].(map[string]any)
	if len(props["verdict"].(map[string]any)["enum"].([]any)) != 3 {
		t.Error("verdict is not an enum of three")
	}
	if _, ok := props["categories"].(map[string]any)["items"].(map[string]any)["enum"]; !ok {
		t.Error("categories are not an enum")
	}
	for _, secret := range []string{"contact", "token", "chip", "ip", "lat", "lng", "coordinates"} {
		if strings.Contains(strings.ToLower(string(body)), `"`+secret+`"`) {
			t.Errorf("request has a %q field", secret)
		}
	}
}

// 099: a cut-off or non-schema answer is a failed check, never a verdict.
func TestCutOffAnswerIsFailedCheck099(t *testing.T) {
	for _, fx := range []string{"max_tokens_thinking.json", "bad_json.json"} {
		f := newFakeAPI(t, 200, fx, 0)
		v, err := client(t, f).Check(context.Background(), Content{Kind: "lost", Species: "cat", Description: "Siva macka"})
		var inc *IncompleteError
		if !errors.As(err, &inc) || !errors.Is(err, ErrTransient) || v.Verdict != "" {
			t.Fatalf("%s: got verdict %q, err %v", fx, v.Verdict, err)
		}
		if fx == "max_tokens_thinking.json" && (inc.StopReason != "max_tokens" || inc.OutputTokens != 300) {
			t.Errorf("stop %q tokens %d", inc.StopReason, inc.OutputTokens)
		}
	}
}

// 099: the config refuses a max_tokens too low for thinking plus the answer.
func TestConfigRejectsLowMaxTokens099(t *testing.T) {
	cfg := testCfg(t)
	cfg.LLM.MaxTokens = 999
	if cfg.validate() == nil {
		t.Error("max_tokens 999 accepted")
	}
}

// 099: cut off twice, then the third try answers well: approved. Cut off every time: held with a clear reason.
func TestWorkerRetriesCutOffAnswerThenHolds099(t *testing.T) {
	e := newWEnv(t, 200, "")
	e.api.withSeq(t, "max_tokens_thinking.json", "approve.json")
	id := e.post("Siva macka", 0)
	e.tick()
	if s, attempts, _ := e.state(id); s != "pending" || attempts != 1 {
		t.Fatalf("after cut-off: %s, attempts %d", s, attempts)
	}
	e.expectLog(id)
	e.pool.Exec(context.Background(), `UPDATE posts SET moderation_next_at = now() WHERE id = $1`, id)
	e.tick()
	if s, _, _ := e.state(id); s != "approved" {
		t.Fatalf("second try answered well but moderation = %s", s)
	}

	e = newWEnv(t, 200, "max_tokens_thinking.json")
	id = e.post("Siva macka", 0)
	for i := 0; i < 3; i++ {
		if s, _, _ := e.state(id); s != "pending" {
			t.Fatalf("round %d: moderation = %s", i, s)
		}
		e.tick()
		e.pool.Exec(context.Background(), `UPDATE posts SET moderation_next_at = now() WHERE id = $1`, id)
	}
	if s, _, _ := e.state(id); s != "held" {
		t.Fatalf("after 3 cut-offs moderation = %s", s)
	}
	if e.api.calls != 3 {
		t.Errorf("api calls = %d, want 3", e.api.calls)
	}
	e.expectLog(id, "deterministic/pending", "llm/held")
	var reason string
	e.pool.QueryRow(context.Background(), `SELECT reason FROM moderation_log WHERE post_id = $1 AND stage = 'llm'`, id).Scan(&reason)
	if !strings.Contains(reason, "max_tokens") || !strings.Contains(reason, "no usable answer") {
		t.Errorf("hold reason = %q", reason)
	}
	if !strings.Contains(e.logs.String(), "stop_reason=max_tokens") || !strings.Contains(e.logs.String(), "output_tokens=300") || strings.Contains(e.logs.String(), "Siva") {
		t.Errorf("log lines wrong: %s", e.logs.String())
	}
}

// 099: refusal and unknown verdict hold at once, without a retry.
func TestRefusalAndUnknownVerdictHoldWithoutRetry099(t *testing.T) {
	for _, fx := range []string{"refusal.json", "unknown_verdict.json", "hold_injection.json"} {
		e := newWEnv(t, 200, fx)
		id := e.post("Siva macka", 0)
		e.tick()
		if s, _, _ := e.state(id); s != "held" || e.api.calls != 1 {
			t.Errorf("%s: moderation %s, calls %d", fx, s, e.api.calls)
		}
	}
}
