package gemini

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/su1uv/counter/internal/llm"
)

// TestLiveToolRoundTrip calls the real Gemini API. It proves that a tool call
// round trip works, thought signatures included. Calls are billed.
func TestLiveToolRoundTrip(t *testing.T) {
	key := os.Getenv("TEST_GEMINI_API_KEY")
	if key == "" {
		t.Skip("TEST_GEMINI_API_KEY not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	p, err := New(ctx, Config{APIKey: key, Model: os.Getenv("TEST_GEMINI_MODEL")})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	req := llm.Request{
		System: "Use the tools to answer. Reply in Spanish.",
		Messages: []llm.Message{
			{Role: llm.RoleUser, Parts: []llm.Part{llm.Text{Text: "¿Cuál es el margen de la tienda Centro?"}}},
		},
		Tools: []llm.Tool{{
			Name:        "branch_margin",
			Description: "Returns the gross margin of a store branch for the current week.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"branch":{"type":"string"}},"required":["branch"]}`),
		}},
	}

	res, err := p.Generate(ctx, req)
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	calls := res.Message.ToolCalls()
	if res.StopReason != llm.StopToolUse || len(calls) != 1 || calls[0].Name != "branch_margin" {
		t.Fatalf("turn 1 = %+v, want one branch_margin call", res)
	}

	req.Messages = append(req.Messages, res.Message, llm.Message{Role: llm.RoleUser, Parts: []llm.Part{llm.ToolResult{
		CallID:  calls[0].ID,
		Name:    calls[0].Name,
		Content: `{"branch":"Centro","margin_pct":31.5}`,
	}}})
	res, err = p.Generate(ctx, req)
	if err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	if res.StopReason != llm.StopEnd || !strings.Contains(res.Message.Text(), "31") || res.Usage.InputTokens <= 0 {
		t.Fatalf("turn 2 = %+v, want an answer with the margin", res)
	}
}
