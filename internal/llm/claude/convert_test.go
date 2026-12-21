package claude

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"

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

func opaque(data string) llm.Opaque {
	return llm.Opaque{Provider: "claude", Data: json.RawMessage(data)}
}

func TestToMessages(t *testing.T) {
	const thinking = `{"type":"thinking","thinking":"","signature":"c2ln","new_field":{"a":1}}`
	tests := []struct {
		name    string
		msgs    []llm.Message
		want    string
		wantErr string
	}{
		{
			name: "user text",
			msgs: []llm.Message{user(llm.Text{Text: "¿Por qué bajó el margen?"})},
			want: `[{"role":"user","content":[{"type":"text","text":"¿Por qué bajó el margen?"}]}]`,
		},
		{
			name: "assistant text",
			msgs: []llm.Message{assistant(llm.Text{Text: "Bajó 3 puntos."})},
			want: `[{"role":"assistant","content":[{"type":"text","text":"Bajó 3 puntos."}]}]`,
		},
		{
			name: "blank text is skipped",
			msgs: []llm.Message{
				user(llm.Text{Text: " \n\t"}, llm.Text{Text: "hola"}),
				assistant(llm.Text{Text: ""}, llm.Text{Text: "buenas"}),
			},
			want: `[
				{"role":"user","content":[{"type":"text","text":"hola"}]},
				{"role":"assistant","content":[{"type":"text","text":"buenas"}]}
			]`,
		},
		{
			name: "message without blocks is skipped",
			msgs: []llm.Message{user(llm.Text{Text: "hola"}), assistant(), user(llm.Text{Text: " "})},
			want: `[{"role":"user","content":[{"type":"text","text":"hola"}]}]`,
		},
		{
			name: "consecutive messages with one role are kept",
			msgs: []llm.Message{user(llm.Text{Text: "a"}), user(llm.Text{Text: "b"})},
			want: `[
				{"role":"user","content":[{"type":"text","text":"a"}]},
				{"role":"user","content":[{"type":"text","text":"b"}]}
			]`,
		},
		{
			name: "tool call",
			msgs: []llm.Message{assistant(llm.ToolCall{ID: "c1", Name: "branch_margin", Args: json.RawMessage(`{"branch":"Centro","days":7}`)})},
			want: `[{"role":"assistant","content":[{"type":"tool_use","id":"c1","name":"branch_margin","input":{"branch":"Centro","days":7}}]}]`,
		},
		{
			name: "tool call without args",
			msgs: []llm.Message{assistant(
				llm.ToolCall{ID: "c1", Name: "list_branches"},
				llm.ToolCall{ID: "c2", Name: "list_branches", Args: json.RawMessage(`null`)})},
			want: `[{"role":"assistant","content":[
				{"type":"tool_use","id":"c1","name":"list_branches","input":{}},
				{"type":"tool_use","id":"c2","name":"list_branches","input":{}}
			]}]`,
		},
		{
			name: "tool result",
			msgs: []llm.Message{user(llm.ToolResult{CallID: "c1", Name: "branch_margin", Content: `{"margin_pct":31.5}`})},
			want: `[{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1",
				"content":[{"type":"text","text":"{\"margin_pct\":31.5}"}]}]}]`,
		},
		{
			name: "tool result with blank content",
			msgs: []llm.Message{user(llm.ToolResult{CallID: "c1", Name: "branch_margin", Content: " "})},
			want: `[{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1"}]}]`,
		},
		{
			name: "tool result error",
			msgs: []llm.Message{user(llm.ToolResult{CallID: "c1", Name: "branch_margin", Content: "unknown branch", IsError: true})},
			want: `[{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","is_error":true,
				"content":[{"type":"text","text":"unknown branch"}]}]}]`,
		},
		{
			name: "tool results go before text",
			msgs: []llm.Message{user(
				llm.Text{Text: "primero"},
				llm.ToolResult{CallID: "a", Content: "1"},
				llm.Text{Text: "segundo"},
				llm.ToolResult{CallID: "b", Content: "2"})},
			want: `[{"role":"user","content":[
				{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"1"}]},
				{"type":"tool_result","tool_use_id":"b","content":[{"type":"text","text":"2"}]},
				{"type":"text","text":"primero"},
				{"type":"text","text":"segundo"}
			]}]`,
		},
		{
			name: "assistant order is kept and thinking is unchanged",
			msgs: []llm.Message{assistant(
				opaque(thinking),
				llm.Text{Text: "Reviso el margen."},
				llm.ToolCall{ID: "a", Name: "f", Args: json.RawMessage(`{"x":1}`)})},
			want: `[{"role":"assistant","content":[
				` + thinking + `,
				{"type":"text","text":"Reviso el margen."},
				{"type":"tool_use","id":"a","name":"f","input":{"x":1}}
			]}]`,
		},
		{
			name: "opaque from another provider is skipped",
			msgs: []llm.Message{assistant(
				llm.Opaque{Provider: "gemini", Data: json.RawMessage(`{"type":"thought"}`)},
				llm.Text{Text: "hola"})},
			want: `[{"role":"assistant","content":[{"type":"text","text":"hola"}]}]`,
		},
		{
			name:    "unknown role",
			msgs:    []llm.Message{user(llm.Text{Text: "hola"}), {Role: "system", Parts: []llm.Part{llm.Text{Text: "x"}}}},
			wantErr: `claude: message 1: unknown role "system"`,
		},
		{
			name:    "invalid args",
			msgs:    []llm.Message{assistant(llm.ToolCall{ID: "a", Args: json.RawMessage(`{`)})},
			wantErr: "claude: message 0: tool call a: arguments are not valid JSON",
		},
		{
			name:    "invalid opaque",
			msgs:    []llm.Message{assistant(opaque(`{`))},
			wantErr: "claude: message 0: opaque part is not valid JSON",
		},
		{
			name:    "tool call in user message",
			msgs:    []llm.Message{user(llm.ToolCall{ID: "a"})},
			wantErr: "claude: message 0: tool call in user message",
		},
		{
			name:    "opaque in user message",
			msgs:    []llm.Message{user(opaque(thinking))},
			wantErr: "claude: message 0: opaque part in user message",
		},
		{
			name:    "tool result in assistant message",
			msgs:    []llm.Message{assistant(llm.ToolResult{CallID: "a"})},
			wantErr: "claude: message 0: tool result in assistant message",
		},
		{
			name:    "nil part",
			msgs:    []llm.Message{user(nil)},
			wantErr: "claude: message 0: part <nil> in user message",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := toMessages(tt.msgs)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertJSON(t, got, tt.want)
		})
	}
}

