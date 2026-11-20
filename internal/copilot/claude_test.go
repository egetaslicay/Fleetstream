package copilot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/egetaslicay/fleetstream/internal/events"
)

// Runs the Claude summarizer against a fake API server to check the request
// we send and that the structured output is parsed back into a Draft.
func TestClaudeRequestAndParse(t *testing.T) {
	var body map[string]any
	var beta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		beta = r.Header.Get("anthropic-beta")
		w.Header().Set("Content-Type", "application/json")
		out, _ := json.Marshal(Draft{Headline: "Rider stranded", Summary: "s", Severity: "critical", Actions: []string{"call rider"}, SuggestedVehicle: "near"})
		resp := map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
			"stop_reason": "end_turn", "content": []any{map[string]any{"type": "text", "text": string(out)}},
			"usage": map[string]any{"input_tokens": 10, "output_tokens": 10},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	client := anthropic.NewClient(option.WithAPIKey("test"), option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	c := &Claude{Client: &client, Model: "claude-opus-5-5"}
	ic := seeded().Build(events.Alert{Kind: "rider_stranded", VehicleID: "broken", RideID: "r1", Timestamp: t0})

	d, err := c.Summarize(context.Background(), ic)
	if err != nil {
		t.Fatal(err)
	}
	if d.Headline != "Rider stranded" || d.SuggestedVehicle != "near" {
		t.Fatalf("bad parse: %+v", d)
	}
	if body["model"] != "claude-opus-5-5" || body["fallbacks"] != "default" {
		t.Fatalf("bad request body: model=%v fallbacks=%v", body["model"], body["fallbacks"])
	}
	oc, _ := body["output_config"].(map[string]any)
	format, _ := oc["format"].(map[string]any)
	if oc["effort"] != "low" || format["type"] != "json_schema" || format["schema"] == nil {
		t.Fatalf("bad output_config: %v", oc)
	}
	if !strings.Contains(beta, "server-side-fallback-2026-07-01") {
		t.Fatalf("missing fallback beta header: %q", beta)
	}
	if msgs, _ := body["messages"].([]any); len(msgs) != 1 || !strings.Contains(string(mustJSON(msgs)), "nearby_idle_vehicles") {
		t.Fatalf("snapshot missing from prompt")
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }
