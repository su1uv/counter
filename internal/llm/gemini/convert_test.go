package gemini

import (
	"encoding/json"
	"reflect"
	"testing"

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