// TestToMessagesKeepsLargeNumbers compares text, because decoding the JSON
// would round the number.
func TestToMessagesKeepsLargeNumbers(t *testing.T) {
	const args = `{"folio":12345678901234567890}`
	msgs, err := toMessages([]llm.Message{assistant(llm.ToolCall{ID: "a", Name: "invoice", Args: json.RawMessage(args)})})
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), args) {
		t.Fatalf("body = %s, want it to contain %s", got, args)
	}
}

func TestToTools(t *testing.T) {
	const schema = `{"type":"object","properties":{"branch":{"$ref":"#/$defs/branch"}},
		"required":["branch"],"additionalProperties":false,"$defs":{"branch":{"type":"string"}}}`
	tests := []struct {
		name    string
		tools   []llm.Tool
		want    string
		wantErr string
	}{
		{name: "no tools", want: `null`},
		{
			name:  "schema is unchanged",
			tools: []llm.Tool{{Name: "branch_margin", Description: "Margin of a branch.", Parameters: json.RawMessage(schema)}},
			want:  `[{"name":"branch_margin","description":"Margin of a branch.","input_schema":` + schema + `}]`,
		},
		{
			name:  "without parameters",
			tools: []llm.Tool{{Name: "list_branches", Description: "All branches."}},
			want:  `[{"name":"list_branches","description":"All branches.","input_schema":{"type":"object"}}]`,
		},
		{
			name:  "without description",
			tools: []llm.Tool{{Name: "list_branches"}},
			want:  `[{"name":"list_branches","input_schema":{"type":"object"}}]`,
		},
		{
			name:    "invalid schema",
			tools:   []llm.Tool{{Name: "list_branches", Parameters: json.RawMessage(`{`)}},
			wantErr: "claude: tool list_branches: parameters are not valid JSON",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := toTools(tt.tools)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertJSON(t, got, tt.want)
		})
	}
}

func message(t *testing.T, body string) *anthropic.Message {
	t.Helper()
	var m anthropic.Message
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("unmarshal message: %v", err)
	}
	return &m
}

