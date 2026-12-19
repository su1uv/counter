package gemini

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"google.golang.org/genai/interactions/models/interactions"

	"github.com/su1uv/counter/internal/llm"
)

// assertJSON marshals got and compares it with want, ignoring key order and whitespace.
func assertJSON(t *testing.T, got any, want string) {
	t.Helper()
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var g, w any
	if err := json.Unmarshal(gotJSON, &g); err != nil {
		t.Fatalf("unmarshal got: %v", err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("unmarshal want: %v", err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("JSON mismatch\n got: %s\nwant: %s", gotJSON, want)
	}
}

func user(parts ...llm.Part) llm.Message {
	return llm.Message{Role: llm.RoleUser, Parts: parts}
}

func assistant(parts ...llm.Part) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Parts: parts}
}

func TestToSteps(t *testing.T) {
	thought := llm.Opaque{Provider: "gemini", Data: json.RawMessage(`{"type":"thought","signature":"c2ln"}`)}
	tests := []struct {
		name    string
		msgs    []llm.Message
		want    string
		wantErr bool
	}{
		{
			name: "user text",
			msgs: []llm.Message{user(llm.Text{Text: "¿Por qué bajó el margen?"})},
			want: `[{"type":"user_input","content":[{"type":"text","text":"¿Por qué bajó el margen?"}]}]`,
		},
		{
			name: "assistant text",
			msgs: []llm.Message{assistant(llm.Text{Text: "Bajó 3 puntos."})},
			want: `[{"type":"model_output","content":[{"type":"text","text":"Bajó 3 puntos."}]}]`,
		},
		{
			name: "assistant tool call",
			msgs: []llm.Message{assistant(llm.ToolCall{ID: "c1", Name: "branch_margin", Args: json.RawMessage(`{"branch":"Centro","days":7}`)})},
			want: `[{"type":"function_call","id":"c1","name":"branch_margin","arguments":{"branch":"Centro","days":7}}]`,
		},
		{
			name: "tool call without args",
			msgs: []llm.Message{assistant(llm.ToolCall{ID: "c1", Name: "list_branches"})},
			want: `[{"type":"function_call","id":"c1","name":"list_branches","arguments":{}}]`,
		},
		{
			name: "tool result",
			msgs: []llm.Message{user(llm.ToolResult{CallID: "c1", Name: "branch_margin", Content: `{"margin_pct":31.5}`})},
			want: `[{"type":"function_result","call_id":"c1","name":"branch_margin","result":"{\"margin_pct\":31.5}"}]`,
		},
		{
			name: "tool result error",
			msgs: []llm.Message{user(llm.ToolResult{CallID: "c1", Name: "branch_margin", Content: "unknown branch", IsError: true})},
			want: `[{"type":"function_result","call_id":"c1","name":"branch_margin","result":"unknown branch","is_error":true}]`,
		},
		{
			name: "gemini opaque",
			msgs: []llm.Message{assistant(thought)},
			want: `[{"type":"thought","signature":"c2ln"}]`,
		},
		{
			name: "opaque from another provider is skipped",
			msgs: []llm.Message{assistant(llm.Opaque{Provider: "claude", Data: json.RawMessage(`{"type":"thinking"}`)})},
			want: `[]`,
		},
		{
			name: "full turn",
			msgs: []llm.Message{
				user(llm.Text{Text: "hola"}),
				assistant(thought,
					llm.ToolCall{ID: "a", Name: "f", Args: json.RawMessage(`{"x":1}`)},
					llm.ToolCall{ID: "b", Name: "g", Args: json.RawMessage(`{}`)}),
				user(llm.ToolResult{CallID: "a", Name: "f", Content: "1"},
					llm.ToolResult{CallID: "b", Name: "g", Content: "2"}),
			},
			want: `[
				{"type":"user_input","content":[{"type":"text","text":"hola"}]},
				{"type":"thought","signature":"c2ln"},
				{"type":"function_call","id":"a","name":"f","arguments":{"x":1}},
				{"type":"function_call","id":"b","name":"g","arguments":{}},
				{"type":"function_result","call_id":"a","name":"f","result":"1"},
				{"type":"function_result","call_id":"b","name":"g","result":"2"}
			]`,
		},
		{name: "tool call in user message", msgs: []llm.Message{user(llm.ToolCall{ID: "a"})}, wantErr: true},
		{name: "tool result in assistant message", msgs: []llm.Message{assistant(llm.ToolResult{CallID: "a"})}, wantErr: true},
		{name: "opaque in user message", msgs: []llm.Message{user(thought)}, wantErr: true},
		{name: "nil part", msgs: []llm.Message{user(nil)}, wantErr: true},
		{name: "unknown role", msgs: []llm.Message{{Role: "system", Parts: []llm.Part{llm.Text{Text: "x"}}}}, wantErr: true},
		{name: "invalid args", msgs: []llm.Message{assistant(llm.ToolCall{ID: "a", Args: json.RawMessage(`{`)})}, wantErr: true},
		{name: "invalid opaque", msgs: []llm.Message{assistant(llm.Opaque{Provider: "gemini", Data: json.RawMessage(`{`)})}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := toSteps(tt.msgs)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			assertJSON(t, got, tt.want)
		})
	}
}

