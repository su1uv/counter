package llm

import (
	"reflect"
	"testing"
)

func TestMessageText(t *testing.T) {
	tests := []struct {
		name  string
		parts []Part
		want  string
	}{
		{"no parts", nil, ""},
		{"one text", []Part{Text{Text: "hola"}}, "hola"},
		{"texts around a tool call", []Part{Text{Text: "a"}, ToolCall{ID: "1"}, Text{Text: "b"}}, "ab"},
		{"no text parts", []Part{ToolCall{ID: "1"}, Opaque{Provider: "gemini"}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Message{Role: RoleAssistant, Parts: tt.parts}.Text()
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMessageToolCalls(t *testing.T) {
	tests := []struct {
		name  string
		parts []Part
		want  []ToolCall
	}{
		{"no parts", nil, nil},
		{
			"mixed parts",
			[]Part{Opaque{Provider: "gemini"}, Text{Text: "x"}, ToolCall{ID: "a"}, ToolCall{ID: "b"}},
			[]ToolCall{{ID: "a"}, {ID: "b"}},
		},
		{"only text", []Part{Text{Text: "x"}}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Message{Role: RoleAssistant, Parts: tt.parts}.ToolCalls()
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