func TestFromMessage(t *testing.T) {
	const (
		thinking = `{"type":"thinking","thinking":"","signature":"c2ln"}`
		redacted = `{"type":"redacted_thinking","data":"eA=="}`
		unknown  = `{"type":"new_block", "value":{"b":1,"a":12345678901234567890}}`
	)
	tests := []struct {
		name    string
		body    string
		want    llm.Response
		wantErr string
	}{
		{
			name: "text",
			body: `{"stop_reason":"end_turn","content":[{"type":"text","text":"Bajó 3 puntos."}],
				"usage":{"input_tokens":10,"output_tokens":5}}`,
			want: llm.Response{
				Message:    assistant(llm.Text{Text: "Bajó 3 puntos."}),
				StopReason: llm.StopEnd,
				Usage:      llm.Usage{InputTokens: 10, OutputTokens: 5},
			},
		},
		{
			name: "empty text is skipped",
			body: `{"stop_reason":"end_turn","content":[{"type":"text","text":""},{"type":"text","text":"hola"}]}`,
			want: llm.Response{Message: assistant(llm.Text{Text: "hola"}), StopReason: llm.StopEnd},
		},
		{
			name: "empty reply",
			body: `{"stop_reason":"end_turn","content":[]}`,
			want: llm.Response{Message: assistant(), StopReason: llm.StopEnd},
		},
		{
			name: "stop sequence",
			body: `{"stop_reason":"stop_sequence","content":[{"type":"text","text":"hola"}]}`,
			want: llm.Response{Message: assistant(llm.Text{Text: "hola"}), StopReason: llm.StopEnd},
		},
		{
			name: "tool call",
			body: `{"stop_reason":"tool_use","content":[{"type":"tool_use","id":"a","name":"f","input":{"branch":"Centro"}}]}`,
			want: llm.Response{
				Message:    assistant(llm.ToolCall{ID: "a", Name: "f", Args: json.RawMessage(`{"branch":"Centro"}`)}),
				StopReason: llm.StopToolUse,
			},
		},
		{
			name: "tool call without input",
			body: `{"stop_reason":"tool_use","content":[{"type":"tool_use","id":"a","name":"f"}]}`,
			want: llm.Response{
				Message:    assistant(llm.ToolCall{ID: "a", Name: "f", Args: json.RawMessage(`{}`)}),
				StopReason: llm.StopToolUse,
			},
		},
		{
			name:    "tool use without tool calls",
			body:    `{"stop_reason":"tool_use","content":[` + thinking + `]}`,
			wantErr: "claude: stop reason tool_use without tool calls",
		},
		{
			name: "other blocks are opaque and keep their order",
			body: `{"stop_reason":"end_turn","content":[` + thinking + `,` + redacted + `,{"type":"text","text":"hola"},` + unknown + `]}`,
			want: llm.Response{
				Message:    assistant(opaque(thinking), opaque(redacted), llm.Text{Text: "hola"}, opaque(unknown)),
				StopReason: llm.StopEnd,
			},
		},
		{
			name: "cut-off reply drops tool calls",
			body: `{"stop_reason":"max_tokens","content":[` + thinking + `,{"type":"tool_use","id":"a","name":"f","input":{}}]}`,
			want: llm.Response{Message: assistant(opaque(thinking)), StopReason: llm.StopMaxTokens},
		},
		{
			name: "full context window",
			body: `{"stop_reason":"model_context_window_exceeded","content":[{"type":"text","text":"Baj"},
				{"type":"tool_use","id":"a","name":"f","input":{}}]}`,
			want: llm.Response{Message: assistant(llm.Text{Text: "Baj"}), StopReason: llm.StopMaxTokens},
		},
		{
			name: "cached tokens count as input",
			body: `{"stop_reason":"end_turn","content":[],"usage":{"input_tokens":10,
				"cache_read_input_tokens":200,"cache_creation_input_tokens":3000,"output_tokens":5}}`,
			want: llm.Response{
				Message:    assistant(),
				StopReason: llm.StopEnd,
				Usage:      llm.Usage{InputTokens: 3210, OutputTokens: 5},
			},
		},
		{
			name: "refusal",
			body: `{"stop_reason":"refusal","content":[],
				"stop_details":{"type":"refusal","category":"cyber","explanation":"not allowed"}}`,
			wantErr: `claude: refused: category "cyber", explanation "not allowed"`,
		},
		{
			name:    "refusal without details",
			body:    `{"stop_reason":"refusal","content":[],"stop_details":null}`,
			wantErr: `claude: refused: category "", explanation ""`,
		},
		{
			name:    "pause turn",
			body:    `{"stop_reason":"pause_turn","content":[]}`,
			wantErr: `claude: unexpected stop reason "pause_turn"`,
		},
		{
			name:    "no stop reason",
			body:    `{"stop_reason":null,"content":[]}`,
			wantErr: `claude: unexpected stop reason ""`,
		},
		{
			name:    "unknown stop reason",
			body:    `{"stop_reason":"new_reason","content":[]}`,
			wantErr: `claude: unexpected stop reason "new_reason"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := fromMessage(message(t, tt.body))
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			// The JSON in the parts must be exactly what Claude sent, so no JSON comparison here.
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestFromMessageNil(t *testing.T) {
	if _, err := fromMessage(nil); err == nil {
		t.Fatal("want error for nil message")
	}
}

// TestRoundTrip proves a reply goes back to Claude exactly as it came,
// thinking signatures included.
func TestRoundTrip(t *testing.T) {
	const content = `[
		{"type":"thinking","thinking":"","signature":"c2lnbmF0dXJl"},
		{"type":"redacted_thinking","data":"eA=="},
		{"type":"text","text":"Reviso el margen."},
		{"type":"new_block","value":{"b":1}},
		{"type":"tool_use","id":"a","name":"branch_margin","input":{"branch":"Centro"}}
	]`
	res, err := fromMessage(message(t, `{"stop_reason":"tool_use","content":`+content+`}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := toMessages([]llm.Message{res.Message})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, got, `[{"role":"assistant","content":`+content+`}]`)
}