func TestToTools(t *testing.T) {
	tests := []struct {
		name  string
		tools []llm.Tool
		want  string
	}{
		{
			name: "with parameters",
			tools: []llm.Tool{{
				Name:        "branch_margin",
				Description: "Margin of a branch.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"branch":{"type":"string"}}}`),
			}},
			want: `[{"type":"function","name":"branch_margin","description":"Margin of a branch.",
				"parameters":{"type":"object","properties":{"branch":{"type":"string"}}}}]`,
		},
		{
			name:  "without parameters",
			tools: []llm.Tool{{Name: "list_branches", Description: "All branches."}},
			want:  `[{"type":"function","name":"list_branches","description":"All branches."}]`,
		},
		{name: "no tools", tools: nil, want: `null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertJSON(t, toTools(tt.tools), tt.want)
		})
	}
}

func interaction(t *testing.T, body string) *interactions.Interaction {
	t.Helper()
	var in interactions.Interaction
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		t.Fatalf("unmarshal interaction: %v", err)
	}
	return &in
}

func TestFromInteraction(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    llm.Response
		wantErr string
	}{
		{
			name: "completed with text",
			body: `{"id":"i1","status":"completed",
				"steps":[{"type":"model_output","content":[{"type":"text","text":"Bajó 3 puntos."}]}],
				"usage":{"total_input_tokens":10,"total_output_tokens":5}}`,
			want: llm.Response{
				Message:    assistant(llm.Text{Text: "Bajó 3 puntos."}),
				StopReason: llm.StopEnd,
				Usage:      llm.Usage{InputTokens: 10, OutputTokens: 5},
			},
		},
		{
			name: "two text contents are joined",
			body: `{"id":"i1","status":"completed",
				"steps":[{"type":"model_output","content":[{"type":"text","text":"Ba"},{"type":"text","text":"jó"}]}]}`,
			want: llm.Response{Message: assistant(llm.Text{Text: "Bajó"}), StopReason: llm.StopEnd},
		},
		{
			name: "empty and non-text output is skipped",
			body: `{"id":"i1","status":"completed",
				"steps":[{"type":"model_output","content":[{"type":"image","data":"eA==","mime_type":"image/png"}]}]}`,
			want: llm.Response{Message: assistant(), StopReason: llm.StopEnd},
		},
		{
			name: "requires action with thought and calls",
			body: `{"id":"i1","status":"requires_action","steps":[
				{"type":"thought","signature":"c2ln"},
				{"type":"function_call","id":"a","name":"f","arguments":{"branch":"Centro"}},
				{"type":"function_call","id":"b","name":"g","arguments":{}}]}`,
			want: llm.Response{
				Message: assistant(
					llm.Opaque{Provider: "gemini", Data: json.RawMessage(`{"signature":"c2ln","type":"thought"}`)},
					llm.ToolCall{ID: "a", Name: "f", Args: json.RawMessage(`{"branch":"Centro"}`)},
					llm.ToolCall{ID: "b", Name: "g", Args: json.RawMessage(`{}`)}),
				StopReason: llm.StopToolUse,
			},
		},
		{
			name: "completed with a call",
			body: `{"id":"i1","status":"completed","steps":[{"type":"function_call","id":"a","name":"f","arguments":{}}]}`,
			want: llm.Response{
				Message:    assistant(llm.ToolCall{ID: "a", Name: "f", Args: json.RawMessage(`{}`)}),
				StopReason: llm.StopToolUse,
			},
		},
		{
			name: "call without arguments",
			body: `{"id":"i1","status":"requires_action","steps":[{"type":"function_call","id":"a","name":"f"}]}`,
			want: llm.Response{
				Message:    assistant(llm.ToolCall{ID: "a", Name: "f", Args: json.RawMessage(`{}`)}),
				StopReason: llm.StopToolUse,
			},
		},
		{
			name:    "requires action without calls",
			body:    `{"id":"i1","status":"requires_action","steps":[]}`,
			wantErr: "requires_action without function calls",
		},
		{
			name: "incomplete",
			body: `{"id":"i1","status":"incomplete","steps":[{"type":"model_output","content":[{"type":"text","text":"Baj"}]}]}`,
			want: llm.Response{Message: assistant(llm.Text{Text: "Baj"}), StopReason: llm.StopMaxTokens},
		},
		{
			name:    "failed with error",
			body:    `{"id":"i1","status":"failed","errors":[{"code":"x","message":"y"}]}`,
			wantErr: "gemini: interaction failed: x: y",
		},
		{name: "cancelled", body: `{"id":"i1","status":"cancelled"}`, wantErr: "gemini: interaction cancelled"},
		{name: "budget exceeded", body: `{"id":"i1","status":"budget_exceeded"}`, wantErr: "gemini: interaction budget_exceeded"},
		{name: "in progress", body: `{"id":"i1","status":"in_progress"}`, wantErr: "gemini: interaction in_progress"},
		{
			name: "model output error",
			body: `{"id":"i1","status":"completed",
				"steps":[{"type":"model_output","error":{"code":3,"message":"blocked"}}]}`,
			wantErr: "gemini: model output error: 3: blocked",
		},
		{
			name: "built-in tool step is opaque",
			body: `{"id":"i1","status":"completed","steps":[{"type":"google_search_call","id":"s1","arguments":{"queries":["sat cfdi"]}}]}`,
			want: llm.Response{
				Message: assistant(llm.Opaque{Provider: "gemini",
					Data: json.RawMessage(`{"arguments":{"queries":["sat cfdi"]},"id":"s1","type":"google_search_call"}`)}),
				StopReason: llm.StopEnd,
			},
		},
		{
			name: "nil usage",
			body: `{"id":"i1","status":"completed","steps":[]}`,
			want: llm.Response{Message: assistant(), StopReason: llm.StopEnd},
		},
		{
			name: "thought tokens count as output",
			body: `{"id":"i1","status":"completed","steps":[],
				"usage":{"total_input_tokens":10,"total_output_tokens":5,"total_thought_tokens":3}}`,
			want: llm.Response{Message: assistant(), StopReason: llm.StopEnd, Usage: llm.Usage{InputTokens: 10, OutputTokens: 8}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := fromInteraction(interaction(t, tt.body))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertResponse(t, got, tt.want)
		})
	}
}

// assertResponse compares two responses, comparing JSON in Opaque data and
// tool call arguments by value.
func assertResponse(t *testing.T, got, want llm.Response) {
	t.Helper()
	if got.StopReason != want.StopReason || got.Usage != want.Usage || got.Message.Role != want.Message.Role {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if len(got.Message.Parts) != len(want.Message.Parts) {
		t.Fatalf("parts = %+v, want %+v", got.Message.Parts, want.Message.Parts)
	}
	for i, g := range got.Message.Parts {
		switch w := want.Message.Parts[i].(type) {
		case llm.Opaque:
			o, ok := g.(llm.Opaque)
			if !ok || o.Provider != w.Provider {
				t.Fatalf("part %d = %+v, want %+v", i, g, w)
			}
			assertJSON(t, o.Data, string(w.Data))
		case llm.ToolCall:
			c, ok := g.(llm.ToolCall)
			if !ok || c.ID != w.ID || c.Name != w.Name {
				t.Fatalf("part %d = %+v, want %+v", i, g, w)
			}
			assertJSON(t, c.Args, string(w.Args))
		default:
			if !reflect.DeepEqual(g, w) {
				t.Fatalf("part %d = %+v, want %+v", i, g, w)
			}
		}
	}
}

func TestFromInteractionNil(t *testing.T) {
	if _, err := fromInteraction(nil); err == nil {
		t.Fatal("want error for nil interaction")
	}
}

// TestFromInteractionMarshalErrors covers steps that cannot be encoded again,
// which JSON from the API never produces.
func TestFromInteractionMarshalErrors(t *testing.T) {
	tests := []struct {
		name string
		step interactions.Step
	}{
		{"arguments", interactions.NewStep(interactions.FunctionCallStep{ID: "a", Arguments: map[string]any{"x": math.Inf(1)}})},
		{"opaque step", interactions.NewStepUnknown(json.RawMessage(`{`))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := &interactions.Interaction{Status: interactions.InteractionStatusCompleted, Steps: []interactions.Step{tt.step}}
			if _, err := fromInteraction(in); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

// TestRoundTrip proves a reply goes back to Gemini exactly as it came,
// thought signature included.
func TestRoundTrip(t *testing.T) {
	steps := `[
		{"type":"thought","signature":"c2lnbmF0dXJl","summary":[{"type":"text","text":"Necesito el margen."}]},
		{"type":"function_call","id":"a","name":"branch_margin","arguments":{"branch":"Centro"}}
	]`
	res, err := fromInteraction(interaction(t, `{"id":"i1","status":"requires_action","steps":`+steps+`}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := toSteps([]llm.Message{res.Message})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, got, steps)
}
