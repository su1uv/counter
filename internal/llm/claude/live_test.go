package claude

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/su1uv/counter/internal/llm"
)

// TestLiveToolRoundTrip calls the real Claude API. It proves that Claude accepts
// tool results and its own thinking blocks back. It fails when Claude returned no
// thinking block before a tool call, because then the second half is not proven.
// Some models accept a changed thinking block without an error, so TestRoundTrip
// is what proves that blocks go back unchanged. Calls are billed.
func TestLiveToolRoundTrip(t *testing.T) {
	key := os.Getenv("TEST_CLAUDE_API_KEY")
	if key == "" {
		t.Skip("TEST_CLAUDE_API_KEY not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	p, err := New(Config{APIKey: key, Model: os.Getenv("TEST_CLAUDE_MODEL")})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// Claude skips thinking on an easy question, so this one needs a calculation.
	const question = "Antes de usar herramientas, razona con cuidado: Centro vendió 137 anillos a $1,849 " +
		"con 12% de descuento en 41 de ellos, costo $1,103 cada uno, y tuvo 9 devoluciones de piezas con descuento. " +
		"Calcula el margen exacto, compáralo con el margen reportado por la herramienta para Centro y Polanco, " +
		"y explica cada diferencia posible."
	req := llm.Request{
		System:   "You analyse store data. Use the tools for all figures. Reply in Spanish.",
		Messages: []llm.Message{user(llm.Text{Text: question})},
		Tools: []llm.Tool{{
			Name:        "branch_margin",
			Description: "Returns the reported gross margin of a store branch for the current week.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"branch":{"type":"string"}},"required":["branch"]}`),
		}},
	}

	const maxTurns = 5
	var res llm.Response
	for turn := 1; turn <= maxTurns; turn++ {
		res, err = p.Generate(ctx, req)
		if err != nil {
			t.Fatalf("turn %d: %v", turn, err)
		}
		if res.StopReason != llm.StopToolUse {
			break
		}
		var results []llm.Part
		for _, call := range res.Message.ToolCalls() {
			results = append(results, llm.ToolResult{CallID: call.ID, Name: call.Name, Content: `{"margin_pct":35.2}`})
		}
		req.Messages = append(req.Messages, res.Message, user(results...))
	}
	if len(req.Messages) == 1 {
		t.Fatalf("got %+v, want a tool call first", res)
	}
	if res.StopReason != llm.StopEnd || !strings.Contains(res.Message.Text(), "35") || res.Usage.InputTokens <= 0 {
		t.Fatalf("last turn = %+v, want an answer with the reported margin", res)
	}

	// The last call succeeded, so Claude accepted every part in req.Messages.
	thinking := 0
	for _, m := range req.Messages {
		for _, part := range m.Parts {
			if _, ok := part.(llm.Opaque); ok {
				thinking++
			}
		}
	}
	if thinking == 0 {
		t.Fatal("tool calls work, but Claude returned no thinking block before them, so the thinking round trip is not proven")
	}
	t.Logf("Claude accepted %d thinking blocks back", thinking)
}
